package acp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/Paca-AI/agent-runner/internal/hooks"
)

func afterTestClient(hooksList []hooks.Hook, payloads *[]hooks.Trigger) *Client {
	*payloads = nil
	runner := hooks.CommandRunnerFunc(func(_ context.Context, _ string, _ string, stdin io.Reader, _ io.Writer, _ io.Writer) error {
		var trigger hooks.Trigger
		if err := json.NewDecoder(stdin).Decode(&trigger); err != nil {
			return err
		}
		*payloads = append(*payloads, trigger)
		return nil
	})
	client := &Client{}
	client.SetPermissionGate(PermissionGate{
		Executor:       hooks.NewExecutor(runner),
		Hooks:          hooksList,
		AgentID:        "agent-1",
		ProjectID:      "project-1",
		ConversationID: "conversation-1",
		Workdir:        "/work",
	})
	return client
}

func TestToolCallAfterRunsOncePerTerminalToolCall(t *testing.T) {
	var payloads []hooks.Trigger
	client := afterTestClient([]hooks.Hook{
		{ID: "after-shell", Event: hooks.EventToolCallAfter, Matcher: "developer__shell", Enabled: true, Position: 0},
		{ID: "after-any", Event: hooks.EventToolCallAfter, Enabled: true, Position: 1},
		{ID: "before-ignored", Event: hooks.EventToolCallBefore, Enabled: true, Position: 2},
	}, &payloads)

	toolNames := map[string]gooseToolIdentity{
		"tc-1": {ToolName: "shell", ExtensionName: "developer"},
	}
	fired := map[string]bool{}
	inProgress := json.RawMessage(`{"toolCallId":"tc-1","status":"in_progress","title":"shell"}`)
	completed := json.RawMessage(`{"toolCallId":"tc-1","status":"completed","title":"shell"}`)

	client.runToolCallAfterHooks(context.Background(), inProgress, 7, 2, toolNames, fired)
	if len(payloads) != 0 {
		t.Fatalf("non-terminal update fired hooks: %+v", payloads)
	}

	client.runToolCallAfterHooks(context.Background(), completed, 7, 3, toolNames, fired)
	if len(payloads) != 2 {
		t.Fatalf("payloads = %d, want 2 (%+v)", len(payloads), payloads)
	}
	for _, payload := range payloads {
		if payload.Event != hooks.EventToolCallAfter || payload.Tool == nil || payload.Tool.Name != "developer__shell" {
			t.Fatalf("payload = %+v", payload)
		}
		if payload.AgentID != "agent-1" || payload.ProjectID != "project-1" || payload.ConversationID != "conversation-1" {
			t.Fatalf("identity payload = %+v", payload)
		}
		if payload.Turn == nil || payload.Turn.ID != "7" || payload.Turn.Iteration != 3 {
			t.Fatalf("turn payload = %+v", payload.Turn)
		}
		if payload.Workdir != "/work" {
			t.Fatalf("workdir = %q", payload.Workdir)
		}
	}

	// A second terminal update for the same tool call (e.g. completed then
	// failed) must not fire the hooks again.
	client.runToolCallAfterHooks(context.Background(), json.RawMessage(`{"toolCallId":"tc-1","status":"failed"}`), 7, 4, toolNames, fired)
	if len(payloads) != 2 {
		t.Fatalf("duplicate terminal update fired hooks: %+v", payloads)
	}
}

func TestToolCallAfterSkippedWithoutGate(t *testing.T) {
	client := &Client{}
	payloads := map[string]bool{}
	// Must not panic or invoke anything without a gate.
	client.runToolCallAfterHooks(context.Background(), json.RawMessage(`{"toolCallId":"tc-1","status":"completed"}`), 1, 1, nil, payloads)
	if len(payloads) != 0 {
		t.Fatalf("fired without gate: %v", payloads)
	}
}

func TestToolCallAfterLogsHookFailure(t *testing.T) {
	failure := errors.New("boom")
	runner := hooks.CommandRunnerFunc(func(context.Context, string, string, io.Reader, io.Writer, io.Writer) error {
		return failure
	})
	var logged strings.Builder
	client := &Client{}
	client.SetPermissionGate(PermissionGate{
		Executor: hooks.NewExecutor(runner),
		Hooks:    []hooks.Hook{{ID: "broken", Event: hooks.EventToolCallAfter, Enabled: true}},
		Log:      slog.New(slog.NewTextHandler(&logged, nil)),
	})
	fired := map[string]bool{}
	client.runToolCallAfterHooks(context.Background(), json.RawMessage(`{"toolCallId":"tc-1","status":"completed"}`), 1, 1, nil, fired)
	if !strings.Contains(logged.String(), "tool.call.after hook failed") || !strings.Contains(logged.String(), "broken") {
		t.Fatalf("log = %q", logged.String())
	}
}

func TestToolCallAfterTitleFallbackAndStatuses(t *testing.T) {
	var payloads []hooks.Trigger
	client := afterTestClient([]hooks.Hook{{ID: "any", Event: hooks.EventToolCallAfter, Enabled: true}}, &payloads)
	fired := map[string]bool{}
	for _, status := range []string{"completed", "failed", "cancelled"} {
		raw := json.RawMessage(`{"toolCallId":"tc-` + status + `","status":"` + status + `","title":"custom_tool"}`)
		client.runToolCallAfterHooks(context.Background(), raw, 1, 1, nil, fired)
	}
	if len(payloads) != 3 {
		t.Fatalf("terminal statuses fired = %d, want 3", len(payloads))
	}
	if !strings.Contains(payloads[0].Tool.Name, "custom_tool") {
		t.Fatalf("fallback tool name = %q", payloads[0].Tool.Name)
	}
}
