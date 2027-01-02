package observability

import (
	"encoding/json"
	"time"

	"github.com/Paca-AI/agent-runner/internal/hooks"
)

// HookRunPayload is the durable payload for one completed hook execution.
type HookRunPayload struct {
	HookID         string         `json:"hook_id"`
	Event          hooks.Event    `json:"event"`
	Decision       hooks.Decision `json:"decision"`
	ExitCode       int            `json:"exit_code"`
	Duration       time.Duration  `json:"duration"`
	TimedOut       bool           `json:"timed_out"`
	Stdout         string         `json:"stdout,omitempty"`
	Stderr         string         `json:"stderr,omitempty"`
	Error          string         `json:"error,omitempty"`
	AgentID        string         `json:"agent_id,omitempty"`
	ProjectID      string         `json:"project_id,omitempty"`
	ConversationID string         `json:"conversation_id,omitempty"`
}

// Payload serializes a hook result for a conversation event.
func Payload(hook hooks.Hook, result hooks.Result, agentID, projectID, conversationID string) []byte {
	payload, _ := json.Marshal(HookRunPayload{
		HookID: hook.ID, Event: hook.Event, Decision: result.Decision,
		ExitCode: result.ExitCode, Duration: result.Duration,
		TimedOut: result.TimedOut, Stdout: result.Stdout,
		Stderr: result.Stderr, Error: result.Error,
		AgentID: agentID, ProjectID: projectID, ConversationID: conversationID,
	})
	return payload
}
