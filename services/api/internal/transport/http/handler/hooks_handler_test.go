package handler_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func TestAddHook_Validation(t *testing.T) {
	tests := []struct {
		name string
		body map[string]any
	}{
		{name: "missing event", body: map[string]any{"command": "echo ok"}},
		{name: "missing command", body: map[string]any{"event": "tool.call.before", "command": "  "}},
		{name: "invalid event", body: map[string]any{"event": "tool.call", "command": "echo ok"}},
		{name: "invalid timeout", body: map[string]any{"event": "tool.call.before", "command": "echo ok", "timeout_seconds": 61}},
		{name: "invalid on_error", body: map[string]any{"event": "tool.call.before", "command": "echo ok", "on_error": "retry"}},
		{name: "negative position", body: map[string]any{"event": "tool.call.before", "command": "echo ok", "position": -1}},
		{name: "blocking false on tool hook", body: map[string]any{"event": "tool.call.before", "command": "echo ok", "blocking": false}},
		{name: "blocking true on turn hook", body: map[string]any{"event": "turn.start", "command": "echo ok", "blocking": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newAgentRouter(validAgentSvc())
			projectID := uuid.New()
			agentID := uuid.New()
			w := doAgentRequest(t, r, http.MethodPost,
				"/projects/"+projectID.String()+"/agents/"+agentID.String()+"/hooks",
				tt.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestAddHook_ValidRequest_Returns201(t *testing.T) {
	r := newAgentRouter(validAgentSvc())
	projectID := uuid.New()
	agentID := uuid.New()

	w := doAgentRequest(t, r, http.MethodPost,
		"/projects/"+projectID.String()+"/agents/"+agentID.String()+"/hooks",
		map[string]any{
			"event":           "tool.call.before",
			"matcher":         "developer__shell",
			"command":         "exit 0",
			"timeout_seconds": 5,
			"blocking":        true,
			"on_error":        "closed",
			"enabled":         true,
			"position":        2,
		})
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
}
