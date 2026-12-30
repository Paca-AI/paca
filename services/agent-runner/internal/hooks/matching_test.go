package hooks

import (
	"testing"
)

func TestMatchingHooksFiltersByEventEnabledAndMatcher(t *testing.T) {
	all := []Hook{
		{ID: "later", Event: EventTurnStart, Position: 2, Enabled: true},
		{ID: "first", Event: EventTurnStart, Position: 1, Enabled: true},
		{ID: "disabled", Event: EventTurnStart, Position: 0, Enabled: false},
		{ID: "other-event", Event: EventTurnEnd, Position: 0, Enabled: true},
		{ID: "tool-only", Event: EventTurnStart, Position: 3, Enabled: true, Matcher: "developer__shell"},
	}

	got := MatchingHooks(all, EventTurnStart, nil)
	if len(got) != 2 || got[0].ID != "first" || got[1].ID != "later" {
		t.Fatalf("non-tool match = %+v, want [first later]", got)
	}

	got = MatchingHooks(all, EventTurnEnd, nil)
	if len(got) != 1 || got[0].ID != "other-event" {
		t.Fatalf("event filter = %+v", got)
	}
}

func TestMatchingHooksMatchesToolNamesForToolEvents(t *testing.T) {
	all := []Hook{
		{ID: "any", Event: EventToolCallAfter, Position: 0, Enabled: true},
		{ID: "wildcard", Event: EventToolCallAfter, Position: 1, Enabled: true, Matcher: "*"},
		{ID: "shell", Event: EventToolCallAfter, Position: 2, Enabled: true, Matcher: "shell"},
		{ID: "canonical", Event: EventToolCallAfter, Position: 3, Enabled: true, Matcher: "developer__shell"},
		{ID: "unmatched", Event: EventToolCallAfter, Position: 4, Enabled: true, Matcher: "other"},
	}

	got := MatchingHooks(all, EventToolCallAfter, []string{"developer__shell", "shell"})
	want := []string{"any", "wildcard", "shell", "canonical"}
	if len(got) != len(want) {
		t.Fatalf("matched = %+v, want %v", got, want)
	}
	for i, hook := range got {
		if hook.ID != want[i] {
			t.Fatalf("matched[%d] = %q, want %q", i, hook.ID, want[i])
		}
	}

	// A tool matcher never matches a non-tool event where toolNames is nil.
	got = MatchingHooks([]Hook{{ID: "shell", Event: EventTurnStart, Enabled: true, Matcher: "shell"}}, EventTurnStart, nil)
	if len(got) != 0 {
		t.Fatalf("tool matcher matched non-tool event: %+v", got)
	}
}
