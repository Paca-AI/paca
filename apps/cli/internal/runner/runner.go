// Package runner drives local ACP conversations and reports events back
// over the bridge. It's the Go, OpenHands-free replacement for the old
// bridge's runner.py: instead of wrapping the OpenHands SDK's
// Conversation/ACPAgent, it speaks ACP directly (via internal/acpclient) to
// the spawned coding CLI and forwards session/update notifications using
// the same event vocabulary services/agent-runner/internal/handler already
// established for Goose-in-sandbox conversations (user_message /
// agent_message_chunk / agent_thought_chunk / tool_call / tool_call_update
// / turn_end) — no OpenHands-shaped event types, and no need for the old
// bridge's text-reordering relay, since ACP already streams narration in
// position relative to the tool calls it describes.
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Paca-AI/paca/apps/cli/internal/acpclient"
	"github.com/Paca-AI/paca/apps/cli/internal/bridge"
	"github.com/Paca-AI/paca/apps/cli/internal/provider"
)

// interruptGracePeriod bounds how long Interrupt waits for the agent to
// honor session/cancel and let the in-flight Prompt call return normally
// before forcing the issue (cancelling the turn's context and killing the
// subprocess). session/cancel is defined as a notification the agent is
// expected to act on promptly, but nothing guarantees a given ACP CLI
// actually does.
const interruptGracePeriod = 15 * time.Second

// lateOutputGracePeriod bounds how long a turn that returned from
// session/prompt without any visible agent output waits for a straggler
// session/update before it is finalized. ACP requires every update to be
// streamed before the prompt response, but some implementations answer
// stopReason end_turn first and emit the assistant text afterwards (OpenCode
// 2.x — see #835 and anomalyco/opencode#17505). Preserving that late text is
// preferable to reporting an empty turn; the bound keeps an agent that never
// emits anything from holding the conversation open indefinitely.
const lateOutputGracePeriod = 5 * time.Second

// lateOutputSettlePeriod is how long the runner waits after the last late
// chunk before finalizing, so a burst of late updates is flushed as one turn
// instead of being split across the turn boundary.
const lateOutputSettlePeriod = 250 * time.Millisecond

// outboundQueueSize bounds each conversation's own local event queue (see
// conversationState.outbound) — deliberately far larger than
// bridge.outboxSize, since this buffer's job is to absorb the entire gap
// between event production and the bridge connection coming back, not just
// smooth over a brief hiccup. Still finite rather than truly unbounded so a
// conversation can't grow without limit forever, but reaching this many
// undelivered messages needs a genuinely extreme, sustained outage.
const outboundQueueSize = 100_000

// conversationState is one active or resumable conversation — mirrors the
// old bridge's _ConversationHandle, but the ACP session (subprocess +
// sessionID) is established lazily on the first turn rather than eagerly at
// start_turn time, and torn down explicitly rather than implicitly by the
// OpenHands SDK.
type conversationState struct {
	// acpProvider/command are set once, on the conversation's first
	// start_turn, and read (without further locking) only by the single
	// goroutine runTurn spawns per turn — safe under Go's memory model
	// because they're written before the `go` statement that starts that
	// goroutine.
	acpProvider string
	command     []string
	// model/effort are the agent's optional model and reasoning-effort
	// selections ("" = provider default), captured with the command and
	// applied once after session/new.
	model  string
	effort string
	// autoApprove is the agent's setting for the current turn. When it is off,
	// a person answers the agent's permission requests (see permission.go).
	// sessionAutoApprove is the value client was started with. Written before
	// runTurn's goroutine starts, like command.
	autoApprove        bool
	sessionAutoApprove bool

	// key is the session key (see Runner.sessionKeyFor) this state is stored
	// under; set once at creation and used to persist/restore the ACP
	// sessionId. loading is true while session/load replays history, so the
	// replayed updates are dropped rather than re-forwarded as new events.
	key     string
	loading atomic.Bool

	mu          sync.Mutex
	turnRunning bool
	turnCancel  context.CancelFunc
	// turnDone is closed when the current turn's goroutine finishes —
	// lets Interrupt's grace-period timer stop waiting early instead of
	// always sleeping the full interruptGracePeriod.
	turnDone chan struct{}
	// finishRequested is set by a pause_turn Interrupt (the composer's stop
	// button) so the turn, once it unwinds, reports "finished" — nothing else
	// writes that status for an ACP conversation, which has no
	// "paused"/waiting-for-reply state. It is named for the status it causes
	// while the wire message stays pause_turn. "finished" is terminal, so a
	// stop_turn that follows must clear it or it would overwrite "stopped".
	// Reset at the start of every turn. Guarded by mu.
	finishRequested bool

	// currentConversationID/currentProjectID identify the conversation whose
	// turn is running right now. With per-task (or per-agent) session scope a
	// single conversationState — one ACP subprocess — is reused across MORE
	// than one Paca conversation, so the conversation an event belongs to
	// changes turn-to-turn and can no longer be captured once in the spawn
	// closure. runTurn stamps these under mu before doing any work; the ACP
	// stdout goroutine's onUpdate closure reads them (via currentIDs) so each
	// event is attributed to the turn actually in flight. Guarded by mu.
	currentConversationID string
	currentProjectID      string

	// lastActivity is refreshed whenever a turn starts or finishes; the idle
	// sweeper (see Runner.sweepIdle) evicts a session that has been idle
	// longer than the configured timeout. Guarded by mu.
	lastActivity time.Time

	// client/sessionID are set once the ACP session is established and
	// reused across every later turn of this same conversation — a chat
	// conversation reattaches to the same subprocess rather than spawning
	// a new one per turn, mirroring the old bridge's one-Conversation-
	// per-conversation_id model.
	client    *acpclient.Client
	sessionID string

	chunks *chunkBuffer

	// turnCostUSD is the current turn's latest reported cost, set from
	// "usage_update" session/update notifications (see recordUsageUpdate)
	// and read back once the turn's client.Prompt call returns (see
	// emitTurnUsage) — mirrors handler.Handler's latestCostUSD local
	// variable, but must live on conversationState rather than as a runTurn
	// local since handleUpdate (which observes the notifications) runs on
	// the ACP client's own read goroutine, not runTurn's. Reset to nil at
	// the start of every turn so a later turn with no usage_update at all
	// doesn't inherit a stale cost from an earlier one.
	turnCostUSD *float64

	// turnProducedOutput tracks whether the current turn emitted any visible
	// agent output (reply/thought text, tool calls, plans). Metadata-only
	// updates (available_commands_update, usage_update, etc.) do not set this.
	// Guarded by mu.
	turnProducedOutput bool

	// turnOutputCh is signalled (buffered, never blocking) whenever
	// turnProducedOutput flips from false to true during the current turn.
	// awaitLateOutput waits on it after session/prompt returns, so a reply
	// that arrives just after end_turn is still attributed to this turn.
	// Recreated at the start of every turn. Guarded by mu.
	turnOutputCh chan struct{}

	// turnInterruptCh is closed by Interrupt while the turn is running, so
	// awaitLateOutput stops waiting for late output as soon as the user asks
	// to stop/pause instead of sleeping out the full grace. Created in
	// StartTurn (not runTurn) so a stop that lands before the goroutine starts
	// still closes this turn's channel. Guarded by mu.
	turnInterruptCh chan struct{}

	// turnFinalized is set once runTurn has flushed the turn's chunks and is
	// about to emit turn_end/turn_status. handleUpdate then drops any further
	// update for this turn instead of buffering it into a later turn. Reset
	// at the start of every turn. Guarded by mu.
	turnFinalized bool

	// permissions holds the current turn's unanswered permission requests by
	// request id. Guarded by mu.
	permissions map[string]*pendingPermission

	// outbound is this conversation's own local queue of not-yet-delivered
	// bridge messages (events and turn_status), drained in order by a
	// single dedicated forwardEvents goroutine — see ensureOutbound's doc
	// comment for why sending here must never call bridge.SendFunc
	// directly. Lazily created (via outboundOnce) rather than at
	// conversationState construction time so tests that build one as a
	// plain struct literal still work correctly.
	outboundOnce sync.Once
	outbound     chan map[string]any
}

