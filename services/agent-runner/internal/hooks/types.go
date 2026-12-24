package hooks

import "time"

const (
	DefaultTimeout = 10 * time.Second
	MaxTimeout     = 60 * time.Second
	MaxOutputBytes = 64 * 1024
)

type Event string

const (
	EventSessionStart   Event = "session.start"
	EventTurnStart      Event = "turn.start"
	EventToolCallBefore Event = "tool.call.before"
	EventToolCallAfter  Event = "tool.call.after"
	EventTurnEnd        Event = "turn.end"
)

type OnError string

const (
	OnErrorOpen   OnError = "open"
	OnErrorClosed OnError = "closed"
)

type Hook struct {
	ID             string  `json:"id"`
	Event          Event   `json:"event"`
	Matcher        string  `json:"matcher,omitempty"`
	Command        string  `json:"command"`
	TimeoutSeconds int     `json:"timeout_seconds,omitempty"`
	Blocking       bool    `json:"blocking"`
	OnError        OnError `json:"on_error"`
	Enabled        bool    `json:"enabled"`
	Position       int     `json:"position"`
}

type Trigger struct {
	Event          Event        `json:"event"`
	HookID         string       `json:"hook_id"`
	AgentID        string       `json:"agent_id"`
	ProjectID      string       `json:"project_id"`
	ConversationID string       `json:"conversation_id"`
	Tool           *ToolContext `json:"tool,omitempty"`
	Turn           *TurnContext `json:"turn,omitempty"`
	Workdir        string       `json:"workdir"`
}

type ToolContext struct {
	Name   string `json:"name"`
	Args   any    `json:"args,omitempty"`
	Status string `json:"status,omitempty"`
}

type TurnContext struct {
	ID        string `json:"id"`
	Iteration int    `json:"iteration"`
}

type Decision string

const (
	DecisionAllow Decision = "allow"
	DecisionBlock Decision = "block"
)

type Result struct {
	Decision Decision      `json:"decision"`
	ExitCode int           `json:"exit_code"`
	Stdout   string        `json:"stdout"`
	Stderr   string        `json:"stderr"`
	Duration time.Duration `json:"duration"`
	TimedOut bool          `json:"timed_out"`
	Error    string        `json:"error,omitempty"`
}

func (h Hook) Timeout() time.Duration {
	if h.TimeoutSeconds <= 0 {
		return DefaultTimeout
	}
	timeout := time.Duration(h.TimeoutSeconds) * time.Second
	if timeout > MaxTimeout {
		return MaxTimeout
	}
	return timeout
}
