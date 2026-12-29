// Package handler wires a decoded trigger or control message to the
// executor, Postgres, and the Valkey publishers — the actual behavior
// cmd/agent-runner's main.go just constructs and hands to
// messaging.Consumer. Split out from package main so it's importable by
// tests (including test/e2e's real-infra suite) instead of only reachable
// by running the whole binary.
package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/acpbridge"
	"github.com/Paca-AI/agent-runner/internal/agent"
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

// StartConversationHeartbeat keeps conversationID's updated_at fresh until
// the returned stop function is called. The consumer starts it as soon as a
// trigger is read, before the per-conversation lock or worker semaphore, so a
// dispatched turn waiting to start is not mistaken for an orphan; the first
// touch happens immediately, then every conversationHeartbeatInterval. It
// returns a no-op when ConvRepo is nil, keeping partial test Handlers safe.
func (h *Handler) StartConversationHeartbeat(ctx context.Context, conversationID uuid.UUID) func() {
	if h.ConvRepo == nil {
		return func() {}
	}
	if err := h.ConvRepo.TouchRunningConversation(ctx, conversationID); err != nil && h.Log != nil {
		h.Log.Warn("agent-runner: failed to heartbeat running conversation",
			"conversation_id", conversationID, "error", err)
	}
	hbCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runConversationHeartbeat(hbCtx, conversationHeartbeatInterval, func(touchCtx context.Context) error {
			return h.ConvRepo.TouchRunningConversation(touchCtx, conversationID)
		}, func(err error) {
			if h.Log != nil {
				h.Log.Warn("agent-runner: failed to heartbeat running conversation",
					"conversation_id", conversationID, "error", err)
			}
		})
	}()
	return func() {
		cancel()
		<-done
	}
}

// runConversationHeartbeat calls touch every interval until ctx is done.
// Split from Handler so the timer/cancellation loop is unit-testable without
// a database.
func runConversationHeartbeat(ctx context.Context, interval time.Duration, touch func(context.Context) error, onErr func(error)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := touch(ctx); err != nil && ctx.Err() == nil && onErr != nil {
				onErr(err)
			}
		}
	}
}