// Session scope names — how a start_turn is mapped to the ACP subprocess
// ("session") that serves it. See Runner.sessionKeyFor.
const (
	// ScopeConversation is the upstream behavior: one ACP session per Paca
	// conversation. Maximum isolation, but no shared memory even between two
	// conversations on the same task.
	ScopeConversation = "conversation"
	// ScopeTask keys the session by task_id when the trigger carries one
	// (falling back to chat_session_id, then conversation_id), so every
	// conversation on one task — its task_assigned turn, later comment
	// @mentions, task chat — shares a single Claude Code process and its
	// accumulated context. This is the fork's default and reason for being.
	ScopeTask = "task"
	// ScopeAgent keys every conversation to a single session — one persistent
	// process for the whole agent, matching the "channel" model. Maximum
	// memory, zero isolation between tasks.
	ScopeAgent = "agent"
)

// Config tunes how the Runner maps conversations to ACP sessions and when it
// reclaims idle ones. The zero value is valid: Scope defaults to ScopeTask
// and IdleTimeout to 0 (no eviction).
type Config struct {
	// Scope selects the session-keying strategy (see the Scope* constants).
	// An unknown or empty value is normalized to ScopeTask.
	Scope string
	// IdleTimeout, when > 0, reclaims a session that has had no turn for at
	// least this long. Zero disables eviction (upstream's behavior).
	IdleTimeout time.Duration
	// AgentID scopes persisted session ids to one Paca agent.
	AgentID string
	// AuthMethod picks which of the agent's advertised ACP authentication
	// methods to complete (Initialize's authMethods). Empty means: use the
	// only advertised method when there is exactly one, and otherwise skip
	// authentication with a warning naming the available methods.
	AuthMethod string
	// StateDir is where session ids are persisted ("" = the OS user config
	// dir). It is never inside the workspace.
	StateDir string
	// Env is added to the environment of the coding CLI.
	Env []string
	// MCPServers, when set, names the MCP servers of a new session, given the
	// project and conversation of the turn that starts it. Either is empty
	// when a session serves more than one of them.
	MCPServers func(projectID, conversationID string) []acpclient.MCPServer
}

func (c Config) scope() string {
	switch c.Scope {
	case ScopeConversation, ScopeTask, ScopeAgent:
		return c.Scope
	default:
		return ScopeTask
	}
}

// Runner implements bridge.Handler.
type Runner struct {
	workspace   string
	send        bridge.SendFunc
	log         *slog.Logger
	scope       string
	idleTimeout time.Duration
	// authMethod is the configured ACP authentication method id ("" = pick
	// automatically; see Config.AuthMethod).
	authMethod string
	// env is Config.Env.
	env []string
	// mcpServers is Config.MCPServers.
	mcpServers func(projectID, conversationID string) []acpclient.MCPServer
	// lateOutputGrace bounds awaitLateOutput's post-end_turn wait (see
	// lateOutputGracePeriod). A field rather than a constant so tests can
	// shorten it without sleeping out the real grace on every empty turn.
	lateOutputGrace time.Duration

	mu sync.Mutex
	// conversations is keyed by session key (see sessionKeyFor), NOT by
	// conversation_id — under ScopeTask several conversation_ids map to one
	// entry.
	conversations map[string]*conversationState
	// convIndex maps a conversation_id to its session key, so Interrupt
	// (which the bridge calls with a conversation_id) can find the session
	// even when the map is keyed by task. Populated on every StartTurn.
	convIndex map[string]string

	sessions *sessionStore
}

// New builds a Runner rooted at workspace, using send to report events and
// turn_status back over the bridge. Suitable as the newHandler argument to
// bridge.New.
func New(workspace string, cfg Config, log *slog.Logger) func(bridge.SendFunc) bridge.Handler {
	if log == nil {
		log = slog.Default()
	}
	return func(send bridge.SendFunc) bridge.Handler {
		r := &Runner{
			workspace:       workspace,
			send:            send,
			log:             log,
			scope:           cfg.scope(),
			idleTimeout:     cfg.IdleTimeout,
			authMethod:      cfg.AuthMethod,
			mcpServers:      cfg.MCPServers,
			env:             cfg.Env,
			lateOutputGrace: lateOutputGracePeriod,
			conversations:   make(map[string]*conversationState),
			convIndex:       make(map[string]string),
			sessions:        newSessionStore(storePath(cfg.StateDir, workspace, cfg.AgentID)),
		}
		r.sessions.log = log
		if r.idleTimeout > 0 {
			go r.sweepIdle()
		}
		return r
	}
}

