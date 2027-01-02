package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Paca-AI/agent-runner/internal/hooks"
)

const permissionRequestID = "perm-1"

type permissionOutcome struct {
	outcome  string
	optionID string
}

type permissionTestResult struct {
	outcome permissionOutcome
}

type testExitError int

func (e testExitError) Error() string { return fmt.Sprintf("exit %d", int(e)) }
func (e testExitError) ExitCode() int { return int(e) }

func permissionParams(options string) string {
	return fmt.Sprintf(`{"sessionId":"sess-1","toolCall":{"toolCallId":"tc-1","title":"shell · rm -rf build","kind":"execute","status":"pending","rawInput":{"command":"rm -rf build"}},"options":%s}`, options)
}

const allowAndRejectOptions = `[{"optionId":"allow-once","name":"Allow once","kind":"allow_once"},{"optionId":"reject-once","name":"Reject once","kind":"reject_once"}]`

func runPermissionTest(
	t *testing.T,
	gate *PermissionGate,
	runner hooks.CommandRunnerFunc,
	options string,
) permissionTestResult {
	t.Helper()

	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	var promptID atomic.Int64
	outcomes := make(chan permissionOutcome, 1)
	sessionID := "sess-1"

	srv.onPost = func(s *acpMockServer, req rpcRequest, _ string) {
		switch req.Method {
		case "session/new":
			s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":%q}}`, req.ID, sessionID))
		case "session/prompt":
			promptID.Store(req.ID)
			s.enqueueSession(sessionID, fmt.Sprintf(
				`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"shell · rm -rf build","_meta":{"goose":{"toolCall":{"toolName":"shell","extensionName":"developer"}}}}}}`,
				sessionID,
			))
			s.enqueueSession(sessionID, fmt.Sprintf(
				`{"jsonrpc":"2.0","id":%q,"method":"session/request_permission","params":%s}`,
				permissionRequestID,
				options,
			))
		}
	}
	srv.onRawPost = func(raw []byte, _ string) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Errorf("decoding client POST: %v", err)
			return
		}
		if msg.Method != "" || string(msg.ID) != `"`+permissionRequestID+`"` {
			return
		}
		var result struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		if err := json.Unmarshal(msg.Result, &result); err != nil {
			t.Errorf("decoding permission outcome: %v", err)
			return
		}
		outcomes <- permissionOutcome{outcome: result.Outcome.Outcome, optionID: result.Outcome.OptionID}
		if id := promptID.Load(); id != 0 {
			srv.enqueueSession(sessionID, fmt.Sprintf(
				`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`,
				id,
			))
		}
	}

	ts := httptest.NewServer(srv.handler())
	t.Cleanup(ts.Close)

	client := NewClient(ts.URL, testSecret, nil)
	t.Cleanup(client.Close)
	if gate != nil {
		if runner != nil {
			gate.Executor = hooks.NewExecutor(runner)
		}
		client.SetPermissionGate(*gate)
	}
	if err := client.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := client.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if _, _, err := client.Prompt(context.Background(), sessionID, []ContentBlock{TextBlock("hi")}, 0, nil); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	select {
	case outcome := <-outcomes:
		return permissionTestResult{outcome: outcome}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for permission response")
		return permissionTestResult{}
	}
}

func hookResultRunner(
	triggers *[]hooks.Trigger,
	commands *[]string,
	err error,
	stdout string,
) hooks.CommandRunnerFunc {
	return func(_ context.Context, command, _ string, stdin io.Reader, out, _ io.Writer) error {
		raw, readErr := io.ReadAll(stdin)
		if readErr != nil {
			return readErr
		}
		var trigger hooks.Trigger
		if unmarshalErr := json.Unmarshal(raw, &trigger); unmarshalErr != nil {
			return unmarshalErr
		}
		*triggers = append(*triggers, trigger)
		*commands = append(*commands, command)
		_, _ = io.WriteString(out, stdout)
		return err
	}
}

func TestPromptPermission_NoHooksAutoApproves(t *testing.T) {
	result := runPermissionTest(t, nil, nil, permissionParams(allowAndRejectOptions))
	if result.outcome.outcome != "selected" || result.outcome.optionID != "allow-once" {
		t.Fatalf("outcome = %+v, want selected allow-once", result.outcome)
	}
}