// Handle runs one conversation turn for trigger, dispatching to the ACP
// bridge instead when the trigger's agent is an acp-type agent.
func (h *Handler) Handle(ctx context.Context, trigger agent.Trigger) error {
	if !h.Gate.Allowed(trigger.AgentID) {
		// Not ours to run, and agent-runner is the only consumer of
		// paca:agent:triggers now, so nobody else will run it either — see
		// config.Gate's doc comment on what AllowedAgentIDs is actually for
		// now that it's no longer coordinating against a second service.
		// Applies uniformly to llm- and acp-type triggers alike.
		return h.failDisallowed(ctx, trigger)
	}

	// Chat conversations are owner-private: their realtime events must route
	// to the owner's user room, not the project room. Resolve the owner user
	// id once here (sessionless triggers have ChatSessionID == nil and keep a
	// nil ActorAccountID, staying project-shared) so both the llm path and the
	// acp dispatch path below publish the right room.
	if trigger.ChatSessionID != nil {
		_, ownerAccountID, err := h.ConvRepo.GetConversationRealtimeContext(ctx, trigger.ConversationID)
		if err != nil {
			return fmt.Errorf("resolve realtime owner for conversation %s: %w", trigger.ConversationID, err)
		}
		trigger.ActorAccountID = ownerAccountID
	}

	cfg, err := h.AgentRepo.FindByID(ctx, trigger.AgentID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotLLMAgent) {
			// Not an llm-type agent — dispatch_acp_trigger's job instead of
			// run_conversation's, mirrors worker.py's _process_trigger
			// branching on agent_config.agent_type.
			return h.dispatchACP(ctx, trigger)
		}
		// Anything else (DB down, agent genuinely missing) — leave the
		// message unacknowledged so it's retried once the transient
		// condition (if it is one) clears, matching Handler's contract.
		return fmt.Errorf("resolve agent %s: %w", trigger.AgentID, err)
	}

	// Marked "running" before loading bundled skills below, not after —
	// mirrors run_conversation's own ordering (it wrote RUNNING before
	// loading default skills) so a load failure is caught by this
	// function's own error handling and surfaced as a visible "failed"
	// status, rather than leaving the conversation's status untouched at
	// whatever it was pre-trigger. Without this ordering, a transient
	// services/api outage during BundledSkills.Load left conversations
	// stuck indefinitely with no visible error and no retry — this
	// service's Valkey consumer has no XCLAIM/XAUTOCLAIM reclaim logic, so
	// a message left unacknowledged on error is never actually redelivered.
	if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "running", nil); err != nil {
		return fmt.Errorf("mark conversation %s running: %w", trigger.ConversationID, err)
	}

	// Bundled skills (e.g. `paca`, `paca-do`) are always-active scaffolding
	// that mirrors services/ai-agent's builder.load_default_skills() —
	// without it, an agent has no instructions telling it a linked repo
	// exists or how to reach it (list_repositories/clone_repository), and
	// silently starts working against an empty sandbox. Prepended ahead of
	// cfg.Skills so per-agent customizations still render after it. Nil
	// only in tooling that doesn't wire a PACA_API_URL (see test/e2e's
	// Handler construction) — real deployments always set it.
	if h.BundledSkills != nil {
		bundled, err := h.BundledSkills.Load(ctx)
		if err != nil {
			errMsg := fmt.Sprintf("failed to load bundled skills: %v", err)
			if statusErr := h.ConvRepo.UpdateStatusInterrupted(ctx, trigger.ConversationID, "failed", &errMsg, agent.InterruptError); statusErr != nil {
				h.Log.Warn("agent-runner: failed to record failure status after a bundled-skills load error",
					"conversation_id", trigger.ConversationID, "error", statusErr)
			}
			h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "failed", "agent.conversation.failed")
			h.Log.Error("agent-runner: failed to load bundled skills",
				"conversation_id", trigger.ConversationID, "agent_id", trigger.AgentID, "error", err)
			// The failure is already recorded and visible, so ack (return
			// nil) rather than leave it stuck redelivering forever — same
			// contract every other terminal failure in this function uses.
			return nil
		}
		cfg.Skills = append(bundled, cfg.Skills...)
	}

	h.Log.Info("agent-runner: running conversation",
		"conversation_id", trigger.ConversationID, "agent_id", trigger.AgentID)

	// isChat gates every piece of continuity behavior below — mirrors
	// executor.py's is_chat, computed once at the top of run_conversation
	// for the same reason. Only an *ephemeral* chat_message conversation
	// ever pauses between turns (see the isChat branch below); every other
	// trigger type, and a chat_message conversation attached to a static
	// environment, is torn down after its one turn exactly as before this
	// feature existed.
	isChat := trigger.TriggerType == agent.TriggerChatMessage

	// Derived, cancellable independently of ctx (the consumer's own
	// lifetime context) so HandleControl can interrupt just this one
	// conversation's turn via InFlight.Interrupt — see registry.Conversations.
	//
	// Registered *before* the ChatSandboxes.Get below, not after: this is
	// what makes this conversation visible as in-flight (InFlight.IsRegistered)
	// to a concurrent TeardownPausedChatSandbox call (the idle reaper or a
	// stop control message) before this turn reads — and starts relying on
	// — a reference to the paused sandbox. Registering afterward left a
	// window where a concurrent teardown could see IsRegistered==false and
	// stop/pop the very sandbox this turn had already read a handle to.
	runCtx, cancelRun := context.WithCancel(ctx)

	// Register-then-Get itself still isn't safe on its own: IsRegistered and
	// Pop in TeardownPausedChatSandbox are two separate operations too (see
	// that function's own comment), so a concurrent stop control message or
	// idle-reaper tick could observe IsRegistered==false *before* the
	// Register call below runs, decide to proceed, and then Pop (and tear
	// down) the very sandbox this turn reads a handle to via Get —
	// regardless of Register having already happened by the time Get runs.
	// resumeLock closes that gap by making "Register+Get" and
	// TeardownPausedChatSandbox's "IsRegistered-check+Pop" mutually
	// exclusive for this conversation_id: whichever side gets there first
	// completes its whole sequence before the other can begin, so they can
	// no longer interleave into a torn-down-mid-use sandbox. Held only
	// across these two fast, in-memory-map calls — not the rest of this
	// turn — so it doesn't stand between a stop message and an
	// already-in-flight turn the way the per-conversation trigger lock in
	// messaging.Consumer deliberately doesn't either.
	var resume *chatsandbox.State
	regToken := func() uint64 {
		unlock := h.resumeLock().Lock(trigger.ConversationID)
		defer unlock()

		tok := h.InFlight.Register(trigger.ConversationID, cancelRun)
		switch {
		case cfg.AgentType == agent.AgentTypeProviderCLI:
			// Checked before isChat below, not after: a provider_cli agent
			// is always environment-attached (Run's own guard enforces
			// this), but its trigger_type can still be chat_message —
			// exactly the same trigger a chat-sandbox conversation uses —
			// so isChat alone can't distinguish them. A provider_cli
			// conversation is never registered in ChatSandboxes in the
			// first place (keepSandboxAlive's own EnvironmentID guard), so
			// falling into that case here would always find nothing and
			// silently cold-start every single turn — exactly the bug this
			// registry exists to fix. Same Get-not-Pop reasoning as isChat
			// below, against the separate ProviderCLIEnvClients registry
			// instead — see that field's own doc comment for why
			// provider_cli environment conversations need this at all when
			// ordinary environment conversations don't.
			resume, _ = h.ProviderCLIEnvClients.Get(trigger.ConversationID)
		case isChat:
			// A plain Get, not Pop — the entry (if any) stays live in the
			// registry for this turn's *entire* duration, not just until
			// the run starts, so a heartbeat control message arriving
			// mid-turn can still find and refresh it (see HandleControl's
			// ControlHeartbeat case). Mirrors run_conversation's
			// resume_state = chat_sandboxes.get(...).
			resume, _ = h.ChatSandboxes.Get(trigger.ConversationID)
		}
		return tok
	}()

	defer func() {
		h.InFlight.Unregister(trigger.ConversationID, regToken)
		cancelRun()
	}()

	// Seeded from existing history, not always 0 — event_index is unique for
	// a conversation's entire lifetime, not just this turn. Only matters
	// once a conversation can span multiple turns (chat continuity), but
	// getting it right now avoids a silent duplicate-index bug the day that
	// lands. Mirrors executor.py's _AtomicCounter, seeded from
	// get_next_event_index.
	eventIndex, err := h.ConvRepo.NextEventIndex(ctx, trigger.ConversationID)
	if err != nil {
		return fmt.Errorf("get next event index for conversation %s: %w", trigger.ConversationID, err)
	}

	// Only the first turn: later turns already have it in their session.
	if eventIndex == 0 {
		h.addPreviousAttempt(ctx, &trigger)
	}

	// persistAndPublish writes one durable conversation_events row and
	// broadcasts it in full over realtime — the common path for the user's
	// own message, each paragraph of the agent's reply, tool calls, and
	// tool call updates. id/createdAt are generated once here (not left to
	// InsertEvent's own defaults) specifically so the exact same identity
	// goes out over realtime too — see InsertEvent's doc comment on why
	// that matters: without it, the frontend has no way to construct the
	// same AgentConversationEvent client-side that a later GET
	// .../events call would return, and has to re-fetch instead of
	// appending the live event directly.
	persistAndPublish := func(eventType, eventSource string, payload []byte) {
		id := uuid.New()
		createdAt := time.Now().UTC()
		// The durable record read back by services/api's
		// ListConversationEvents (agent_repository.go) — the frontend's
		// conversation history on page load/reload. Mirrors executor.py's
		// persist_conversation_event, which writes here directly rather
		// than via any stream (nothing consumes paca:agent:events for this
		// purpose — see PublishEvent's own doc comment). Without this call,
		// a conversation run by this service has no history to show once
		// nobody is watching it live.
		if err := h.ConvRepo.InsertEvent(
			ctx, id, trigger.ConversationID, eventType, eventSource, eventIndex, payload, createdAt,
		); err != nil {
			h.Log.Warn("agent-runner: failed to persist event",
				"conversation_id", trigger.ConversationID, "error", err)
		}
		if pubErr := h.Publisher.PublishEvent(
			ctx, trigger.ConversationID, trigger.ProjectID,
			eventType, eventSource, eventIndex, payload, "running",
		); pubErr != nil {
			h.Log.Warn("agent-runner: failed to publish event",
				"conversation_id", trigger.ConversationID, "error", pubErr)
		}
		// The actual live-UI-update path — see PublishEvent's doc comment
		// on why that call alone doesn't reach the frontend. Carries the
		// full row (id/event_type/event_source/payload/created_at), not
		// just event_index, so the frontend can append it directly to its
		// local event list instead of treating this as a mere "something
		// changed, go re-fetch" signal — that used to mean one HTTP GET per
		// realtime message, which added up fast across a whole streamed
		// reply. See apps/web/src/hooks/use-project-realtime.ts.
		if pubErr := h.Publisher.PublishRealtime(
			ctx, trigger.ProjectID, trigger.ConversationID,
			"agent."+strings.ToLower(eventType),
			map[string]any{
				"id":           id.String(),
				"event_index":  eventIndex,
				"event_type":   eventType,
				"event_source": eventSource,
				"payload":      json.RawMessage(payload),
				"created_at":   createdAt.Format(time.RFC3339Nano),
			},
			trigger.ActorAccountID,
		); pubErr != nil {
			h.Log.Warn("agent-runner: failed to publish realtime event",
				"conversation_id", trigger.ConversationID, "error", pubErr)
		}
		eventIndex++
	}

	// Records the user's own message as a conversation event before the
	// agent's reply starts. services/ai-agent's OpenHands SDK did this
	// automatically — every conversation.send_message call generated its
	// own MessageEvent; ACP has no equivalent (session/prompt is one-way,
	// so Goose never echoes back what it was asked), so this service has
	// to record it explicitly or a chat conversation's history never shows
	// what the user actually said. Every trigger type with real message
	// text gets one, not just chat_message — the empty-message default a
	// bare task-assignment trigger falls back to (see
	// prompt.buildInitialMessage's taskAssignedDefault) is deliberately
	// NOT recorded here, since no human actually said anything in that
	// case.
	if msg := strings.TrimSpace(trigger.Message); msg != "" {
		fields := map[string]any{"content": map[string]any{"type": "text", "text": msg}}
		if len(trigger.ContextItems) > 0 {
			fields["context_items"] = trigger.ContextItems
		}
		userPayload, _ := json.Marshal(fields)
		persistAndPublish("user_message", "user", userPayload)
	}

	// Buffers an in-progress reply's text across the many small ACP
	// notifications Goose streams it as, and only persists/broadcasts it a
	// paragraph at a time — see flushChunkBuf and onEvent below for where
	// a paragraph boundary is decided. Persisting (and, worse, broadcasting
	// over realtime) every individual chunk produced dozens of rows and
	// realtime messages for what a user experiences as one continuous
	// reply; this collapses them back down without losing anything, since
	// eventsToThreadMessages already concatenates consecutive
	// agent_message_chunk parts into one block regardless of how many rows
	// they came from.
	var chunkBuf strings.Builder
	flushChunkBuf := func() {
		if chunkBuf.Len() == 0 {
			return
		}
		text := chunkBuf.String()
		chunkBuf.Reset()
		payload, _ := json.Marshal(map[string]any{
			"content": map[string]any{"type": "text", "text": text},
		})
		persistAndPublish("agent_message_chunk", "agent", payload)
	}
	// Set on every event the turn produces (a reply chunk or a tool call) —
	// used below to detect a turn that ends with no runErr and stopReason
	// "end_turn" but zero visible content. That combination is reachable:
	// goose can exhaust its own internal retries against a failing LLM
	// provider (observed live: an OpenRouter account out of credits) and
	// still answer session/prompt as an ordinary successful, empty turn
	// with no ACP-level error to catch — see acp.ClassifyProviderError's
	// doc comment for the error-carrying case this doesn't cover. Without
	// this check, such a turn leaves the conversation looking like the
	// agent simply never replied, with no error surfaced anywhere in the UI.
	producedOutput := false
	// Captured from the last UpdateUsage notification seen during the turn
	// (there's normally at most one, near the turn's end) — see acp.
	// UpdateUsage's doc comment on why this is already the session's
	// cumulative cost, not a per-turn delta that needs summing the way
	// result.Usage's token counts do below.
	var latestCostUSD *float64
	onEvent := func(e acp.Event) {
		if e.Kind == acp.UpdateUsage {
			// Not routed through persistAndPublish: a usage snapshot has no
			// place in the chat transcript, and isn't itself the "turn
			// produced output" signal producedOutput exists to track (see
			// its own doc comment above) — recorded, but this must return
			// before that flag is set.
			var u acp.UsageUpdate
			if err := json.Unmarshal(e.Raw, &u); err != nil {
				h.Log.Warn("agent-runner: failed to decode usage_update",
					"conversation_id", trigger.ConversationID, "error", err)
				return
			}
			if u.Cost != nil {
				cost := u.Cost.Amount
				latestCostUSD = &cost
			}
			return
		}
		producedOutput = true
		if e.Kind == acp.UpdateAgentMessageChunk {
			var chunk acp.AgentMessageChunk
			if err := json.Unmarshal(e.Raw, &chunk); err != nil {
				h.Log.Warn("agent-runner: failed to decode agent_message_chunk",
					"conversation_id", trigger.ConversationID, "error", err)
				return
			}
			chunkBuf.WriteString(chunk.Content.Text)
			if replyDue(chunkBuf.Len(), chunk.Content.Text) {
				flushChunkBuf()
			}
			return
		}
		// A tool call (or any other event type) interrupts whatever
		// paragraph of reply text was accumulating — flush it first so
		// event_index ordering in the persisted history matches the order
		// things actually happened in.
		flushChunkBuf()
		persistAndPublish(string(e.Kind), "agent", e.Raw)
	}

	// Marks the point the frontend should stop showing "setting up your
	// environment" and switch to "thinking" — see executor.Run's onReady
	// doc comment. Persisted (not just published) like any other event so
	// it survives a page reload and stays visible even once older turns'
	// events page out of the frontend's loaded window.
	onReady := func() {
		persistAndPublish("environment_ready", "system", []byte("{}"))
	}

	result, runErr := h.Executor.Run(runCtx, *cfg, trigger, resume, onEvent, onReady)
	// Whatever's still buffered when the turn ends — successfully,
	// interrupted, or failed — is a genuine partial reply, not scratch
	// state to discard; flush it unconditionally before any of the
	// branches below run, so it's never silently lost.
	flushChunkBuf()
	if runErr != nil {
		// The process itself is shutting down (SIGTERM from a rollout, an
		// eviction or a node drain): ctx, which every turn derives from, is
		// cancelled. Checked before anything else because none of the
		// branches below can record a status on a cancelled ctx, which used
		// to leave the row "running" until the next process's startup
		// reconciliation failed it as orphaned. Any pending control reason
		// is discarded: the turn is lost either way.
		if ctx.Err() != nil {
			h.InFlight.TakeReason(trigger.ConversationID)
			h.recordShutdownInterruption(ctx, trigger, result)
			return nil
		}

		// A canceled runCtx means HandleControl's Interrupt actually fired
		// for this conversation (agent.stop/agent.pause — see registry.
		// Conversations) — an intentional interruption, not a failure. (The
		// process shutting down cancels it too, but that case is handled by
		// the ctx.Err() check above.)
		//
		// A DeadlineExceeded runCtx is executor.go's own turn timeout (see
		// defaultTimeoutMinutes) — deliberately marked "failed" here rather
		// than mirroring executor.py's _post_turn_status, which maps an
		// analogous polling timeout to a *successful* "finished" status.
		// That read as more confusing than useful to carry forward: a
		// timed-out turn that never actually completed looks identical to
		// one that did, from the conversation's own status field.
		if errors.Is(runErr, context.Canceled) {
			// Which control message actually fired — see registry.
			// Conversations.TakeReason. Must be read before InFlight.
			// Unregister (deferred above) clears it; "not found" fails safe
			// to a full stop rather than assuming a pause and leaving a
			// container no one will ever reattach to.
			reason, ok := h.InFlight.TakeReason(trigger.ConversationID)
			if !ok {
				reason = registry.ReasonStop
			}

			if isChat && trigger.EnvironmentID == nil && reason == registry.ReasonPause {
				// Interrupt-only pause — mirrors _keep_sandbox_alive's
				// is_chat && !errored && !shutdown case (a pause is never
				// "errored" or "shutdown"): keep the sandbox alive for the
				// conversation's next reply instead of tearing it down.
				//
				// Scoped to EnvironmentID == nil like the natural-finish
				// branch below: a chat conversation attached to a static
				// environment must still end this turn in a terminal status
				// (see that branch's own doc comment), so an interrupt for
				// one of these falls through to the full stop below instead.
				h.keepSandboxAlive(trigger, result)
				if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "paused", nil); err != nil {
					h.Log.Warn("agent-runner: failed to record paused status",
						"conversation_id", trigger.ConversationID, "error", err)
				}
				h.publishNonTerminalStatus(ctx, trigger, "agent.conversation.paused")
				h.Log.Info("agent-runner: conversation paused (chat sandbox kept alive)",
					"conversation_id", trigger.ConversationID)
				return nil
			}

			h.tearDownSandbox(ctx, trigger, result)
			stopped, err := h.ConvRepo.StopRunningConversation(ctx, trigger.ConversationID)
			if err != nil {
				h.Log.Warn("agent-runner: failed to record stopped status",
					"conversation_id", trigger.ConversationID, "error", err)
			} else if stopped {
				h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "stopped", "agent.conversation.stopped")
			}
			h.Log.Info("agent-runner: conversation stopped",
				"conversation_id", trigger.ConversationID)
			return nil
		}

		h.tearDownSandbox(ctx, trigger, result)
		errMsg := runErr.Error()
		interruptReason := interruptReasonFor(runErr)
		// A rate-limit or out-of-credits response from the LLM provider
		// reads, in its raw wrapped form, as an unhelpful blob of relayed
		// HTTP status/JSON (see acp.ClassifyProviderError's doc comment) —
		// swap it for a plain-language message so the user sees what
		// actually happened instead of a generic failure. The raw error is
		// still captured below via h.Log.Error for debugging.
		kind, classified := acp.ClassifyProviderError(runErr)
		if classified {
			errMsg = kind.FriendlyMessage()
		}

		// A classified provider error is something the user can fix outside
		// this conversation (top up billing, wait out a rate limit) and
		// then just retry — unlike an unrecognized failure, it shouldn't
		// dead-end the conversation the way "failed" does (canReply goes
		// false once a conversation is terminal). Left "paused" instead, the
		// same non-terminal status a normal successful turn ends on, so the
		// composer stays enabled; the next message cold-starts a fresh
		// sandbox exactly like a brand new conversation would, since this
		// turn's (broken) sandbox was already torn down above and never
		// registered in ChatSandboxes. Scoped to isChat: "paused" and
		// canReply are chat-specific concepts (see the natural-finish
		// branch below) — a task-triggered conversation has no retry path
		// through the UI regardless of status.
		//
		// Also scoped to EnvironmentID == nil, same as the natural-finish
		// branch below: canReplyToConversation already treats every
		// environment-attached conversation as always replyable regardless
		// of status (see its own doc comment), so "paused" buys nothing
		// there and would only break the "ends every turn in a terminal
		// status" invariant those conversations otherwise hold.
		if classified && isChat && trigger.EnvironmentID == nil {
			if err := h.ConvRepo.UpdateStatusInterrupted(ctx, trigger.ConversationID, "paused", &errMsg, interruptReason); err != nil {
				h.Log.Warn("agent-runner: failed to record paused-after-provider-error status",
					"conversation_id", trigger.ConversationID, "error", err)
			}
			h.publishNonTerminalStatus(ctx, trigger, "agent.conversation.paused")
			h.Log.Warn("agent-runner: conversation turn hit a recoverable provider error, left paused for retry",
				"conversation_id", trigger.ConversationID, "kind", kind, "error", runErr)
			return nil
		}

		if err := h.ConvRepo.UpdateStatusInterrupted(ctx, trigger.ConversationID, "failed", &errMsg, interruptReason); err != nil {
			h.Log.Warn("agent-runner: failed to record failure status",
				"conversation_id", trigger.ConversationID, "error", err)
		}
		h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "failed", "agent.conversation.failed")
		// The run itself failing isn't a transient infra condition to
		// retry — the failure is already recorded, so ack (return nil)
		// rather than leave it stuck redelivering forever.
		h.Log.Error("agent-runner: conversation failed",
			"conversation_id", trigger.ConversationID, "interrupt_reason", interruptReason, "error", runErr)
		return nil
	}

	// Carried into the UpdateStatus calls below (paused/finished) instead of
	// being persisted as a conversation_events row: it used to render as an
	// ordinary chat bubble, which looked inconsistent with a classified
	// provider error (see acp.ClassifyProviderError) — the exact same "out
	// of tokens/credits" cause renders as a plain message here but as a
	// distinct ConversationErrorBox there, purely because goose swallowed
	// this one internally instead of surfacing it as an ACP error. Routing
	// both through conversation.error_message unifies the presentation.
	var noOutputMsg *string
	if !producedOutput {
		msg := "I wasn't able to generate a reply for this message. This can happen if the LLM provider was rate-limited, out of credits, or had a temporary outage. Please try again in a moment."
		noOutputMsg = &msg
	}

	stopReasonJSON, _ := json.Marshal(map[string]string{"stopReason": result.StopReason})
	if err := h.ConvRepo.InsertEvent(
		ctx, uuid.New(), trigger.ConversationID, "turn_end", "system", eventIndex, stopReasonJSON, time.Now().UTC(),
	); err != nil {
		h.Log.Warn("agent-runner: failed to persist turn_end event",
			"conversation_id", trigger.ConversationID, "error", err)
	}
	if pubErr := h.Publisher.PublishEvent(
		ctx, trigger.ConversationID, trigger.ProjectID,
		"turn_end", "system", eventIndex, stopReasonJSON, "finished",
	); pubErr != nil {
		h.Log.Warn("agent-runner: failed to publish turn_end event",
			"conversation_id", trigger.ConversationID, "error", pubErr)
	}

	// A separate row from turn_end (not folded into its payload) so
	// services/api's conversationCols can sum input_tokens/output_tokens/
	// total_tokens and read the latest cost_usd across every turn via a
	// plain `event_type = 'turn_usage'` filter — mirrors iteration_count's
	// own live-computed-from-events pattern (see migration
	// 000026_drop_conversation_iteration_count.sql) rather than a stored,
	// incrementally-updated column on agent_conversations that could drift
	// out of sync the same way that dropped column did. Never published over
	// PublishRealtime — like turn_end, this has no place in the live chat
	// transcript.
	if result.Usage != nil || latestCostUSD != nil {
		eventIndex++
		usagePayload := map[string]any{}
		if result.Usage != nil {
			usagePayload["input_tokens"] = result.Usage.InputTokens
			usagePayload["output_tokens"] = result.Usage.OutputTokens
			usagePayload["total_tokens"] = result.Usage.TotalTokens
		}
		if latestCostUSD != nil {
			usagePayload["cost_usd"] = *latestCostUSD
		}
		usageJSON, _ := json.Marshal(usagePayload)
		if err := h.ConvRepo.InsertEvent(
			ctx, uuid.New(), trigger.ConversationID, "turn_usage", "system", eventIndex, usageJSON, time.Now().UTC(),
		); err != nil {
			h.Log.Warn("agent-runner: failed to persist turn_usage event",
				"conversation_id", trigger.ConversationID, "error", err)
		}
		if pubErr := h.Publisher.PublishEvent(
			ctx, trigger.ConversationID, trigger.ProjectID,
			"turn_usage", "system", eventIndex, usageJSON, "finished",
		); pubErr != nil {
			h.Log.Warn("agent-runner: failed to publish turn_usage event",
				"conversation_id", trigger.ConversationID, "error", pubErr)
		}
	}

	// Best-effort: copy goose's own current session title onto the
	// conversation, so the Conversations list (apps/web) can show a real
	// name instead of falling back to the agent's name. Never fails the
	// turn — a naming enhancement, not a correctness requirement — and
	// UpdateTitleFromGoose's own WHERE clause already no-ops once the user
	// has renamed the conversation directly, so no check is needed here.
	// GooseNewSessionDefaultTitle is goose's own placeholder for "nothing
	// has named this session yet" (see its doc comment) — skip persisting
	// that, so a still-unnamed conversation keeps using the frontend's
	// existing agent-name fallback instead of literally showing "New Chat".
	sessionInfoCtx, cancelSessionInfo := context.WithTimeout(ctx, sessionInfoTimeout)
	title, infoErr := result.Client.SessionInfo(sessionInfoCtx, result.SessionID)
	cancelSessionInfo()
	if infoErr != nil {
		h.Log.Warn("agent-runner: session/info failed, skipping title update",
			"conversation_id", trigger.ConversationID, "error", infoErr)
	} else if title != "" && title != acp.GooseNewSessionDefaultTitle {
		if err := h.ConvRepo.UpdateTitleFromGoose(ctx, trigger.ConversationID, title); err != nil {
			h.Log.Warn("agent-runner: failed to update conversation title from goose",
				"conversation_id", trigger.ConversationID, "error", err)
		}
	}

	if isChat && trigger.EnvironmentID == nil {
		// A natural finish for an ephemeral chat conversation pauses rather
		// than ends — mirrors _keep_sandbox_alive: is_chat && !errored &&
		// !shutdown is also true for an ordinary successful turn, not just
		// an interrupt-only pause.
		//
		// A chat conversation attached to a static environment skips this
		// and falls through to the finished/tearDownSandbox tail below
		// instead, exactly like an ACP conversation — which never reaches
		// "paused" at all (see SendChatMessage's own doc comment in
		// services/api). keepSandboxAlive's own EnvironmentID guard already
		// makes it a no-op for one of these regardless (there's no
		// in-memory resume handle to keep: every reply just re-attaches
		// fresh against the still-running container via
		// executor.coldStartEnvironment), so "paused" bought nothing here
		// but an extra, redundant non-terminal status hop before the user
		// could reply again.
		h.keepSandboxAlive(trigger, result)
		if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "paused", noOutputMsg); err != nil {
			return fmt.Errorf("mark conversation %s paused: %w", trigger.ConversationID, err)
		}
		h.publishNonTerminalStatus(ctx, trigger, "agent.conversation.paused")
		h.Log.Info("agent-runner: conversation paused (chat sandbox kept alive)",
			"conversation_id", trigger.ConversationID, "stop_reason", result.StopReason)
		return nil
	}

	// provider_cli keeps its ACP client alive across turns instead of
	// tearing it down here, same status outcome either way ("finished") —
	// see ProviderCLIEnvClients' own doc comment on why this is the one
	// agent type that needs it. Every other environment-attached agent type
	// (llm, acp) still tears down and reattaches fresh next turn, exactly as
	// before: their own provider replays history correctly on session/load
	// regardless of connection reuse, so a persistent connection would only
	// add complexity for no behavioral gain.
	if cfg.AgentType == agent.AgentTypeProviderCLI {
		h.keepProviderCLIClientAlive(ctx, trigger, result)
	} else {
		h.tearDownSandbox(ctx, trigger, result)
	}
	if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "finished", noOutputMsg); err != nil {
		return fmt.Errorf("mark conversation %s finished: %w", trigger.ConversationID, err)
	}
	h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "finished", "agent.conversation.finished")

	h.Log.Info("agent-runner: conversation finished",
		"conversation_id", trigger.ConversationID, "stop_reason", result.StopReason)
	return nil
}