// sessionKeyFor derives the session key for a start_turn message under the
// configured scope. The task→chat_session→conversation fallback is what makes
// the fork safe against an unpatched Paca: a server that doesn't send task_id
// yet leaves ScopeTask degrading to exactly ScopeConversation, with no error.
func (r *Runner) sessionKeyFor(msg map[string]any) string {
	conversationID, _ := msg["conversation_id"].(string)
	switch r.scope {
	case ScopeAgent:
		return "agent"
	case ScopeTask:
		if taskID, _ := msg["task_id"].(string); taskID != "" {
			return "task:" + taskID
		}
		if chatID, _ := msg["chat_session_id"].(string); chatID != "" {
			return "chat:" + chatID
		}
		return conversationID
	default: // ScopeConversation
		return conversationID
	}
}

// StartTurn handles a start_turn message: begins a new conversation or
// resumes an existing one, rejecting only when a previous turn for the same
// conversation is still in flight. Returns quickly — the actual ACP work
// runs on a goroutine it spawns.
func (r *Runner) StartTurn(ctx context.Context, msg map[string]any) {
	conversationID, _ := msg["conversation_id"].(string)
	projectID, _ := msg["project_id"].(string)
	message, _ := msg["message"].(string)
	// What the transcript shows as the user's turn: the text they actually
	// typed, without the skill trigger and context sections folded into
	// message. An older server omits the key, so only then fall back to
	// message; a present-but-blank value means no human said anything (a
	// bare task assignment) and records no user_message unless context items
	// were attached.
	displayMessage, ok := msg["display_message"].(string)
	if !ok {
		displayMessage = message
	}
	contextItems, _ := msg["context_items"].([]any)
	if conversationID == "" {
		return
	}

	key := r.sessionKeyFor(msg)

	r.mu.Lock()
	state, exists := r.conversations[key]
	if !exists {
		state = &conversationState{chunks: newChunkBuffer(), key: key}
		r.conversations[key] = state
	}
	// Index this conversation to its session so Interrupt (called by
	// conversation_id) can find the shared session under task keying.
	r.convIndex[conversationID] = key
	// Acquire state.mu while still holding r.mu (lock order: r.mu -> state.mu),
	// then release r.mu. This closes the eviction race: the idle sweeper needs
	// r.mu to reach this state and state.mu (TryLock) to act on it, so holding
	// state.mu continuously from lookup through the turnRunning claim below
	// makes it impossible for the sweeper to unlink and close a session between
	// the moment StartTurn selects it and the moment it marks it busy.
	state.mu.Lock()
	r.mu.Unlock()

	if state.turnRunning {
		state.mu.Unlock()
		// Under ScopeTask two conversations on the same task share one
		// session's single turnRunning gate, so an @mention arriving mid-turn
		// is rejected here rather than queued — the server's watchdog would
		// otherwise fail a queued-and-delayed conversation out from under us.
		r.log.Warn("runner: ignoring start_turn: a previous turn is still running",
			"conversation_id", conversationID, "session_key", key)
		r.reportStatus(state, conversationID, projectID, "failed",
			"The agent is busy with another turn on this task; please retry.")
		return
	}

	if state.client == nil && state.command == nil {
		acpProvider, _ := msg["acp_provider"].(string)
		command, err := provider.ResolveCommand(acpProvider, stringSlice(msg["acp_command"]))
		if err != nil {
			state.mu.Unlock()
			r.log.Error("runner: cannot start conversation", "conversation_id", conversationID, "error", err)
			r.mu.Lock()
			// Only drop the session if this failed first turn left it empty;
			// never yank a session a sibling conversation is already using.
			if s, ok := r.conversations[key]; ok && s == state && s.client == nil {
				delete(r.conversations, key)
			}
			delete(r.convIndex, conversationID)
			r.mu.Unlock()
			r.reportStatus(state, conversationID, projectID, "failed", err.Error())
			return
		}
		state.acpProvider = acpProvider
		state.command = command
	}
	// Refreshed every turn (not just the first): they are only applied when a
	// session is (re)spawned, but an idle-expired session respawns from the
	// conversation's retained state and should see the agent's latest values.
	state.model, _ = msg["acp_model"].(string)
	state.effort, _ = msg["acp_effort"].(string)
	// A server that does not send the setting predates it and expects the
	// requests to be approved.
	autoApprove, ok := msg["acp_auto_approve"].(bool)
	state.autoApprove = autoApprove || !ok

	state.turnRunning = true
	state.currentConversationID = conversationID
	state.currentProjectID = projectID
	state.lastActivity = time.Now()
	turnCtx, cancel := context.WithCancel(context.Background())
	state.turnCancel = cancel
	state.turnDone = make(chan struct{})
	state.turnInterruptCh = make(chan struct{})
	state.finishRequested = false
	state.mu.Unlock()

	go r.runTurn(turnCtx, state, conversationID, projectID, message, displayMessage, contextItems)
}

// Interrupt handles a stop_turn/pause_turn message — both just interrupt
// whatever turn is in flight; there's no sandbox lifecycle to additionally
// tear down (unlike the cloud path's full stop-vs-pause distinction). A
// no-op for an unknown or already-idle conversation.
func (r *Runner) Interrupt(conversationID string, pause bool) {
	if conversationID == "" {
		return
	}
	r.mu.Lock()
	key, indexed := r.convIndex[conversationID]
	var state *conversationState
	if indexed {
		state = r.conversations[key]
	}
	r.mu.Unlock()
	if state == nil {
		if pause {
			r.reportLostTurn(conversationID, "finished", "")
		}
		return
	}

	state.mu.Lock()
	running := state.turnRunning && (state.currentConversationID == "" || state.currentConversationID == conversationID)
	client := state.client
	sessionID := state.sessionID
	cancel := state.turnCancel
	done := state.turnDone
	// Assign (not just set) so a stop_turn that follows a pause_turn on the
	// same turn clears it: the API already wrote "stopped" and a "finished"
	// report would overwrite it.
	if running {
		state.finishRequested = pause
		// Wake a turn that is waiting out the late-output grace after
		// session/prompt already returned: session/cancel cannot affect a
		// response that is already complete, and Interrupt's force-kill timer
		// only fires after interruptGracePeriod.
		if state.turnInterruptCh != nil {
			select {
			case <-state.turnInterruptCh:
			default:
				close(state.turnInterruptCh)
			}
		}
	}
	state.mu.Unlock()
	if !running {
		return
	}

	if client == nil {
		// Still spawning/initializing — nothing at the ACP level to
		// cancel yet; aborting the turn's own context is enough to unwind
		// the in-flight spawn/initialize/session/new sequence promptly.
		if cancel != nil {
			cancel()
		}
		return
	}

	if err := client.Cancel(sessionID); err != nil {
		r.log.Warn("runner: failed to send session/cancel", "conversation_id", conversationID, "error", err)
	}
	// After session/cancel, as ACP asks: an agent that hears "cancelled" first
	// could take it for a failure of the turn.
	state.mu.Lock()
	if state.turnDone == done { // still the turn that is being stopped
		r.cancelPermissionsLocked(state)
	}
	state.mu.Unlock()

	go func() {
		select {
		case <-done:
			return
		case <-time.After(interruptGracePeriod):
		}
		r.log.Warn("runner: ACP provider did not honor cancellation in time; killing subprocess",
			"conversation_id", conversationID)
		if cancel != nil {
			cancel()
		}
		_ = client.Close()
		state.mu.Lock()
		if state.client == client {
			state.client = nil
			state.sessionID = ""
		}
		state.mu.Unlock()
	}()
}

