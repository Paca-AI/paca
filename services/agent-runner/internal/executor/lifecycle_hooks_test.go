package executor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/hooks"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

func lifecycleTestExecutor(log *slog.Logger) *Executor {
	return &Executor{log: log}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestRunLifecycleHooksCollectsStdoutAndSkipsToolMatchers(t *testing.T) {
	var payloads []hooks.Trigger
	runner := hooks.CommandRunnerFunc(func(_ context.Context, command, _ string, stdin io.Reader, stdout, _ io.Writer) error {
		var payload hooks.Trigger
		if err := json.NewDecoder(stdin).Decode(&payload); err != nil {
			return err
		}
		payloads = append(payloads, payload)
		_, _ = stdout.Write([]byte(command))
		return nil
	})
	cfg := agent.Config{ID: uuid.New(), Hooks: []hooks.Hook{
		{ID: "later", Event: hooks.EventTurnStart, Command: "second", Enabled: true, Position: 2},
		{ID: "first", Event: hooks.EventTurnStart, Command: "first", Enabled: true, Position: 1},
		{ID: "tool-matcher", Event: hooks.EventTurnStart, Command: "should-not-run", Enabled: true, Position: 3, Matcher: "developer__shell"},
		{ID: "disabled", Event: hooks.EventTurnStart, Command: "disabled", Enabled: false},
	}}
	trigger := agent.Trigger{ConversationID: uuid.New(), ProjectID: uuid.New()}

	note := lifecycleTestExecutor(discardLogger()).runLifecycleHooks(
		context.Background(), hooks.NewExecutor(runner), cfg, trigger,
		hooks.EventTurnStart, nil, "",
	)

	if len(payloads) != 2 || payloads[0].HookID != "first" || payloads[1].HookID != "later" {
		t.Fatalf("payloads = %+v, want hooks in position order", payloads)
	}
	if !strings.Contains(note, "first") || !strings.Contains(note, "second") || strings.Contains(note, "should-not-run") {
		t.Fatalf("note = %q", note)
	}
	for _, payload := range payloads {
		if payload.Event != hooks.EventTurnStart || payload.Tool != nil || payload.Turn != nil {
			t.Fatalf("payload = %+v", payload)
		}
		if payload.AgentID != cfg.ID.String() || payload.ProjectID != trigger.ProjectID.String() ||
			payload.ConversationID != trigger.ConversationID.String() {
			t.Fatalf("identity payload = %+v", payload)
		}
	}
}

func TestRunLifecycleHooksSwallowsErrorsAndEmptyOutput(t *testing.T) {
	broken := hooks.CommandRunnerFunc(func(context.Context, string, string, io.Reader, io.Writer, io.Writer) error {
		return errors.New("boom")
	})
	cfg := agent.Config{ID: uuid.New(), Hooks: []hooks.Hook{
		{ID: "broken", Event: hooks.EventSessionStart, Command: "x", Enabled: true},
	}}
	trigger := agent.Trigger{ConversationID: uuid.New()}
	note := lifecycleTestExecutor(discardLogger()).runLifecycleHooks(
		context.Background(), hooks.NewExecutor(broken), cfg, trigger,
		hooks.EventSessionStart, nil, "",
	)
	if note != "" {
		t.Fatalf("note = %q, want empty", note)
	}

	// No matching hooks at all also yields an empty note.
	note = lifecycleTestExecutor(discardLogger()).runLifecycleHooks(
		context.Background(), hooks.NewExecutor(broken), agent.Config{ID: uuid.New()}, trigger,
		hooks.EventSessionStart, nil, "",
	)
	if note != "" {
		t.Fatalf("note = %q, want empty", note)
	}
}

func TestRunLifecycleHooksCarriesStopReasonOnlyForTurnEnd(t *testing.T) {
	var payloads []hooks.Trigger
	runner := hooks.CommandRunnerFunc(func(_ context.Context, _ string, _ string, stdin io.Reader, _ io.Writer, _ io.Writer) error {
		var payload hooks.Trigger
		if err := json.NewDecoder(stdin).Decode(&payload); err != nil {
			return err
		}
		payloads = append(payloads, payload)
		return nil
	})
	cfg := agent.Config{ID: uuid.New(), Hooks: []hooks.Hook{
		{ID: "end", Event: hooks.EventTurnEnd, Command: "x", Enabled: true},
		{ID: "start", Event: hooks.EventTurnStart, Command: "x", Enabled: true},
	}}
	trigger := agent.Trigger{ConversationID: uuid.New()}
	e := lifecycleTestExecutor(discardLogger())
	e.runLifecycleHooks(context.Background(), hooks.NewExecutor(runner), cfg, trigger, hooks.EventTurnStart, nil, "")
	e.runLifecycleHooks(context.Background(), hooks.NewExecutor(runner), cfg, trigger, hooks.EventTurnEnd, nil, "end_turn")

	if len(payloads) != 2 {
		t.Fatalf("payloads = %+v", payloads)
	}
	if payloads[0].Event != hooks.EventTurnStart || payloads[0].StopReason != "" || payloads[0].Turn != nil {
		t.Fatalf("turn.start payload = %+v", payloads[0])
	}
	if payloads[1].Event != hooks.EventTurnEnd || payloads[1].StopReason != "end_turn" || payloads[1].Turn != nil {
		t.Fatalf("turn.end payload = %+v", payloads[1])
	}
}

func TestApplyHookOutput(t *testing.T) {
	if got := applyHookOutput("base", ""); got != "base" {
		t.Fatalf("empty note changed message: %q", got)
	}
	if got := applyHookOutput("base", "note"); got != "note\n\nbase" {
		t.Fatalf("got %q", got)
	}
}

func TestLifecycleHookExecutorRequiresLLMAgentWithHooks(t *testing.T) {
	e := &Executor{opts: Options{AgentHooksEnabled: true}}
	trigger := agent.Trigger{ConversationID: uuid.New()}
	if _, ok := e.lifecycleHookExecutor(context.Background(), agent.Config{AgentType: agent.AgentTypeProviderCLI, Hooks: []hooks.Hook{{Enabled: true}}}, trigger, "c", false); ok {
		t.Fatal("provider_cli must not get lifecycle hooks")
	}
	if _, ok := e.lifecycleHookExecutor(context.Background(), agent.Config{AgentType: agent.AgentTypeLLM}, trigger, "c", false); ok {
		t.Fatal("agent without hooks must not get lifecycle hooks")
	}
	if _, ok := e.lifecycleHookExecutor(context.Background(), agent.Config{AgentType: agent.AgentTypeLLM, Hooks: []hooks.Hook{{Enabled: true}}}, trigger, "c", false); ok {
		t.Fatal("backend without stdin exec must not get lifecycle hooks")
	}

	stdinBackend := &stdinSandbox{}
	e = &Executor{sandboxMgr: stdinBackend, opts: Options{AgentHooksEnabled: true}}
	executor, ok := e.lifecycleHookExecutor(context.Background(), agent.Config{AgentType: agent.AgentTypeLLM, Hooks: []hooks.Hook{{Enabled: true}}}, trigger, "container-1", false)
	if !ok {
		t.Fatal("llm agent with hooks and stdin backend must get lifecycle hooks")
	}
	res := executor.Execute(context.Background(), hooks.Hook{Command: "echo ok", Enabled: true}, hooks.Trigger{Event: hooks.EventTurnStart, Workdir: sandboxWorkdir})
	if res.ExitCode != 0 || strings.TrimSpace(res.Stdout) != "ok" {
		t.Fatalf("result = %+v", res)
	}
	if stdinBackend.container != "container-1" || stdinBackend.workdir != sandboxWorkdir {
		t.Fatalf("backend call container=%q workdir=%q", stdinBackend.container, stdinBackend.workdir)
	}
}

type stdinSandbox struct {
	sandbox.FullBackend
	container, workdir string
}

func (s *stdinSandbox) ExecWithInput(_ context.Context, container, workdir string, cmd []string, _ io.Reader, stdout, _ io.Writer) (int, error) {
	s.container, s.workdir = container, workdir
	if len(cmd) == 3 && cmd[0] == "sh" && cmd[1] == "-c" && cmd[2] == "echo ok" {
		_, _ = stdout.Write([]byte("ok\n"))
	}
	return 0, nil
}