// addPreviousAttempt tells a retry what the run it re-runs already did. Best
// effort: without the history the retry runs like any first attempt.
func (h *Handler) addPreviousAttempt(ctx context.Context, trigger *agent.Trigger) {
	prev, err := h.ConvRepo.GetPreviousAttempt(ctx, trigger.ConversationID)
	if err != nil {
		h.Log.Warn("agent-runner: failed to read the previous attempt, retrying without it",
			"conversation_id", trigger.ConversationID, "error", err)
		return
	}
	if prev != nil {
		trigger.PreviousAttempt = executor.FormatPreviousAttempt(*prev)
	}
}

// dispatchACP hands trigger off to its acp-type agent's connected local
// bridge — mirrors worker.py's _process_trigger branching to
// dispatch_acp_trigger. Returns nil (not found) the same way the caller's
// prior ErrNotLLMAgent no-op did if trigger.AgentID turns out not to name
// an acp-type agent either (a routing bug upstream, not something to
// surface as a retryable failure).
func (h *Handler) dispatchACP(ctx context.Context, trigger agent.Trigger) error {
	cfg, err := h.AgentRepo.FindACPByID(ctx, trigger.AgentID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("resolve acp agent %s: %w", trigger.AgentID, err)
	}
	return h.ACPDispatcher.DispatchTrigger(ctx, trigger, cfg)
}