func (r *Runner) runTurn(ctx context.Context, state *conversationState, conversationID, projectID, message, displayMessage string, contextItems []any) {
	defer r.finishTurn(state)

	state.mu.Lock()
	state.turnCostUSD = nil
	state.turnProducedOutput = false
	state.turnOutputCh = make(chan struct{}, 1)
	state.turnFinalized = false
	state.mu.Unlock()

	client, sessionID, err := r.ensureSession(ctx, state, conversationID, projectID)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			// Interrupted before the session was even established (still
			// spawning the subprocess, or mid initialize/session/new) —
			// same "no turn_status" treatment as an interrupt during
			// client.Prompt below; Interrupt's own "still spawning" branch
			// is exactly what cancelled ctx here.
			r.reportFinishedIfRequested(state, conversationID, projectID)
			return
		}
		r.log.Error("runner: failed to start ACP session", "conversation_id", conversationID, "error", err)
		r.reportStatus(state, conversationID, projectID, "failed", err.Error())
		return
	}

	r.emitUserMessage(state, conversationID, projectID, displayMessage, contextItems)

	stopReason, usage, err := client.Prompt(ctx, sessionID, message)
	if err != nil {
		// Whatever's still buffered when the turn failed is genuine partial
		// output, not scratch state to discard. Finalizing here also stops
		// updates that arrive after this point from leaking into the next
		// turn's transcript.
		r.finalizeTurn(state, conversationID, projectID)
		if errors.Is(err, context.Canceled) {
			// Interrupted before the agent ever answered (still spawning,
			// or it didn't honor session/cancel within the grace period
			// and got killed) — no turn_status for this case, matching the
			// cooperative-cancel case just below — except for a pause.
			r.reportFinishedIfRequested(state, conversationID, projectID)
			return
		}
		// The force-kill after the grace period closed the transport out
		// from under Prompt, surfacing as a non-Canceled error; the user
		// asked to stop, so don't report that as failed.
		if r.reportFinishedIfRequested(state, conversationID, projectID) {
			return
		}
		r.log.Error("runner: conversation turn failed", "conversation_id", conversationID, "error", err)
		r.reportStatus(state, conversationID, projectID, "failed", err.Error())
		return
	}

	if stopReason != "cancelled" {
		// ACP requires the agent to stream its updates before answering
		// session/prompt, but some agents answer end_turn first and write
		// the reply afterwards (#835). Wait out a bounded grace so that
		// late text is still persisted on this turn instead of the turn
		// being reported as empty.
		r.awaitLateOutput(ctx, state)
	}
	producedOutput := r.finalizeTurn(state, conversationID, projectID)
	r.emitTurnEnd(state, conversationID, projectID, stopReason)
	r.emitTurnUsage(state, conversationID, projectID, usage)
	if stopReason == "cancelled" {
		// The agent honored session/cancel cooperatively and answered
		// session/prompt normally — a real response, not a transport
		// error, so it doesn't hit the context.Canceled case above. The
		// old bridge reports no turn_status for an interrupted turn
		// either; dispatching stop_turn/pause_turn is treated
		// server-side as sufficient on its own — except for a pause, whose
		// "finished" status only the bridge can report.
		r.reportFinishedIfRequested(state, conversationID, projectID)
		return
	}
	if state.turnInterrupted() {
		// The user stopped/paused while the turn was waiting for late
		// output. A pause still gets its "finished"; a stop reports nothing
		// because the API already wrote "stopped".
		r.reportFinishedIfRequested(state, conversationID, projectID)
		return
	}
	errMsg := ""
	if !producedOutput {
		errMsg = "I wasn't able to generate a reply for this message. This can happen if the agent returned early without output or the LLM provider was rate-limited, out of credits, or had a temporary outage. Please try again in a moment."
	}
	r.reportStatus(state, conversationID, projectID, "finished", errMsg)
}

// reportFinishedIfRequested reports "finished" for a turn that unwound because
// of a pause_turn (the composer's stop button). An ACP conversation has no
// "waiting for reply" state — only an ephemeral-sandbox agent does — so a
// user-interrupted turn simply ends as finished. A stop_turn reports nothing:
// the API already wrote "stopped", and a late "finished" would overwrite it.
// It reports whether it sent the status.
func (r *Runner) reportFinishedIfRequested(state *conversationState, conversationID, projectID string) bool {
	state.mu.Lock()
	requested := state.finishRequested
	state.mu.Unlock()
	if requested {
		r.reportStatus(state, conversationID, projectID, "finished", "")
	}
	return requested
}

