package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Paca-AI/agent-runner/internal/hooks"
)

func TestPromptPermission_BlockHookDenies(t *testing.T) {
	var triggers []hooks.Trigger
	var commands []string
	runner := hookResultRunner(&triggers, &commands, testExitError(2), "blocked by policy")
	gate := &PermissionGate{
		Hooks: []hooks.Hook{{
			ID:      "hook-deny",
			Event:   hooks.EventToolCallBefore,
			Matcher: "*",
			Command: "deny-tool",
			Enabled: true,
		}},
	}
	result := runPermissionTest(t, gate, runner, permissionParams(allowAndRejectOptions))
	if result.outcome.outcome != "selected" || result.outcome.optionID != "reject-once" {
		t.Fatalf("outcome = %+v, want selected reject-once", result.outcome)
	}
	if len(triggers) != 1 {
		t.Fatalf("hook calls = %d, want 1", len(triggers))
	}
}

func TestPromptPermission_BlockWithoutRejectOptionCancels(t *testing.T) {
	options := `[{"optionId":"allow-once","name":"Allow once","kind":"allow_once"}]`
	var triggers []hooks.Trigger
	var commands []string
	runner := hookResultRunner(&triggers, &commands, testExitError(2), "blocked")
	gate := &PermissionGate{Hooks: []hooks.Hook{{
		ID:      "hook-deny",
		Event:   hooks.EventToolCallBefore,
		Command: "deny-tool",
		Enabled: true,
	}}}
	result := runPermissionTest(t, gate, runner, permissionParams(options))
	if result.outcome.outcome != "cancelled" {
		t.Fatalf("outcome = %+v, want cancelled", result.outcome)
	}
}

func TestPromptPermission_HookErrorPolicy(t *testing.T) {
	tests := []struct {
		name     string
		onError  hooks.OnError
		err      error
		want     string
		optionID string
	}{
		{name: "open allows hook error", onError: hooks.OnErrorOpen, err: testExitError(1), want: "selected", optionID: "allow-once"},
		{name: "closed blocks hook error", onError: hooks.OnErrorClosed, err: testExitError(1), want: "selected", optionID: "reject-once"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var triggers []hooks.Trigger
			var commands []string
			runner := hookResultRunner(&triggers, &commands, tt.err, "stderr text")
			gate := &PermissionGate{Hooks: []hooks.Hook{{
				ID:      "hook-error",
				Event:   hooks.EventToolCallBefore,
				Command: "check-tool",
				OnError: tt.onError,
				Enabled: true,
			}}}
			result := runPermissionTest(t, gate, runner, permissionParams(allowAndRejectOptions))
			if result.outcome.outcome != tt.want || result.outcome.optionID != tt.optionID {
				t.Fatalf("outcome = %+v, want %s %s", result.outcome, tt.want, tt.optionID)
			}
		})
	}
}

func TestPromptPermission_FiltersDisabledEventAndMatcherHooks(t *testing.T) {
	var triggers []hooks.Trigger
	var commands []string
	runner := hookResultRunner(&triggers, &commands, testExitError(2), "blocked")
	gate := &PermissionGate{Hooks: []hooks.Hook{
		{ID: "disabled", Event: hooks.EventToolCallBefore, Matcher: "shell", Command: "disabled", Enabled: false},
		{ID: "other-event", Event: hooks.EventTurnEnd, Matcher: "shell", Command: "other-event", Enabled: true},
		{ID: "other-tool", Event: hooks.EventToolCallBefore, Matcher: "edit", Command: "other-tool", Enabled: true},
	}}
	result := runPermissionTest(t, gate, runner, permissionParams(allowAndRejectOptions))
	if result.outcome.outcome != "selected" || result.outcome.optionID != "allow-once" {
		t.Fatalf("outcome = %+v, want selected allow-once", result.outcome)
	}
	if len(triggers) != 0 {
		t.Fatalf("hook calls = %d, want 0", len(triggers))
	}
}

func TestPromptPermission_UnknownServerRequestGetsMethodNotFound(t *testing.T) {
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	var promptID atomic.Int64
	responses := make(chan string, 1)
	sessionID := "sess-1"
	srv.onPost = func(s *acpMockServer, req rpcRequest, _ string) {
		switch req.Method {
		case "session/new":
			s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":%q}}`, req.ID, sessionID))
		case "session/prompt":
			promptID.Store(req.ID)
			s.enqueueSession(sessionID, `{"jsonrpc":"2.0","id":901,"method":"fs/read_text_file","params":{"sessionId":"sess-1"}}`)
		}
	}
	srv.onRawPost = func(raw []byte, _ string) {
		var msg struct {
			ID     int64     `json:"id"`
			Method string    `json:"method"`
			Error  *rpcError `json:"error"`
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Errorf("decoding client POST: %v", err)
			return
		}
		if msg.Method != "" || msg.ID != 901 || msg.Error == nil {
			return
		}
		responses <- msg.Error.Message
		if id := promptID.Load(); id != 0 {
			srv.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, id))
		}
	}
	ts := httptest.NewServer(srv.handler())
	t.Cleanup(ts.Close)
	client := NewClient(ts.URL, testSecret, nil)
	t.Cleanup(client.Close)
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
	case message := <-responses:
		if !strings.Contains(message, "Method not found: fs/read_text_file") {
			t.Fatalf("error message = %q", message)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for method-not-found response")
	}
}
