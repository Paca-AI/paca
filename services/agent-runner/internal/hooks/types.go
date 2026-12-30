package hooks

import "time"

const (
	// DefaultTimeout is the timeout applied when a hook omits one.
	DefaultTimeout = 10 * time.Second
	// MaxTimeout is the largest timeout a hook may request.
	MaxTimeout = 60 * time.Second
	// MaxOutputBytes is the maximum retained output per stream.
	MaxOutputBytes = 64 * 1024
)

// Event identifies the lifecycle point that triggers a hook.
type Event string

const (
	// EventSessionStart fires after sandbox setup and before the first prompt.
	EventSessionStart Event = "session.start"
	// EventTurnStart fires when a prompt is dispatched.
	EventTurnStart Event = "turn.start"
	// EventToolCallBefore fires before a tool permission decision.
	EventToolCallBefore Event = "tool.call.before"
	// EventToolCallAfter fires when a tool call reaches a terminal state.
	EventToolCallAfter Event = "tool.call.after"
	// EventTurnEnd fires when a turn reaches its terminal stop reason.
	EventTurnEnd Event = "turn.end"
)

// OnError controls whether hook failures fail open or closed.
type OnError string

const (
	// OnErrorOpen allows execution when the hook itself fails.
	OnErrorOpen OnError = "open"
	// OnErrorClosed blocks execution when the hook itself fails.
	OnErrorClosed OnError = "closed"
)

// Hook describes one configured lifecycle command.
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

// Trigger is the JSON payload sent to a hook over stdin.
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

// ToolContext describes the tool call associated with a trigger.
type ToolContext struct {
	Name   string `json:"name"`
	Args   any    `json:"args,omitempty"`
	Status string `json:"status,omitempty"`
}

// TurnContext describes the turn associated with a trigger.
type TurnContext struct {
	ID string `json:"id"`
	// Iteration is the tool-call count at the point the hook fired.
	Iteration int `json:"iteration"`
	// StopReason is set only for turn.end, once the prompt has finished.
	StopReason string `json:"stop_reason,omitempty"`
}

// Decision is the hook runner's allow or block result.
type Decision string

const (
	// DecisionAllow means the hook permits the operation.
	DecisionAllow Decision = "allow"
	// DecisionBlock means the hook denies the operation.
	DecisionBlock Decision = "block"
)

// Result contains the hook decision, output, timing, and failure metadata.
type Result struct {
	Decision Decision      `json:"decision"`
	ExitCode int           `json:"exit_code"`
	Stdout   string        `json:"stdout"`
	Stderr   string        `json:"stderr"`
	Duration time.Duration `json:"duration"`
	TimedOut bool          `json:"timed_out"`
	Error    string        `json:"error,omitempty"`
}

// Timeout returns the configured timeout after applying the default and cap.
func (h Hook) Timeout() time.Duration {
	if h.TimeoutSeconds <= 0 {
		return DefaultTimeout
	}
	maxSeconds := int(MaxTimeout / time.Second)
	if h.TimeoutSeconds >= maxSeconds {
		return MaxTimeout
	}
	return time.Duration(h.TimeoutSeconds) * time.Second
}
