package executor

import (
	"context"
	"io"
	"strings"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/hooks"
)

// hookBackend resolves the sandbox executor hooks run through for one turn:
// the ephemeral backend directly, or the static-environment backend behind
// its ExecEnvironmentWithInput adapter. The second result is false when the
// configured backend cannot run hook commands, in which case hooks are
// skipped entirely rather than executed somewhere the agent cannot see.
func (e *Executor) hookBackend(containerID string, environment bool) (hooks.SandboxExecutor, bool) {
	if environment {
		environmentBackend, ok := e.sandboxMgr.(environmentInputExecutor)
		if !ok {
			return nil, false
		}
		return environmentSandboxAdapter{
			executor:   environmentBackend,
			backendRef: containerID,
		}, true
	}
	sandboxBackend, ok := e.sandboxMgr.(hooks.SandboxExecutor)
	if !ok {
		return nil, false
	}
	return sandboxBackend, true
}

// hookWorkdir is the directory lifecycle and permission hooks run in: the
// trigger's workdir when the conversation carries one, else the sandbox
// workdir every ephemeral agent starts in.
func hookWorkdir(trigger agent.Trigger) string {
	if trigger.Workdir != nil && *trigger.Workdir != "" {
		return *trigger.Workdir
	}
	return sandboxWorkdir
}

// hookProjectID renders the trigger's project for hook payloads, empty for
// global (project-less) conversations.
func hookProjectID(trigger agent.Trigger) string {
	if trigger.ProjectID != uuid.Nil {
		return trigger.ProjectID.String()
	}
	return ""
}

// lifecycleHookExecutor builds the hook executor for the non-permission
// lifecycle events (session.start, turn.start, turn.end) of one turn. Like
// the permission gate, it exists only for llm agents with configured hooks
// on a backend that can exec with stdin; every other case reports false and
// the turn runs hook-free exactly as before.
func (e *Executor) lifecycleHookExecutor(
	ctx context.Context,
	cfg agent.Config,
	trigger agent.Trigger,
	containerID string,
	environment bool,
) (hooks.Executor, bool) {
	if !e.opts.AgentHooksEnabled || cfg.AgentType != agent.AgentTypeLLM || len(cfg.Hooks) == 0 {
		return hooks.Executor{}, false
	}
	backend, ok := e.hookBackend(containerID, environment)
	if !ok {
		return hooks.Executor{}, false
	}
	return hooks.NewExecutorWithResult(hooks.SandboxRunner{
		Backend:     backend,
		ContainerID: containerID,
	}, e.hookResultCallback(ctx, trigger)), true
}

func (e *Executor) hookResultCallback(ctx context.Context, trigger agent.Trigger) hooks.ResultSink {
	return func(hook hooks.Hook, result hooks.Result) {
		if sink := hooks.ResultSinkFromContext(ctx); sink != nil {
			sink(hook, result)
		}
		if e.log != nil {
			e.log.Info("executor: agent hook completed", "hook_id", hook.ID, "event", hook.Event, "exit_code", result.ExitCode, "duration", result.Duration, "timed_out", result.TimedOut, "conversation_id", trigger.ConversationID)
		}
	}
}

// runLifecycleHooks executes every hook matching event (toolNames nil for
// non-tool events, so only empty/"*" matchers fire) in position order and
// returns their combined stdout as a markdown note for the prompt message,
// or "" when no hook produced output. Errors, timeouts and non-zero exits
// are logged and swallowed: these events are observational or advisory, so
// a broken hook must never wedge or fail the turn. tool.call.after does not
// go through here — the ACP client runs it at the terminal update.
func (e *Executor) runLifecycleHooks(
	ctx context.Context,
	executor hooks.Executor,
	cfg agent.Config,
	trigger agent.Trigger,
	event hooks.Event,
	tool *hooks.ToolContext,
	stopReason string,
) string {
	var note strings.Builder
	for _, hook := range hooks.MatchingHooks(cfg.Hooks, event, nil) {
		hookTrigger := hooks.Trigger{
			Event:          event,
			HookID:         hook.ID,
			AgentID:        cfg.ID.String(),
			ProjectID:      hookProjectID(trigger),
			ConversationID: trigger.ConversationID.String(),
			Tool:           tool,
			StopReason:     stopReason,
			Workdir:        hookWorkdir(trigger),
		}
		result := executor.Execute(ctx, hook, hookTrigger)
		if e.log != nil && (result.Error != "" || result.TimedOut) {
			e.log.Warn("executor: lifecycle hook failed",
				"event", string(event), "hook_id", hook.ID,
				"exit_code", result.ExitCode, "timed_out", result.TimedOut, "error", result.Error)
		}
		if stdout := strings.TrimSpace(result.Stdout); stdout != "" {
			note.WriteString("## Hook Output (")
			note.WriteString(string(event))
			note.WriteString(")\n\n")
			note.WriteString(stdout)
			note.WriteString("\n\n")
		}
	}
	return strings.TrimSpace(note.String())
}

// applyHookOutput prepends a lifecycle hook note to the turn message. The
// note already ends without a trailing separator contract — applyHookOutput
// owns the join so an empty note leaves the message byte-identical.
func applyHookOutput(message, note string) string {
	if note == "" {
		return message
	}
	return note + "\n\n" + message
}

// environmentInputExecutor is the static-environment execution surface hooks
// need. Declared here (rather than in sandbox) because only the executor
// adapts it to hooks.SandboxExecutor.
type environmentInputExecutor interface {
	ExecEnvironmentWithInput(
		ctx context.Context,
		backendRef string,
		workdir string,
		cmd []string,
		stdin io.Reader,
		stdout io.Writer,
		stderr io.Writer,
	) (int, error)
}

// environmentSandboxAdapter adapts a static-environment backend to
// hooks.SandboxExecutor so one runner drives both sandbox kinds.
type environmentSandboxAdapter struct {
	executor   environmentInputExecutor
	backendRef string
}

// ExecWithInput runs cmd inside the static environment identified by
// backendRef, ignoring containerID (the environment ref already names it).
func (a environmentSandboxAdapter) ExecWithInput(
	ctx context.Context,
	_ string,
	workdir string,
	cmd []string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
) (int, error) {
	return a.executor.ExecEnvironmentWithInput(ctx, a.backendRef, workdir, cmd, stdin, stdout, stderr)
}