// disallowedAgentMessage is the error_message of a conversation whose trigger
// Gate rejected. The UI shows this column verbatim.
const disallowedAgentMessage = "This agent is not in agent-runner's AGENT_RUNNER_ALLOWED_AGENT_IDS, so the turn " +
	"was not run. Allow the agent there, restart agent-runner, then retry."

// failDisallowed fails the conversation of a trigger Gate rejected, then acks
// it by returning nil. services/api marks the conversation "running" before it
// publishes the trigger, so dropping the trigger without a terminal status
// would hold the agent's parallelism slot forever. FailIfNotTerminal leaves a
// conversation the user stopped or paused in the meantime alone. Detached from
// ctx for the same reason as recordShutdownInterruption: a shutdown between the
// status write and its publication would leave the agent's queue stuck.
func (h *Handler) failDisallowed(ctx context.Context, trigger agent.Trigger) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownStatusTimeout)
	defer cancel()
	failed, err := h.ConvRepo.FailIfNotTerminal(ctx, trigger.ConversationID, disallowedAgentMessage, agent.InterruptError)
	if err != nil {
		return err
	}
	if !failed {
		return nil
	}
	h.Log.Warn("agent-runner: agent is not allowed on this runner; failing conversation",
		"conversation_id", trigger.ConversationID, "agent_id", trigger.AgentID)
	projectID, ownerAccountID, err := h.ConvRepo.GetConversationRealtimeContext(ctx, trigger.ConversationID)
	if err != nil {
		h.Log.Warn("agent-runner: failed to resolve realtime context for a disallowed agent's conversation",
			"conversation_id", trigger.ConversationID, "error", err)
	} else if err := h.Publisher.PublishRealtime(ctx, projectID, trigger.ConversationID, "agent.conversation.failed", nil, ownerAccountID); err != nil {
		h.Log.Warn("agent-runner: failed to publish realtime status",
			"conversation_id", trigger.ConversationID, "status", "failed", "error", err)
	}
	if err := h.Publisher.PublishConversationStatus(ctx, trigger.ConversationID, "failed"); err != nil {
		h.Log.Warn("agent-runner: failed to publish conversation status",
			"conversation_id", trigger.ConversationID, "status", "failed", "error", err)
	}
	return nil
}

