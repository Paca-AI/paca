package executor

import (
	"context"
	"fmt"
	"time"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/chatsandbox"
	"github.com/Paca-AI/agent-runner/internal/hooks"
	"github.com/Paca-AI/agent-runner/internal/observability"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

// Run starts one agent turn, including sandbox setup, lifecycle hooks, and ACP prompting.
func (e *Executor) Run(ctx context.Context, cfg agent.Config, trigger agent.Trigger, resume *chatsandbox.State, onEvent func(acp.Event), onReady func()) (Result, error) {
	ctx = hooks.WithResultSink(ctx, func(hook hooks.Hook, result hooks.Result) {
		if onEvent != nil {
			onEvent(acp.Event{Kind: acp.UpdateHookRun, Raw: observability.Payload(hook, result, cfg.ID.String(), hookProjectID(trigger), trigger.ConversationID.String())})
		}
		if e.log != nil {
			e.log.Info("executor: agent hook completed", "hook_id", hook.ID, "event", hook.Event, "exit_code", result.ExitCode, "duration", result.Duration, "timed_out", result.TimedOut, "conversation_id", trigger.ConversationID)
		}
	})
	// A provider_cli agent's underlying CLI persists its own login
	// credentials on disk (see internal/executor/providercli's symlink
	// bootstrap) — that state must survive across turns, which only a
	// static environment's persistent volume provides, so this type must
	// never take the ephemeral coldStart path below. services/api already
	// enforces this at agent create/update time and at every conversation
	// start (agentdom.ErrDefaultEnvironmentRequiredForCLIProvider), so
	// reaching this with trigger.EnvironmentID == nil means that guarantee
	// was somehow bypassed upstream — fail loudly here rather than
	// silently spinning up a disposable sandbox with no persisted login.
	if cfg.AgentType == agent.AgentTypeProviderCLI && trigger.EnvironmentID == nil {
		return Result{}, fmt.Errorf("executor: provider_cli agent %s has no environment_id — refusing to fall back to an ephemeral sandbox", cfg.ID)
	}

	timeoutMinutes := cfg.TimeoutMinutes
	if timeoutMinutes <= 0 {
		timeoutMinutes = defaultTimeoutMinutes
	}
	// Bounds Initialize/NewSession/Prompt specifically, not sandboxMgr.Start
	// below (which has its own internal ready-timeout, see sandbox.go's
	// readyTimeout) — this is deliberately scoped to the ACP protocol calls,
	// which is where the hang defaultTimeoutMinutes's doc comment describes
	// actually happened.
	turnCtx, cancelTurn := context.WithTimeout(ctx, time.Duration(timeoutMinutes)*time.Minute)
	defer cancelTurn()
	// timeoutFor mints a fresh timeoutMinutes-bounded context from ctx (the
	// caller's own, not turnCtx) — used below to give
	// coldStartEnvironment's attach phase its own deadline, separate from
	// turnCtx's. Every acp.Client call must still be bounded by something
	// (see defaultTimeoutMinutes's own doc comment on why — a caller-
	// supplied deadline is the only thing that ever stops a hung one); this
	// just avoids one phase's cost silently eating into another's.
	timeoutFor := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(ctx, time.Duration(timeoutMinutes)*time.Minute)
	}

	var handle *sandbox.Handle
	var client *acp.Client
	var sessionID string
	var message string
	// containerRef/environment name the sandbox lifecycle hooks run in;
	// isNewSession is false when the session already started on an earlier
	// turn (a resumed chat sandbox, or a static environment whose stored
	// session was loaded instead of recreated).
	var containerRef string
	var environment bool
	isNewSession := resume == nil

	switch {
	case resume != nil:
		handle, client, sessionID = resume.Handle, resume.Client, resume.SessionID
		message = trigger.Message
		// A chat sandbox is long-lived: hooks may have been added or removed
		// since it was cold-started. Refresh the gate on every resumed turn
		// so the current hook list is what governs permission requests.
		containerID := ""
		if handle != nil {
			containerID = handle.ContainerID
		}
		e.configurePermissionGate(turnCtx, client, cfg, trigger, containerID, false)
		containerRef = containerID
	case trigger.EnvironmentID != nil:
		// A static environment's conversations never populate ChatSandboxes
		// in the first place (see handler.Handler.keepSandboxAlive's own
		// EnvironmentID guard), so resume above is always nil here — every
		// turn re-attaches fresh via coldStartEnvironment against the
		// already-running container instead, exactly as cheap as an
		// ordinary cold start (see
		// docs/ai-agent/environment-management.md's "no new in-memory
		// registry" design choice). No sandbox.Handle exists for this
		// path — handle stays nil, so Result.Handle stays nil too; there's
		// nothing for the caller's teardown path to Stop.
		// Its own attachCtx, not turnCtx: session/load's full-history
		// replay (see attachEnvironmentSession's own doc comment) scales
		// with this conversation's length, unlike coldStart's cheap,
		// roughly-constant-time NewSession below — sharing turnCtx's single
		// deadline across both this attach phase and the client.Prompt call
		// further down would let a long replay eat into the LLM call's own
		// budget, making a long-lived environment conversation
		// progressively more likely to time out as its history grows.
		// attachCtx gets the same nominal timeoutMinutes window, just
		// starting fresh from now instead of sharing turnCtx's clock —
		// turnCtx itself is then reset to a fresh window of its own for
		// Prompt below, once this phase is done.
		attachCtx, cancelAttach := timeoutFor()
		defer cancelAttach()
		var err error
		var envNote string
		environment = true
		var created bool
		client, sessionID, containerRef, envNote, created, err = e.coldStartEnvironment(ctx, attachCtx, cfg, trigger)
		if err != nil {
			return Result{}, err
		}
		// A static environment re-attaches every turn; only a turn where
		// attachEnvironmentSession had to mint a new session rather than
		// session/load the stored one counts as a session start.
		isNewSession = created
		var cancelPrompt context.CancelFunc
		turnCtx, cancelPrompt = timeoutFor()
		defer cancelPrompt()
		// envNote (buildEnvironmentContext's output — see
		// coldStartEnvironment) comes first: it's environment/infra state
		// from outside trigger, not something buildInitialMessage's own
		// plain agent.Trigger input can build on its own, and it already
		// ends with its own "\n\n" separator (see that function's doc
		// comment) so it flows straight into buildInitialMessage's own
		// leading "## ..." section.
		message = envNote + buildInitialMessage(trigger)
	default:
		fileSkills := prepareFileSkills(cfg.Skills)

		var err error
		handle, client, sessionID, err = e.coldStart(ctx, turnCtx, cfg, trigger, fileSkills)
		if err != nil {
			return Result{Handle: handle}, err
		}
		message = buildInitialMessage(trigger)
		containerRef = handle.ContainerID
	}

	// Lifecycle hooks fire before the prompt is dispatched: session.start
	// only for a session created by this turn, turn.start on every turn.
	// Their stdout becomes part of the prompt message, the same channel
	// buildInitialMessage uses for skills and trigger context. Hook
	// failures never affect the turn (see runLifecycleHooks). Turn context
	// is only known for tool events inside the ACP client, so these events
	// carry no turn object.
	lifecycleExec, hasLifecycleHooks := e.lifecycleHookExecutor(turnCtx, cfg, trigger, containerRef, environment)
	var hookNote string
	if hasLifecycleHooks {
		if isNewSession {
			hookNote += e.runLifecycleHooks(turnCtx, lifecycleExec, cfg, trigger, hooks.EventSessionStart, nil, "")
		}
		hookNote += e.runLifecycleHooks(turnCtx, lifecycleExec, cfg, trigger, hooks.EventTurnStart, nil, "")
	}
	message = applyHookOutput(message, hookNote)

	// Fires once the sandbox/session is ready to receive session/prompt,
	// whether it was just cold-started or resumed from a paused chat
	// sandbox — the UI's cue to stop saying "setting up your environment"
	// and start saying "thinking", since from here on any further wait is
	// the LLM itself, not container/ACP-handshake setup. Called on every
	// turn (not just cold starts) rather than relying on an earlier turn's
	// marker still being loaded — a long conversation's event window is
	// paginated, so an old turn's readiness event can page out.
	if onReady != nil {
		onReady()
	}

	maxToolCalls := cfg.MaxIterations
	if maxToolCalls <= 0 {
		maxToolCalls = defaultMaxToolCalls
	}

	stopReason, usage, err := client.Prompt(turnCtx, sessionID, []acp.ContentBlock{acp.TextBlock(message)}, maxToolCalls, e.attachDiffs(turnCtx, handle, onEvent))
	result := Result{StopReason: stopReason, Usage: usage, Handle: handle, Client: client, SessionID: sessionID}
	if err != nil {
		return result, fmt.Errorf("executor: acp session/prompt: %w", err)
	}
	if hasLifecycleHooks {
		e.runLifecycleHooks(turnCtx, lifecycleExec, cfg, trigger, hooks.EventTurnEnd, nil, stopReason)
	}
	return result, nil
}

// StopSandbox tears down a sandbox previously returned in a Result's Handle
// — a thin pass-through to the sandbox.Backend this Executor was built
// with, so callers (handler.Handle) don't need their own reference to it
// just to finish what Run used to do unconditionally.
func (e *Executor) StopSandbox(ctx context.Context, h *sandbox.Handle) error {
	return e.sandboxMgr.Stop(ctx, h)
}

// coldStart spins up a fresh sandbox and completes the ACP handshake for a
