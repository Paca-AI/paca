package worker

import (
	"testing"
	"time"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
)

func TestDynamicNow_CountsFromTheCronTriggersCalendarDay(t *testing.T) {
	// 21:30 UTC on the 5th is 01:30 on the 6th in Tbilisi (UTC+4).
	now := time.Date(2026, 12, 5, 21, 30, 0, 0, time.UTC)
	key := "event." + automationdom.ScheduledTimezoneVar

	got := dynamicNow(now, map[string]string{key: "Asia/Tbilisi"})
	if want := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("in Tbilisi today = %s, want %s", got, want)
	}
	three := 3
	if due := shiftDays(got, &three); due.Format("2006-01-02") != "2026-12-09" {
		t.Fatalf("now + 3 days = %s, want 2026-12-09", due.Format("2006-01-02"))
	}

	// West of UTC the local day can be the previous one.
	early := time.Date(2026, 12, 5, 2, 0, 0, 0, time.UTC)
	if got := dynamicNow(early, map[string]string{key: "America/New_York"}); got.Format("2006-01-02") != "2026-12-04" {
		t.Fatalf("in New York today = %s, want 2026-12-04", got.Format("2006-01-02"))
	}

	// No cron zone, the server default, or a name that does not load: unchanged.
	for name, vars := range map[string]map[string]string{
		"no event vars":  nil,
		"server default": {key: "Local"},
		"unknown zone":   {key: "Mars/Olympus"},
	} {
		if got := dynamicNow(now, vars); !got.Equal(now) {
			t.Errorf("%s: now changed to %s", name, got)
		}
	}
}