// dispatchACPControl forwards a stop_turn/pause_turn control message to
// conversationID's owning agent's bridge, if that agent turns out to be
// acp-type — mirrors worker.py's _handle_control checking
// get_conversation_agent_type before falling through to
// acp_bridge.dispatch. Returns false (nothing dispatched) for an llm-type
// or unresolvable conversation, letting HandleControl's caller continue to
// its own next fallback.
func (h *Handler) dispatchACPControl(ctx context.Context, conversationID uuid.UUID, messageType string) bool {
	return h.dispatchToACPBridge(ctx, conversationID, map[string]any{"type": messageType})
}

// dispatchToACPBridge sends message, completed with the conversation's id, to
// the bridge of the conversation's agent. It reports whether that is an acp
// agent with a connected bridge.
func (h *Handler) dispatchToACPBridge(ctx context.Context, conversationID uuid.UUID, message map[string]any) bool {
	agentID, agentType, err := h.ConvRepo.GetConversationAgentType(ctx, conversationID)
	if err != nil {
		return false
	}
	if agentType != "acp" {
		return false
	}
	message["conversation_id"] = conversationID.String()
	dispatched, err := h.ACPRegistry.Dispatch(ctx, agentID, message)
	if err != nil {
		h.Log.Warn("agent-runner: failed to dispatch control message to acp bridge",
			"conversation_id", conversationID, "agent_id", agentID, "type", message["type"], "error", err)
		return false
	}
	return dispatched
}

