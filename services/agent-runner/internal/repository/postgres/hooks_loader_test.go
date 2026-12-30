package postgres

import (
	"testing"

	"github.com/Paca-AI/agent-runner/internal/hooks"
)

func TestHookFromRecord(t *testing.T) {
	got := hookFromRecord(hookRecord{
		ID:             "hook-1",
		Event:          "tool.call.before",
		Matcher:        "developer__shell",
		Command:        "exit 2",
		TimeoutSeconds: 15,
		Blocking:       true,
		OnError:        "closed",
		Enabled:        true,
		Position:       4,
	})
	want := hooks.Hook{
		ID:             "hook-1",
		Event:          hooks.EventToolCallBefore,
		Matcher:        "developer__shell",
		Command:        "exit 2",
		TimeoutSeconds: 15,
		Blocking:       true,
		OnError:        hooks.OnErrorClosed,
		Enabled:        true,
		Position:       4,
	}
	if got != want {
		t.Fatalf("hookFromRecord = %+v, want %+v", got, want)
	}
}