// ensureSession returns the conversation's ACP client and session id,
// spawning the subprocess and performing the initialize/session/new/
// set_mode handshake on the first call for a given conversation. Later
// turns reuse the same client.
func (r *Runner) ensureSession(
	ctx context.Context, state *conversationState, conversationID, projectID string,
) (*acpclient.Client, string, error) {
	state.mu.Lock()
	client := state.client
	sessionID := state.sessionID
	if client != nil && state.sessionAutoApprove != state.autoApprove {
		// Whether the agent asks is decided when its session starts, so a
		// changed setting needs a new one. An agent that can load sessions
		// keeps its history.
		state.client, state.sessionID = nil, ""
	}
	restart := client != nil && state.client == nil
	state.mu.Unlock()
	if restart {
		r.log.Info("runner: restarting the ACP session: auto-approve changed",
			"conversation_id", conversationID, "auto_approve", state.autoApprove)
		_ = client.Close()
	} else if client != nil {
		return client, sessionID, nil
	}

	// The onUpdate closure must NOT capture conversationID/projectID: this
	// subprocess outlives the turn that spawned it and, under task keying,
	// serves later turns of other conversations. Read the conversation in
	// flight from state at each callback instead, so every event is
	// attributed to the right Paca conversation thread.
	env := append(append([]string{}, r.env...), provider.ModelEnv(state.acpProvider, state.model)...)
	if !state.autoApprove {
		env = append(env, provider.AskEnv(state.acpProvider)...)
	}
	client, err := acpclient.Spawn(state.command, r.workspace, env, func(u acpclient.Update) {
		if state.loading.Load() {
			return // history replay from session/load
		}
		cid, pid := state.currentIDs()
		r.handleUpdate(state, cid, pid, u)
	}, r.log)
	if err != nil {
		return nil, "", fmt.Errorf("spawning %v: %w", state.command, err)
	}

	if !state.autoApprove {
		client.SetPermissionHandler(func(req acpclient.PermissionRequest) string {
			return r.requestPermission(state, req)
		})
	}

	if err := client.Initialize(ctx); err != nil {
		_ = client.Close()
		return nil, "", err
	}
	r.authenticate(ctx, client, conversationID)

	if r.mcpServers != nil {
		// A session shared by a whole agent is not pinned to one project,
		// and only a session of one conversation to its conversation.
		pid, cid := projectID, conversationID
		if r.scope == ScopeAgent {
			pid = ""
		}
		if r.scope != ScopeConversation {
			cid = ""
		}
		client.SetMCPServers(r.mcpServers(pid, cid))
	}

	var info *acpclient.SessionInfo
	if saved := r.sessions.get(state.acpProvider, state.key); saved != "" && client.SupportsLoadSession() {
		state.loading.Store(true)
		info, err = client.LoadSession(ctx, saved, r.workspace)
		state.loading.Store(false)
		if err != nil {
			if ctx.Err() != nil {
				_ = client.Close()
				return nil, "", ctx.Err()
			}
			r.log.Warn("runner: session/load failed; starting a fresh session",
				"conversation_id", conversationID, "session_id", saved, "error", err)
			info = nil
		}
	}
	if info == nil {
		info, err = client.NewSessionInfo(ctx, r.workspace)
		if err != nil {
			_ = client.Close()
			return nil, "", err
		}
	}
	r.sessions.set(state.acpProvider, state.key, info.SessionID)
	sessionID, modes := info.SessionID, info.Modes

	mode := provider.PermissionMode(state.acpProvider)
	if !state.autoApprove {
		if err := enterAskMode(ctx, client, state.acpProvider, sessionID, modes); err != nil {
			_ = client.Close()
			return nil, "", err
		}
	} else if mode != "" && modes.Offers(mode) {
		if err := client.SetMode(ctx, sessionID, mode); err != nil {
			r.log.Warn("runner: failed to set permission-bypass session mode",
				"conversation_id", conversationID, "mode", mode, "error", err)
		}
	}

	r.applyModelAndEffort(ctx, client, state, info, conversationID)

	state.mu.Lock()
	state.client = client
	state.sessionID = sessionID
	state.sessionAutoApprove = state.autoApprove
	state.mu.Unlock()
	return client, sessionID, nil
}

// enterAskMode makes a session ask that starts in a mode in which acpProvider's
// agent acts unasked, or that does not say which mode it is in. That is Codex's
// default, and also the mode it restores a session in if auto-approve was on
// when that last ran. A mode the user configured is left alone. An error means
// the agent may act without asking, so the turn must not run.
func enterAskMode(
	ctx context.Context, client *acpclient.Client, acpProvider, sessionID string, modes *acpclient.SessionModeState,
) error {
	ask := provider.AskMode(acpProvider)
	if ask == "" || modes != nil && !provider.ActsUnasked(acpProvider, modes.CurrentModeID) {
		return nil
	}
	if err := client.SetMode(ctx, sessionID, ask); err != nil {
		return fmt.Errorf("auto-approve is off, but the agent would not switch to its %q mode: %w", ask, err)
	}
	return nil
}

// authenticate completes the ACP authentication step when the agent
// advertised one (Initialize's authMethods) and a method can be chosen
// unambiguously. Agents that gate their models behind ACP authentication
// (Junie, for one) fail every prompt with model_not_available until
// authenticate has run, so this happens right after the handshake and before
// session/new. Best-effort, like the permission mode and model setup: a
// failed authentication is logged with the agent's own method descriptions
// and the turn continues rather than failing the whole conversation.
//
// Authenticate blocks until the agent's flow completes, which for an
// interactive browser login means waiting on the user; the turn's context
// (cancelled by Interrupt) is what abandons it.
func (r *Runner) authenticate(ctx context.Context, client *acpclient.Client, conversationID string) {
	methods := client.AuthMethods()
	if len(methods) == 0 {
		return
	}
	method, ok := selectAuthMethod(methods, r.authMethod)
	if !ok {
		reason := "agent advertises several authentication methods; set PACA_ACP_AUTH_METHOD (or --auth-method) to choose one"
		if r.authMethod != "" {
			reason = fmt.Sprintf("configured auth method %q is not advertised by the agent", r.authMethod)
		}
		r.log.Warn("runner: skipping ACP authenticate",
			"conversation_id", conversationID, "available", authMethodIDs(methods), "reason", reason)
		return
	}
	r.log.Info("runner: authenticating with the agent",
		"conversation_id", conversationID, "auth_method", method.ID,
		"auth_method_name", method.Name, "auth_method_description", method.Description)
	if err := client.Authenticate(ctx, method.ID); err != nil {
		r.log.Warn("runner: ACP authentication failed; the agent may reject prompts with model_not_available",
			"conversation_id", conversationID, "auth_method", method.ID, "error", err)
	}
}

// selectAuthMethod picks want when it is advertised, else the only advertised
// method. ok is false when want is not advertised or the choice is ambiguous.
func selectAuthMethod(methods []acpclient.AuthMethod, want string) (acpclient.AuthMethod, bool) {
	if want != "" {
		for _, m := range methods {
			if m.ID == want {
				return m, true
			}
		}
		return acpclient.AuthMethod{}, false
	}
	if len(methods) == 1 {
		return methods[0], true
	}
	return acpclient.AuthMethod{}, false
}

// authMethodIDs lists the advertised methods' ids for log lines.
func authMethodIDs(methods []acpclient.AuthMethod) []string {
	ids := make([]string, len(methods))
	for i, m := range methods {
		ids[i] = m.ID
	}
	return ids
}