// keepSandboxAlive registers result's sandbox in ChatSandboxes so the next
// reply in this chat conversation can reattach to it instead of cold-
// starting — call only for a chat trigger reaching a natural finish or an
// interrupt-only pause (never on error or a full stop).
func (h *Handler) keepSandboxAlive(trigger agent.Trigger, result executor.Result) {
	if trigger.EnvironmentID != nil {
		// Static environments have no in-memory resume registry — every
		// turn re-attaches fresh via executor.coldStartEnvironment against
		// the still-running container instead (see that method's doc
		// comment and docs/ai-agent/environment-management.md's "no new
		// in-memory registry" design choice). Registering here would also
		// be wrong on its own terms: result.Handle is nil for this path
		// (coldStartEnvironment returns no sandbox.Handle), so a later
		// TeardownPausedChatSandbox popping this entry would call
		// Executor.StopSandbox(nil) against the shared container's
		// identity, not a real per-conversation one.
		return
	}
	h.ChatSandboxes.Set(trigger.ConversationID, &chatsandbox.State{
		Handle:         result.Handle,
		Client:         result.Client,
		SessionID:      result.SessionID,
		ProjectID:      trigger.ProjectID,
		ActorAccountID: trigger.ActorAccountID,
		LastActiveAt:   time.Now(),
	})
}

// keepProviderCLIClientAlive registers result's ACP client in
// ProviderCLIEnvClients so this conversation's next turn can reattach to it
// with a plain session/prompt instead of a fresh connection's session/load
// — see that field's own doc comment for why a provider_cli environment
// conversation needs this when an ordinary llm/acp one doesn't. Call only
// on a turn's natural finish, mirroring keepSandboxAlive's own scoping
// (never on error or an interrupt — see tearDownSandbox, still used for
// those paths even for a provider_cli conversation, which also pops any
// entry this function previously registered).
//
// Handle is deliberately left nil (same reasoning as keepSandboxAlive's own
// EnvironmentID-guarded case): the shared environment container is never
// this registry's to stop, only the local *acp.Client connection is.
func (h *Handler) keepProviderCLIClientAlive(ctx context.Context, trigger agent.Trigger, result executor.Result) {
	h.ProviderCLIEnvClients.Set(trigger.ConversationID, &chatsandbox.State{
		Client:         result.Client,
		SessionID:      result.SessionID,
		ProjectID:      trigger.ProjectID,
		ActorAccountID: trigger.ActorAccountID,
		LastActiveAt:   time.Now(),
	})
	// tearDownSandbox's own environment branch normally does this bump —
	// bypassed here since this path calls neither it nor that branch, but a
	// kept-alive turn is exactly as much "activity" for the idle-environment
	// reaper's purposes as a torn-down one.
	if h.EnvironmentRepo != nil && trigger.EnvironmentID != nil {
		if err := h.EnvironmentRepo.TouchEnvironment(context.WithoutCancel(ctx), *trigger.EnvironmentID); err != nil {
			h.Log.Warn("agent-runner: failed to touch environment after turn",
				"conversation_id", trigger.ConversationID, "environment_id", *trigger.EnvironmentID, "error", err)
		}
	}
}

// tearDownSandbox stops the sandbox in result (if any was actually reached)
// and removes any ChatSandboxes/ProviderCLIEnvClients entry for this
// conversation — both Pops are harmless no-ops for a trigger/agent type that
// never registers in that particular registry, so this is safe to call
// unconditionally on every non-keep-alive path (error, full stop, or an
// ordinary finish for an agent type that doesn't keep its client alive).
//
// For an environment-backed turn it also asks goose to close the ACP session
// before dropping the local client (best-effort, short detached timeout), so
// a durable environment's long-lived goose serve releases that session's
// in-memory agent and MCP subprocesses instead of accumulating them until
// the container is recreated or runs out of memory.
func (h *Handler) tearDownSandbox(ctx context.Context, trigger agent.Trigger, result executor.Result) {
	h.ChatSandboxes.Pop(trigger.ConversationID)
	h.ProviderCLIEnvClients.Pop(trigger.ConversationID)

	if trigger.EnvironmentID != nil {
		if err := closeACPSession(ctx, result.Client, result.SessionID); err != nil && h.Log != nil {
			h.Log.Warn("agent-runner: failed to close environment acp session",
				"conversation_id", trigger.ConversationID,
				"environment_id", *trigger.EnvironmentID,
				"session_id", result.SessionID,
				"error", err)
		}
	}
	result.Client.Close()

	if trigger.EnvironmentID != nil {
		// Static environments are never torn down as a side effect of a
		// conversation turn ending — see
		// docs/ai-agent/environment-management.md's "Conversation attach
		// path": stopping the shared container is exclusively the idle
		// reaper's job (cmd/agent-runner/main.go's reapIdleEnvironments) or
		// an explicit user Stop action via services/api's internal
		// endpoint, never a per-turn or per-conversation-end side effect
		// here. All this does is close the local client connection (above)
		// and bump last_active_at so the idle reaper's clock reflects this
		// turn having just happened.
		//
		// TeardownPausedChatSandbox has no equivalent branch to add: it
		// only ever tears down a ChatSandboxes-registered entry, and
		// keepSandboxAlive's own EnvironmentID guard means a static
		// environment's conversation is never registered there in the
		// first place — so that function already naturally never touches
		// an environment's shared container, with nothing further needed.
		if h.EnvironmentRepo != nil {
			if err := h.EnvironmentRepo.TouchEnvironment(context.WithoutCancel(ctx), *trigger.EnvironmentID); err != nil {
				h.Log.Warn("agent-runner: failed to touch environment after turn",
					"conversation_id", trigger.ConversationID, "environment_id", *trigger.EnvironmentID, "error", err)
			}
		}
		return
	}

	if result.Handle == nil {
		return
	}
	if err := h.Executor.StopSandbox(context.WithoutCancel(ctx), result.Handle); err != nil {
		h.Log.Warn("agent-runner: failed to stop sandbox",
			"conversation_id", trigger.ConversationID, "error", err)
	}
}

