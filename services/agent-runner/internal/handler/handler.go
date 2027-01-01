// Package handler wires a decoded trigger or control message to the
// executor, Postgres, and the Valkey publishers — the actual behavior
// cmd/agent-runner's main.go just constructs and hands to
// messaging.Consumer. Split out from package main so it's importable by
// tests (including test/e2e's real-infra suite) instead of only reachable
// by running the whole binary.
package handler

import (
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/Paca-AI/agent-runner/internal/acpbridge"
	"github.com/Paca-AI/agent-runner/internal/bundledskills"
	"github.com/Paca-AI/agent-runner/internal/chatsandbox"
	"github.com/Paca-AI/agent-runner/internal/config"
	"github.com/Paca-AI/agent-runner/internal/convlock"
	"github.com/Paca-AI/agent-runner/internal/executor"
	"github.com/Paca-AI/agent-runner/internal/messaging"
	"github.com/Paca-AI/agent-runner/internal/registry"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
)

// sessionInfoTimeout bounds the best-effort SessionInfo call below —
// deliberately short and independent of the turn's own ctx (which lives
// until process shutdown here, not until the turn ends: see Handle's
// caller in messaging.Consumer). Every other acp.Client call in this
// codebase is bounded by executor's turnCtx/timeoutFor for exactly the
// reason defaultTimeoutMinutes's doc comment gives — acp.Client has no
// timeout of its own, so an unresponsive goose would otherwise wedge this
// turn's goroutine (and whatever lock/semaphore slot it holds) until
// process shutdown. A metadata read like session/info should return in
// well under a second against a healthy peer; 10s is generous headroom,
// not a real turn's worth of patience — this is a naming nicety, not
// something worth blocking capacity over.
const sessionInfoTimeout = 10 * time.Second

// maxBufferedReplyBytes is the most reply text held before it is persisted
// without waiting for a paragraph to end.
const maxBufferedReplyBytes = 64 << 10

// replyDue reports whether the buffered reply text, buffered bytes long and
// ending in chunk, should be persisted now. "\n\n" is the paragraph boundary
// Markdown itself uses; the size limit is for a reply that never has one,
// which would otherwise accumulate for the whole turn.
func replyDue(buffered int, chunk string) bool {
	return buffered >= maxBufferedReplyBytes || strings.Contains(chunk, "\n\n")
}

// sessionCloseTimeout bounds the best-effort ACP session/close call after a
// turn attached to a static environment ends. It is independent of the
// turn's own (often already-expired) context: closing the session is what
// releases the in-memory goose agent and its MCP server subprocesses from
// the long-lived environment container.
const sessionCloseTimeout = 5 * time.Second

// conversationHeartbeatInterval is how often an executing turn refreshes its
// conversation row's updated_at. Kept well below cmd/agent-runner's
// reconcileConversationGrace (5m) so a live environment-backed turn on any
// replica always stays inside the reconciliation grace window.
const conversationHeartbeatInterval = time.Minute

// Handler is messaging.Handler and messaging.ControlHandler both — one
// instance shared across every trigger and control message the process
// handles. Exported (unlike the "Handler" name might suggest is needed for
// a single-binary command) specifically so tests can drive Handle/
// HandleControl directly against a real or fake backing store — see
// test/e2e/trigger_orchestration_test.go for Handle driven against real
// infrastructure.
type Handler struct {
	Gate          config.Gate
	AgentRepo     *postgres.AgentRepository
	ConvRepo      *postgres.ConversationRepository
	BundledSkills *bundledskills.Client
	Publisher     *messaging.Publisher
	Executor      *executor.Executor
	InFlight      *registry.Conversations
	ChatSandboxes *chatsandbox.Registry
	// ProviderCLIEnvClients keeps a provider_cli environment conversation's
	// *acp.Client alive across turns, the same way ChatSandboxes does for
	// ephemeral chat conversations — see keepProviderCLIClientAlive's own
	// doc comment for why this exists: docs/ai-agent/environment-management.
	// md's "no new in-memory registry" design choice holds for ordinary
	// llm/acp environment agents (goose replays its own stored history on
	// session/load regardless of which connection attaches), but not for a
	// CLI provider like claude-code, whose manages_own_context()=true opts
	// out of that replay and whose own memory lives entirely in a spawned
	// subprocess that goose's session/load handler unconditionally rebuilds
	// from scratch on every fresh connection — confirmed directly
	// (2026-09-04) against a real goose serve + claude-code instance: a
	// planted value survived two session/prompt calls on the same
	// connection, but was gone the instant a second connection resumed via
	// session/load. Reusing chatsandbox.Registry's type rather than a
	// bespoke one — its State shape (Client/SessionID/ProjectID/
	// ActorAccountID/LastActiveAt, Handle left nil) already fits exactly, and
	// avoids a second idle-cache implementation to keep in sync.
	ProviderCLIEnvClients *chatsandbox.Registry
	ACPDispatcher         *acpbridge.Dispatcher
	ACPRegistry           *acpbridge.Registry
	// EnvironmentRepo bumps last_active_at for a trigger.EnvironmentID
	// conversation's turn (see tearDownSandbox) — nil in tests/tooling that
	// never attach a conversation to an environment, which never reach the
	// code paths that read it.
	EnvironmentRepo *postgres.EnvironmentRepository
	Log             *slog.Logger

	// resumeLocks serializes, per conversation_id, Handle's "register
	// in-flight then read the paused sandbox" sequence against
	// TeardownPausedChatSandbox's "check in-flight then pop the paused
	// sandbox" sequence — see resumeLock's doc comment for the race this
	// closes. Lazily built (not a constructor-only field) so every
	// existing Handler{...} struct literal — cmd/agent-runner/main.go and
	// four test/e2e files — keeps working unchanged.
	resumeLocksOnce sync.Once
	resumeLocks     *convlock.Locks
}

// resumeLock returns this Handler's per-conversation resume/teardown lock,
// building it on first use.
func (h *Handler) resumeLock() *convlock.Locks {
	h.resumeLocksOnce.Do(func() { h.resumeLocks = convlock.New() })
	return h.resumeLocks
}