// applyModelAndEffort requests the agent's configured model and reasoning
// effort on a freshly created session. The values are passed to the agent
// exactly as the user entered them — the agent validates them (and resolves
// aliases itself). Best-effort like the permission mode: a rejected value is
// logged and skipped rather than failing the turn, so a stale or mistyped
// selection degrades to the provider default.
func (r *Runner) applyModelAndEffort(
	ctx context.Context, client *acpclient.Client, state *conversationState,
	info *acpclient.SessionInfo, conversationID string,
) {
	// Providers that take the model through their environment (see
	// provider.ModelEnv) already have it from spawn time.
	model := state.model
	modelEnv := provider.ModelEnv(state.acpProvider, model)
	if model != "" && modelEnv == nil {
		var err error
		if opt, ok := info.ConfigOptionFor("model", "model"); ok {
			var refreshed []acpclient.ConfigOption
			// A model change can add/remove the effort option (levels
			// depend on the model), so re-read the options it returns.
			if refreshed, err = client.SetConfigOption(ctx, info.SessionID, opt.ID, model); err == nil && len(refreshed) > 0 {
				info.ConfigOptions = refreshed
			}
		} else if info.Models != nil {
			err = client.SetModel(ctx, info.SessionID, model)
		} else {
			err = fmt.Errorf("session offers no model selection")
		}
		if err != nil {
			r.log.Warn("runner: failed to set model; using provider default",
				"conversation_id", conversationID, "model", model, "error", err)
		} else {
			r.log.Info("runner: model set", "conversation_id", conversationID, "model", model)
		}
	} else if model != "" {
		r.log.Info("runner: model set via environment", "conversation_id", conversationID,
			"model", model, "env", modelEnv)
	}
	// If the model change above failed, effort is still applied to whatever
	// model the session is on; an unsupported level is just logged below.
	if effort := state.effort; effort != "" {
		opt, ok := info.ConfigOptionFor("thought_level", "effort", "reasoning_effort")
		if !ok {
			r.log.Warn("runner: session exposes no effort setting (the selected model may not support one); using provider default",
				"conversation_id", conversationID, "effort", effort)
		} else if _, err := client.SetConfigOption(ctx, info.SessionID, opt.ID, effort); err != nil {
			r.log.Warn("runner: failed to set effort; using provider default",
				"conversation_id", conversationID, "effort", effort, "error", err)
		} else {
			r.log.Info("runner: effort set", "conversation_id", conversationID, "effort", effort, "option", opt.ID)
		}
	}
}

func (r *Runner) finishTurn(state *conversationState) {
	state.mu.Lock()
	state.turnRunning = false
	state.turnCancel = nil
	state.lastActivity = time.Now()
	done := state.turnDone
	state.turnDone = nil
	state.mu.Unlock()
	if done != nil {
		close(done)
	}
}

// currentIDs returns the conversation/project the session's turn is serving
// right now, read under mu — see conversationState.currentConversationID.
func (s *conversationState) currentIDs() (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.currentConversationID, s.currentProjectID
}

// signalTurnOutputLocked marks the turn as having produced visible output and
// wakes awaitLateOutput. Caller holds s.mu. The send is non-blocking: the
// channel is a binary "output seen" signal, so coalescing repeated updates is
// exactly what's wanted.
func (s *conversationState) signalTurnOutputLocked() {
	s.turnProducedOutput = true
	if s.turnOutputCh == nil {
		return
	}
	select {
	case s.turnOutputCh <- struct{}{}:
	default:
	}
}

// awaitLateOutput waits up to r.lateOutputGrace for visible agent output after
// session/prompt has already returned, then keeps waiting until a short quiet
// period passes so a burst of late updates is flushed as one turn. Returns
// whether output was observed. A turn that already produced output (or a test
// conversationState with no turnOutputCh) returns immediately.
func (r *Runner) awaitLateOutput(ctx context.Context, state *conversationState) bool {
	state.mu.Lock()
	produced := state.turnProducedOutput
	ch := state.turnOutputCh
	state.mu.Unlock()
	if produced || ch == nil {
		return produced
	}

	state.mu.Lock()
	interruptCh := state.turnInterruptCh
	state.mu.Unlock()

	grace := r.lateOutputGrace
	if grace <= 0 {
		grace = lateOutputGracePeriod
	}
	graceTimer := time.NewTimer(grace)
	defer graceTimer.Stop()
	select {
	case <-ch:
	case <-graceTimer.C:
		return false
	case <-interruptCh:
		return false
	case <-ctx.Done():
		return false
	}

	// Output started arriving: give the rest of the burst a moment to land
	// before the caller flushes and closes the turn.
	settleTimer := time.NewTimer(lateOutputSettlePeriod)
	defer settleTimer.Stop()
	for {
		select {
		case <-ch:
			if !settleTimer.Stop() {
				select {
				case <-settleTimer.C:
				default:
				}
			}
			settleTimer.Reset(lateOutputSettlePeriod)
		case <-settleTimer.C:
			return true
		case <-interruptCh:
			// Flush whatever late output already arrived; runTurn's
			// interrupted check keeps it from reporting a status over the
			// stop/pause the user just asked for.
			return true
		case <-ctx.Done():
			// Output was observed; report it so the caller still flushes
			// and persists it rather than discarding it as an empty turn.
			return true
		}
	}
}

// turnInterrupted reports whether Interrupt was called during the current
// turn. Checked after awaitLateOutput so a stop/pause that lands during the
// late-output grace does not fall through to the normal finished/empty-reply
// status (the API already wrote "stopped", and a pause reports plain
// "finished" via reportFinishedIfRequested).
func (s *conversationState) turnInterrupted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.interruptedLocked()
}

// interruptedLocked is turnInterrupted for a caller that holds s.mu.
func (s *conversationState) interruptedLocked() bool {
	if s.turnInterruptCh == nil {
		return false
	}
	select {
	case <-s.turnInterruptCh:
		return true
	default:
		return false
	}
}

// finalizeTurn closes the turn for further ACP updates, flushes whatever
// reply/thought text is still buffered, and reports whether the turn produced
// any visible output. Holding s.mu across both the flag write and the flush is
// what keeps a late chunk from a finished turn out of the next turn's
// transcript: recordAgentText checks the same lock before appending.
func (r *Runner) finalizeTurn(state *conversationState, conversationID, projectID string) bool {
	state.mu.Lock()
	defer state.mu.Unlock()
	state.turnFinalized = true
	producedOutput := state.turnProducedOutput
	r.flushChunks(state, conversationID, projectID)
	r.cancelPermissionsLocked(state)
	return producedOutput
}