// HandleControl processes a stop/pause/heartbeat directive for a
// conversation. For stop/pause, if a turn is actually in flight on this
// replica, the real work (the "stopped"/"paused" status write and its
// publishes) happens in Handle itself once it observes runCtx cancel —
// HandleControl's job there is only to make that cancellation happen, with
// the right InterruptReason so Handle knows which one fired.
//
// Stop has a second case Handle can never see: a chat conversation *paused
// between turns*, with no turn in flight at all — mirrors worker.py's
// _handle_control falling through to teardown_paused_chat_sandbox when
// stop_events has no entry for this conversation.
func (h *Handler) HandleControl(ctx context.Context, c messaging.Control) error {
	switch c.Type {
	case messaging.ControlStop:
		if h.InFlight.InterruptWithReason(c.ConversationID, registry.ReasonStop) {
			return nil
		}
		if h.dispatchACPControl(ctx, c.ConversationID, "stop_turn") {
			return nil
		}
		if h.TeardownPausedChatSandbox(ctx, c.ConversationID) {
			h.Log.Info("agent-runner: stopped a paused chat sandbox via control message",
				"conversation_id", c.ConversationID)
			return nil
		}
		if h.TeardownIdleProviderCLIClient(c.ConversationID) {
			h.Log.Info("agent-runner: closed an idle provider_cli client via control message",
				"conversation_id", c.ConversationID)
			return nil
		}
		h.Log.Info("agent-runner: control message for a conversation not running on this replica",
			"conversation_id", c.ConversationID, "type", c.Type)

	case messaging.ControlPause:
		if h.InFlight.InterruptWithReason(c.ConversationID, registry.ReasonPause) {
			return nil
		}
		if h.dispatchACPControl(ctx, c.ConversationID, "pause_turn") {
			return nil
		}
		// No-op if nothing is running — this is the assistant-UI stop
		// button; a chat conversation already paused between turns has
		// nothing further to interrupt (mirrors worker.py's pause
		// branch, which has no teardown_paused_chat_sandbox-equivalent
		// fallback).
		h.Log.Info("agent-runner: control message for a conversation not running on this replica",
			"conversation_id", c.ConversationID, "type", c.Type)

	case messaging.ControlHeartbeat:
		// Refreshes a paused chat sandbox's idle timer — see
		// chatsandbox.Registry.Touch and the idle reaper in
		// cmd/agent-runner/main.go. A no-op (nothing to refresh) for every
		// other case: no chat sandbox for this conversation, or a mismatched
		// project_id (Touch's own cross-check).
		h.ChatSandboxes.Touch(c.ConversationID, c.ProjectID)

	case messaging.ControlPermissionAnswer:
		// The request stays open when the bridge is away: it is the bridge
		// that closes it, so the person can answer again.
		if !h.dispatchToACPBridge(ctx, c.ConversationID, map[string]any{
			"type":        "permission_answer",
			"request_id":  c.Answer.RequestID,
			"option_id":   c.Answer.OptionID,
			"answered_by": c.Answer.AnsweredBy,
		}) {
			h.Log.Warn("agent-runner: permission answer not delivered: the agent's bridge is not connected",
				"conversation_id", c.ConversationID)
		}
	}
	return nil
}

// TeardownPausedChatSandbox tears down conversationID's paused chat sandbox
// if one is registered — mirrors executor.py's teardown_paused_chat_sandbox.
// Returns false (nothing to do) if none is found, which HandleControl's
// stop case treats as "not running on this replica" the same as before this
// existed. Exported so cmd/agent-runner/main.go's idle reaper can call the
// same teardown HandleControl's stop path uses, instead of a second
// hand-copied version drifting out of sync with it.
//
// Safe against the race teardown_paused_chat_sandbox's own docstring calls
// out (a turn for this conversation starting concurrently on this replica):
// Handle registers with InFlight *before* it reads ChatSandboxes.Get (see
// Handle's own comment on that ordering), so the InFlight.IsRegistered check
// below reliably catches an in-progress turn that has already started
// relying on this sandbox and refuses to tear it down out from under it —
// callers (the idle reaper, HandleControl's stop path) get false back and
// simply treat that conversation as "not idle"/"nothing to stop" this time
// around. If no turn has registered yet, Pop still only succeeds once, so at
// most one of "a turn starts and reattaches" or "this stop tears it down"
// wins, never both partially.
//
// That "IsRegistered reliably catches it" claim only holds because the
// check and the Pop below share resumeLock with Handle's own
// Register-then-Get sequence: on its own, IsRegistered-then-Pop is just as
// much a check-then-act race as Register-then-Get is — a concurrent Handle
// call could Register and Get in the gap between this function's own check
// and its Pop, no less than this function could Pop in the gap Handle's
// comment describes. resumeLock makes the two sequences mutually exclusive
// per conversation_id instead of independently racy, so whichever of
// "resume" or "tear down" reaches the lock first is the one that actually
// happens.
func (h *Handler) TeardownPausedChatSandbox(ctx context.Context, conversationID uuid.UUID) bool {
	unlock := h.resumeLock().Lock(conversationID)
	registered := h.InFlight.IsRegistered(conversationID)
	var state *chatsandbox.State
	var ok bool
	if !registered {
		state, ok = h.ChatSandboxes.Pop(conversationID)
	}
	unlock()

	if registered || !ok {
		return false
	}
	state.Client.Close()
	if err := h.Executor.StopSandbox(context.WithoutCancel(ctx), state.Handle); err != nil {
		h.Log.Warn("agent-runner: failed to stop paused chat sandbox",
			"conversation_id", conversationID, "error", err)
	}
	if err := h.ConvRepo.UpdateStatus(ctx, conversationID, "stopped", nil); err != nil {
		h.Log.Warn("agent-runner: failed to record stopped status for paused chat sandbox",
			"conversation_id", conversationID, "error", err)
	}
	h.publishTerminalStatus(ctx, state.ProjectID, conversationID, state.ActorAccountID, "stopped", "agent.conversation.stopped")
	return true
}

// closeACPSession makes a bounded, best-effort ACP session/close call.
// context.WithoutCancel keeps it running when the turn's own context has
// already been cancelled or timed out, while preserving an earlier caller
// deadline (for example recordShutdownInterruption's detached budget) keeps
// shutdown teardown inside the shutdown drain window; otherwise
// sessionCloseTimeout caps an unresponsive goose serve. A nil client or
// empty session id is a no-op.
func closeACPSession(ctx context.Context, client *acp.Client, sessionID string) error {
	if client == nil || sessionID == "" {
		return nil
	}
	deadline := time.Now().Add(sessionCloseTimeout)
	if callerDeadline, ok := ctx.Deadline(); ok && callerDeadline.Before(deadline) {
		deadline = callerDeadline
	}
	closeCtx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	defer cancel()
	return client.CloseSession(closeCtx, sessionID)
}

