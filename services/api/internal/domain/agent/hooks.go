package agentdom

import "strings"

// Hook lifecycle event names. Keep in sync with
// services/agent-runner/internal/hooks.Event.
const (
	HookEventSessionStart   = "session.start"
	HookEventTurnStart      = "turn.start"
	HookEventToolCallBefore = "tool.call.before"
	HookEventToolCallAfter  = "tool.call.after"
	HookEventTurnEnd        = "turn.end"
)

// Hook on-error policies. Keep in sync with
// services/agent-runner/internal/hooks.OnError.
const (
	HookOnErrorOpen   = "open"
	HookOnErrorClosed = "closed"
)

// Hook timeout bounds, matching hooks.DefaultTimeout/MaxTimeout on the runner.
const (
	DefaultHookTimeoutSeconds = 10
	MinHookTimeoutSeconds     = 1
	MaxHookTimeoutSeconds     = 60
)

// ValidHookEvents is the set of lifecycle events a hook may subscribe to.
var ValidHookEvents = map[string]bool{
	HookEventSessionStart:   true,
	HookEventTurnStart:      true,
	HookEventToolCallBefore: true,
	HookEventToolCallAfter:  true,
	HookEventTurnEnd:        true,
}

// ValidateHook checks the hook contract stored by the API. Blocking is only
// meaningful (and required) for tool.call.before; every other event is
// observational.
func ValidateHook(h *AgentHook) error {
	if strings.TrimSpace(h.Command) == "" {
		return ErrHookCommandRequired
	}
	if !ValidHookEvents[h.Event] {
		return ErrHookEventInvalid
	}
	if h.OnError != HookOnErrorOpen && h.OnError != HookOnErrorClosed {
		return ErrHookOnErrorInvalid
	}
	if h.TimeoutSeconds < MinHookTimeoutSeconds || h.TimeoutSeconds > MaxHookTimeoutSeconds {
		return ErrHookTimeoutInvalid
	}
	if h.Position < 0 {
		return ErrHookPositionInvalid
	}
	if h.Blocking != (h.Event == HookEventToolCallBefore) {
		return ErrHookBlockingInvalid
	}
	return nil
}