// sweepIdle periodically reclaims sessions with no turn for longer than
// r.idleTimeout, closing the ACP subprocess and forgetting the session (and
// every convIndex entry pointing at it). Upstream never evicts, which is why
// abandoned sessions pile up as long-lived CC processes; per-task keying
// reduces the count but doesn't bound it, so the fork closes the leak. A
// revisited task simply spawns a fresh session — durable per-task memory
// across an eviction is a later concern (Paca's persistence_dir + ACP
// session/load), deliberately out of scope here.
func (r *Runner) sweepIdle() {
	interval := r.idleTimeout / 2
	if interval < time.Minute {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		r.evictIdle(time.Now())
	}
}

func (r *Runner) evictIdle(now time.Time) {
	r.mu.Lock()
	var victims []*acpclient.Client
	for key, state := range r.conversations {
		// TryLock, not Lock: a state whose mu is held is being claimed or used
		// by StartTurn/runTurn right now (StartTurn holds it across its
		// turnRunning claim). Skipping it — rather than blocking r.mu on it —
		// both avoids the eviction-vs-startup race and keeps the sweep from
		// stalling every other StartTurn behind r.mu.
		if !state.mu.TryLock() {
			continue
		}
		idle := !state.turnRunning && !state.lastActivity.IsZero() &&
			now.Sub(state.lastActivity) >= r.idleTimeout
		if idle {
			// Unlink and take ownership of the client atomically under both
			// r.mu and state.mu. turnRunning is false and we hold state.mu, so
			// no turn is using this client and none can start one on it — the
			// captured client is ours alone to close.
			client := state.client
			state.client = nil
			state.sessionID = ""
			delete(r.conversations, key)
			for convID, k := range r.convIndex {
				if k == key {
					delete(r.convIndex, convID)
				}
			}
			if client != nil {
				victims = append(victims, client)
			}
		}
		state.mu.Unlock()
	}
	r.mu.Unlock()

	// Close subprocesses outside the locks — Close can block, and each victim
	// client is already unlinked and owned solely by this goroutine.
	for _, client := range victims {
		_ = client.Close()
		r.log.Info("runner: evicted idle ACP session")
	}
}

// isMetadataUpdate reports whether an ACP update kind is session metadata
// rather than agent-produced turn output.
func isMetadataUpdate(kind string) bool {
	switch kind {
	case "available_commands_update",
		"current_mode_update",
		"config_option_update",
		"session_info_update":
		return true
	default:
		return false
	}
}

// handleUpdate is the ACP client's onUpdate callback for one conversation.
// Text-bearing kinds are paragraph-buffered (see chunkBuffer); everything
// else is forwarded as its own event, flushing any pending text first so
// the persisted order matches the order things actually happened in. Called
// synchronously on the ACP client's own stdout-reading goroutine (see
// acpclient.Spawn's doc comment), so everything reachable from here enqueues
// onto state.outbound (see ensureOutbound) rather than ever calling
// bridge.SendFunc directly.
func (r *Runner) handleUpdate(state *conversationState, conversationID, projectID string, u acpclient.Update) {
	if u.Kind == "agent_message_chunk" || u.Kind == "agent_thought_chunk" {
		text := extractChunkText(u.Raw)
		// Hold state.mu across the finalized check, append and paragraph
		// flush so a flush already in progress cannot land after finalizeTurn
		// has emitted turn_end (which would reorder the reply after it).
		state.mu.Lock()
		defer state.mu.Unlock()
		if state.turnFinalized {
			r.log.Debug("runner: dropping late agent text after turn finalization",
				"conversation_id", conversationID, "kind", u.Kind)
			return
		}
		if text != "" {
			state.signalTurnOutputLocked()
		}
		state.chunks.append(u.Kind, text)
		if strings.Contains(text, "\n\n") {
			r.flushChunks(state, conversationID, projectID)
		}
		return
	}
	if u.Kind == "usage_update" {
		// Recorded onto state.turnCostUSD for emitTurnUsage to pick up once
		// the turn ends, not forwarded as its own event: a usage snapshot
		// has no place in the chat transcript — mirrors
		// services/agent-runner/internal/handler.Handler's onEvent, which
		// likewise returns before ever routing a usage_update through
		// persistAndPublish (and, notably, before flushing pending chunk
		// text the way every other update kind below does).
		r.recordUsageUpdate(state, u.Raw)
		return
	}

	// Hold state.mu across the finalized check, the mark, the flush and the
	// enqueue so finalizeTurn cannot interleave and leave a late tool call
	// after turn_end (or attributed to the next turn). Everything on this
	// path enqueues onto state.outbound rather than blocking on the network,
	// so the lock is not held across I/O.
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.turnFinalized {
		r.log.Debug("runner: dropping late agent update after turn finalization",
			"conversation_id", conversationID, "kind", u.Kind)
		return
	}
	if !isMetadataUpdate(u.Kind) {
		state.signalTurnOutputLocked()
	}
	r.flushChunks(state, conversationID, projectID)
	r.emitEvent(state, conversationID, projectID, u.Kind, "agent", u.Raw)
}