// TeardownIdleProviderCLIClient closes conversationID's idle-cached ACP
// client, if one is registered — the ProviderCLIEnvClients counterpart to
// TeardownPausedChatSandbox above, called by the idle reaper
// (cmd/agent-runner/main.go's reapIdleProviderCLIClients).
//
// Deliberately much thinner than TeardownPausedChatSandbox: closing this
// client is an internal connection-pooling cleanup, invisible to the
// conversation itself — unlike a paused *chat* sandbox (whose container is
// actually running and costing resources, and whose "paused" status is
// user-visible), the underlying environment container here keeps running
// regardless (docs/ai-agent/environment-management.md's "Conversation
// attach path" — never this registry's to stop), and the conversation's own
// status is already "finished" from its last real turn. So there is no
// sandbox to stop and no status to change: the next turn just reattaches
// fresh via a plain session/new the same way it always did before this
// registry existed, exactly as if this conversation had never been kept
// warm at all — the only thing lost is the connection-reuse optimization
// this idle entry existed to provide, not any conversation-visible state.
//
// Same InFlight/resumeLock race-safety reasoning as
// TeardownPausedChatSandbox — see its own doc comment. The lock is held
// across Pop, session/close, and Client.Close: releasing it before the close
// lets a new trigger register and attach a fresh session with the same id,
// which goose's server-wide on_close_session would then cancel.
func (h *Handler) TeardownIdleProviderCLIClient(conversationID uuid.UUID) bool {
	unlock := h.resumeLock().Lock(conversationID)
	defer unlock()

	if h.InFlight.IsRegistered(conversationID) {
		return false
	}
	state, ok := h.ProviderCLIEnvClients.Pop(conversationID)
	if !ok {
		return false
	}
	if err := closeACPSession(context.Background(), state.Client, state.SessionID); err != nil && h.Log != nil {
		h.Log.Warn("agent-runner: failed to close idle provider_cli acp session",
			"conversation_id", conversationID,
			"session_id", state.SessionID,
			"error", err)
	}
	state.Client.Close()
	return true
}

// runnerShutdownMessage is the error_message a turn lost to this process
// shutting down records, alongside the "runner_shutdown" interrupt reason.
const runnerShutdownMessage = "agent-runner shut down while this turn was running (for example a deploy or a node drain); the turn was lost. Retry it to run it again."

// shutdownStatusTimeout bounds recordShutdownInterruption's and
// failDisallowed's writes, which run on a context detached from the (possibly
// already cancelled) process context.
// Kept inside messaging.Consumer.WaitForInFlight's drain window in main and
// the 10s `docker stop` default grace period.
const shutdownStatusTimeout = 5 * time.Second

// recordShutdownInterruption ends a turn that this process's own shutdown
// cut off: "failed" with the "runner_shutdown" reason, published like any
// other failure so services/api advances the agent's queue and resumes a
// waiting automation. ctx is cancelled by then, so the status is written
// first, on a detached bounded context, before the sandbox teardown that
// may take longer.
func (h *Handler) recordShutdownInterruption(ctx context.Context, trigger agent.Trigger, result executor.Result) {
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownStatusTimeout)
	defer cancel()
	errMsg := runnerShutdownMessage
	if err := h.ConvRepo.UpdateStatusInterrupted(detached, trigger.ConversationID, "failed", &errMsg, agent.InterruptRunnerShutdown); err != nil {
		h.Log.Warn("agent-runner: failed to record shutdown interruption",
			"conversation_id", trigger.ConversationID, "error", err)
	}
	h.publishTerminalStatus(detached, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "failed", "agent.conversation.failed")
	h.tearDownSandbox(detached, trigger, result)
	h.Log.Info("agent-runner: conversation interrupted by shutdown",
		"conversation_id", trigger.ConversationID)
}

// interruptReasonFor maps a failed turn's error to the interrupt reason
// recorded with it (one of the agent.Interrupt* values). Ordered from the
// most to the least specific cause: a sandbox that never started because it
// timed out is a start failure, not a turn timeout.
func interruptReasonFor(err error) string {
	switch {
	case errors.Is(err, acp.ErrMaxToolCalls):
		return agent.InterruptMaxToolCalls
	case errors.Is(err, executor.ErrSandboxStart):
		return agent.InterruptSandboxStartFailed
	}
	if kind, ok := acp.ClassifyProviderError(err); ok {
		if reason := providerInterruptReason(kind); reason != "" {
			return reason
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return agent.InterruptTimeout
	}
	return agent.InterruptError
}

// providerInterruptReason maps a classified provider error to its interrupt
// reason, or "" for a kind with no specific reason.
func providerInterruptReason(kind acp.ProviderErrorKind) string {
	switch kind {
	case acp.ProviderErrorRateLimited:
		return agent.InterruptProviderRateLimit
	case acp.ProviderErrorQuotaExceeded:
		return agent.InterruptProviderCredits
	}
	return ""
}

// publishTerminalStatus mirrors run_conversation's post-turn publishing for
// a terminal (finished/failed/stopped) status: PublishRealtime so any
// connected client updates immediately, plus PublishConversationStatus so
// services/api's automation engine can durably resume a graph walk paused
// waiting on this conversation — see StreamAgentConversationStatus's doc
// comment for why that needs its own durable stream rather than reusing
// the pub/sub realtime path. Best-effort: a failure here is logged, not
// returned — the conversation's own DB status is already the source of
// truth and was written by the caller before this runs.
func (h *Handler) publishTerminalStatus(ctx context.Context, projectID, conversationID uuid.UUID, actorAccountID *uuid.UUID, status, realtimeEventType string) {
	if err := h.Publisher.PublishRealtime(
		ctx, projectID, conversationID, realtimeEventType, nil, actorAccountID,
	); err != nil {
		h.Log.Warn("agent-runner: failed to publish realtime status",
			"conversation_id", conversationID, "status", status, "error", err)
	}
	if err := h.Publisher.PublishConversationStatus(ctx, conversationID, status); err != nil {
		h.Log.Warn("agent-runner: failed to publish conversation status",
			"conversation_id", conversationID, "status", status, "error", err)
	}
}

// publishNonTerminalStatus is publishTerminalStatus's "paused" counterpart:
// PublishRealtime only, never PublishConversationStatus — "paused" isn't a
// terminal status (see agentdom.ConversationStatus.IsTerminal in
// services/api and PublishConversationStatus's own doc comment), so nothing
// should durably resume an automation graph walk on it the way a real
// terminal status does.
func (h *Handler) publishNonTerminalStatus(ctx context.Context, trigger agent.Trigger, realtimeEventType string) {
	if err := h.Publisher.PublishRealtime(
		ctx, trigger.ProjectID, trigger.ConversationID, realtimeEventType, nil, trigger.ActorAccountID,
	); err != nil {
		h.Log.Warn("agent-runner: failed to publish realtime status",
			"conversation_id", trigger.ConversationID, "event_type", realtimeEventType, "error", err)
	}
}
