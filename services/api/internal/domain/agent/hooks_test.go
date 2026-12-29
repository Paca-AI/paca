package agentdom

import (
	"errors"
	"testing"
)

func validHook() *AgentHook {
	return &AgentHook{
		Event:          HookEventToolCallBefore,
		Matcher:        "developer__shell",
		Command:        "exit 0",
		TimeoutSeconds: DefaultHookTimeoutSeconds,
		Blocking:       true,
		OnError:        HookOnErrorOpen,
		Position:       0,
	}
}

func TestValidateHook_Valid(t *testing.T) {
	if err := ValidateHook(validHook()); err != nil {
		t.Fatalf("valid hook rejected: %v", err)
	}
	observational := validHook()
	observational.Event = HookEventTurnEnd
	observational.Blocking = false
	if err := ValidateHook(observational); err != nil {
		t.Fatalf("valid observational hook rejected: %v", err)
	}
}

func TestValidateHook_Invalid(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*AgentHook)
		want   error
	}{
		{name: "empty command", mutate: func(h *AgentHook) { h.Command = "   " }, want: ErrHookCommandRequired},
		{name: "unknown event", mutate: func(h *AgentHook) { h.Event = "tool.call" }, want: ErrHookEventInvalid},
		{name: "timeout zero", mutate: func(h *AgentHook) { h.TimeoutSeconds = 0 }, want: ErrHookTimeoutInvalid},
		{name: "timeout too high", mutate: func(h *AgentHook) { h.TimeoutSeconds = MaxHookTimeoutSeconds + 1 }, want: ErrHookTimeoutInvalid},
		{name: "unknown on_error", mutate: func(h *AgentHook) { h.OnError = "retry" }, want: ErrHookOnErrorInvalid},
		{name: "negative position", mutate: func(h *AgentHook) { h.Position = -1 }, want: ErrHookPositionInvalid},
		{name: "tool hook non-blocking", mutate: func(h *AgentHook) { h.Blocking = false }, want: ErrHookBlockingInvalid},
		{name: "non-tool hook blocking", mutate: func(h *AgentHook) { h.Event = HookEventTurnStart }, want: ErrHookBlockingInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hook := validHook()
			tt.mutate(hook)
			if err := ValidateHook(hook); !errors.Is(err, tt.want) {
				t.Fatalf("ValidateHook error = %v, want %v", err, tt.want)
			}
		})
	}
}