// recordUsageUpdate decodes a "usage_update" notification's cost (ACP's
// $defs.UsageUpdate) and stores it on state.turnCostUSD. Verified against
// the same schema services/agent-runner/internal/acp.UsageUpdate targets;
// see that type's doc comment for why Cost — when a given ACP agent reports
// it the way goose does — is typically a session-running total rather than
// a per-turn delta, and why capturing only the LATEST notification seen
// during the turn (last write wins, no accumulation here) is the correct
// read of that regardless.
func (r *Runner) recordUsageUpdate(state *conversationState, raw json.RawMessage) {
	var payload struct {
		Cost *struct {
			Amount float64 `json:"amount"`
		} `json:"cost,omitempty"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		r.log.Warn("runner: failed to decode usage_update", "error", err)
		return
	}
	if payload.Cost == nil {
		return
	}
	cost := payload.Cost.Amount
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.turnFinalized {
		// A usage snapshot from a turn that has already closed must not be
		// carried into the next turn's emitTurnUsage.
		return
	}
	state.turnCostUSD = &cost
}

// emitTurnUsage reports this turn's token/cost accounting as its own
// "turn_usage"/"system" event — the identical {input_tokens, output_tokens,
// total_tokens, cost_usd} JSON shape
// services/agent-runner/internal/handler.Handler already persists for
// llm-type (Goose-in-sandbox) conversations, so services/api's
// conversationCols query (already agent_type-agnostic — it just sums/reads
// 'turn_usage' rows under agent_conversation_events) picks this up for
// acp-type conversations with no changes needed on that end. usage is this
// turn's own token count straight from session/prompt's result (nil if the
// agent reported none); cost comes from state.turnCostUSD, populated by
// recordUsageUpdate above. A no-op (nothing emitted) when neither is
// present, matching handler.Handler's own `if result.Usage != nil ||
// latestCostUSD != nil` gate.
func (r *Runner) emitTurnUsage(state *conversationState, conversationID, projectID string, usage *acpclient.Usage) {
	state.mu.Lock()
	costUSD := state.turnCostUSD
	state.mu.Unlock()

	if usage == nil && costUSD == nil {
		return
	}
	payload := map[string]any{}
	if usage != nil {
		payload["input_tokens"] = usage.InputTokens
		payload["output_tokens"] = usage.OutputTokens
		payload["total_tokens"] = usage.TotalTokens
	}
	if costUSD != nil {
		payload["cost_usd"] = *costUSD
	}
	payloadJSON, _ := json.Marshal(payload)
	r.emitEvent(state, conversationID, projectID, "turn_usage", "system", payloadJSON)
}

func (r *Runner) flushChunks(state *conversationState, conversationID, projectID string) {
	// Deterministic order when both happen to have pending text at the
	// same flush point; real ACP turns don't interleave the two without an
	// intervening tool call (which itself triggers a flush), so this only
	// matters for a rare edge case, not the common path.
	for _, kind := range [...]string{"agent_message_chunk", "agent_thought_chunk"} {
		text := state.chunks.take(kind)
		if text == "" {
			continue
		}
		payload, _ := json.Marshal(map[string]any{
			"content": map[string]any{"type": "text", "text": text},
		})
		r.emitEvent(state, conversationID, projectID, kind, "agent", payload)
	}
}

func (r *Runner) emitUserMessage(state *conversationState, conversationID, projectID, message string, contextItems []any) {
	text := strings.TrimSpace(message)
	// Attached context alone is still worth recording (badges render without
	// text); only skip when neither a human's words nor context exist.
	if text == "" && len(contextItems) == 0 {
		return
	}
	fields := map[string]any{
		"content": map[string]any{"type": "text", "text": text},
	}
	// Persisted beside the text, as the llm path does, so the transcript can
	// render the attached-context badges the prompt-wrapped message no
	// longer carries.
	if len(contextItems) > 0 {
		fields["context_items"] = contextItems
	}
	payload, _ := json.Marshal(fields)
	r.emitEvent(state, conversationID, projectID, "user_message", "user", payload)
}

func (r *Runner) emitTurnEnd(state *conversationState, conversationID, projectID, stopReason string) {
	payload, _ := json.Marshal(map[string]string{"stopReason": stopReason})
	r.emitEvent(state, conversationID, projectID, "turn_end", "system", payload)
}

func (r *Runner) emitEvent(state *conversationState, conversationID, projectID, eventType, eventSource string, payload json.RawMessage) {
	r.enqueue(state, map[string]any{
		"type":            "event",
		"conversation_id": conversationID,
		"project_id":      projectID,
		"event_type":      eventType,
		"event_source":    eventSource,
		"payload":         payload,
	})
}

// reportStatus hands a turn_status message to state's outbound queue: a
// failure to *deliver* status must never be conflated with the conversation
// itself failing, and must never panic or propagate out of a turn's
// goroutine — see forwardEvents for how delivery failures are handled.
func (r *Runner) reportStatus(state *conversationState, conversationID, projectID, status, errorMessage string) {
	msg := map[string]any{
		"type":            "turn_status",
		"conversation_id": conversationID,
		"project_id":      projectID,
		"status":          status,
	}
	if errorMessage != "" {
		msg["error_message"] = errorMessage
	}
	r.enqueue(state, msg)
}

// enqueue hands msg to state's local outbound queue — never to bridge.SendFunc
// directly. See ensureOutbound for why: everything that reaches enqueue can
// run on the ACP client's own stdout-reading goroutine, which must never
// block on the network.
func (r *Runner) enqueue(state *conversationState, msg map[string]any) {
	r.ensureOutbound(state) <- msg
}

// ensureOutbound lazily starts state's local event queue and its single
// forwardEvents goroutine, exactly once. handleUpdate — called synchronously
// on the ACP client's own stdout-reading goroutine (see acpclient.Spawn's
// doc comment) — must never block on the network-bound bridge connection: a
// prolonged disconnect combined with a chatty turn could otherwise fill
// bridge's own (deliberately bounded, see bridge.outboxSize) outbox and
// stall draining the ACP subprocess's own stdout pipe indefinitely, which
// can in turn prevent even a pending Cancel's follow-up response from ever
// being read. Routing every outbound message through this per-conversation
// queue instead keeps r.send's blocking entirely on forwardEvents, well
// away from the ACP read loop. sync.Once (rather than initializing outbound
// in a constructor) so a conversationState built as a plain struct literal —
// as several tests do — still works correctly.
func (r *Runner) ensureOutbound(state *conversationState) chan map[string]any {
	state.outboundOnce.Do(func() {
		state.outbound = make(chan map[string]any, outboundQueueSize)
		go r.forwardEvents(state)
	})
	return state.outbound
}

// forwardEvents drains state's outbound queue in order for the lifetime of
// the process — the only thing that ever calls bridge.SendFunc, and so the
// only thing that ever blocks on the network connection being down.
func (r *Runner) forwardEvents(state *conversationState) {
	for msg := range state.outbound {
		if err := r.send(context.Background(), msg); err != nil {
			r.log.Warn("runner: failed to report message", "type", msg["type"], "error", err)
		}
	}
}

// contentChunk is the shape of an agent_message_chunk/agent_thought_chunk
// update's raw payload: {"sessionUpdate":"...", "content": {"type":"text","text":"..."}}.
type contentChunk struct {
	Content struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

func extractChunkText(raw json.RawMessage) string {
	var c contentChunk
	if err := json.Unmarshal(raw, &c); err != nil || c.Content.Type != "text" {
		return ""
	}
	return c.Content.Text
}

func stringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