func TestPromptPermission_AllowHookRunsOnceAtPermissionSeam(t *testing.T) {
	var triggers []hooks.Trigger
	var commands []string
	runner := hookResultRunner(&triggers, &commands, nil, "ok")
	gate := &PermissionGate{
		Hooks: []hooks.Hook{{
			ID:             "hook-1",
			Event:          hooks.EventToolCallBefore,
			Matcher:        "developer__shell",
			Command:        "check-tool",
			Blocking:       true,
			Enabled:        true,
			TimeoutSeconds: 5,
		}},
		AgentID:        "agent-1",
		ProjectID:      "project-1",
		ConversationID: "conversation-1",
		Workdir:        "/work",
	}

	result := runPermissionTest(t, gate, runner, permissionParams(allowAndRejectOptions))
	if result.outcome.outcome != "selected" || result.outcome.optionID != "allow-once" {
		t.Fatalf("outcome = %+v, want selected allow-once", result.outcome)
	}
	if len(triggers) != 1 {
		t.Fatalf("hook calls = %d, want 1", len(triggers))
	}
	if len(commands) != 1 || commands[0] != "check-tool" {
		t.Fatalf("commands = %v, want [check-tool]", commands)
	}
	trigger := triggers[0]
	if trigger.Event != hooks.EventToolCallBefore || trigger.HookID != "hook-1" {
		t.Fatalf("trigger = %+v, want tool.call.before for hook-1", trigger)
	}
	if trigger.AgentID != "agent-1" || trigger.ProjectID != "project-1" || trigger.ConversationID != "conversation-1" {
		t.Fatalf("trigger IDs = %+v", trigger)
	}
	if trigger.Workdir != "/work" {
		t.Fatalf("trigger workdir = %q, want /work", trigger.Workdir)
	}
	if trigger.Tool == nil || trigger.Tool.Name != "developer__shell" || trigger.Tool.Status != "pending" {
		t.Fatalf("trigger tool = %+v", trigger.Tool)
	}
	args, ok := trigger.Tool.Args.(map[string]any)
	if !ok || args["command"] != "rm -rf build" {
		t.Fatalf("trigger tool args = %#v", trigger.Tool.Args)
	}
	if trigger.Turn == nil || trigger.Turn.ID == "" {
		t.Fatalf("trigger turn = %+v", trigger.Turn)
	}
}

func TestPromptPermission_MatchesRawGooseToolName(t *testing.T) {
	var triggers []hooks.Trigger
	var commands []string
	runner := hookResultRunner(&triggers, &commands, testExitError(2), "blocked")
	gate := &PermissionGate{
		Hooks: []hooks.Hook{{
			ID:      "hook-raw-name",
			Event:   hooks.EventToolCallBefore,
			Matcher: "shell",
			Command: "deny-tool",
			Enabled: true,
		}},
	}
	result := runPermissionTest(t, gate, runner, permissionParams(allowAndRejectOptions))
	if result.outcome.outcome != "selected" || result.outcome.optionID != "reject-once" {
		t.Fatalf("outcome = %+v, want selected reject-once", result.outcome)
	}
	if len(triggers) != 1 {
		t.Fatalf("hook calls = %d, want raw toolName matcher to run once", len(triggers))
	}
}

func TestSetHookResultSink_UpdatesGateExecutorSink(t *testing.T) {
	var triggers []hooks.Trigger
	var commands []string
	runner := hookResultRunner(&triggers, &commands, testExitError(1), "boom")

	client := NewClient("http://127.0.0.1", testSecret, nil)
	client.SetPermissionGate(PermissionGate{
		Executor: hooks.NewExecutor(runner),
		Hooks: []hooks.Hook{{
			ID:      "hook-sink",
			Event:   hooks.EventToolCallBefore,
			Matcher: "shell",
			Command: "check-tool",
			OnError: hooks.OnErrorClosed,
			Enabled: true,
		}},
	})

	var observed []hooks.Result
	client.SetHookResultSink(func(_ hooks.Hook, result hooks.Result) {
		observed = append(observed, result)
	})

	frame := rpcFrame{
		Params: json.RawMessage(permissionParams(allowAndRejectOptions)),
	}
	outcome := client.permissionOutcome(context.Background(), frame, 1, 1, nil)
	if got := outcome["outcome"].(map[string]any)["optionId"]; got != "reject-once" {
		t.Fatalf("optionId = %v, want reject-once", got)
	}
	if len(observed) != 1 {
		t.Fatalf("observed hook results = %d, want 1", len(observed))
	}
	if observed[0].Decision != hooks.DecisionBlock || observed[0].ExitCode != 1 {
		t.Fatalf("observed result = %+v, want DecisionBlock with exit 1", observed[0])
	}
}
