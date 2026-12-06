package automationdom

import (
	"testing"
	"time"
)

func TestParseCron_EvaluatesInTheConfiguredZone(t *testing.T) {
	// Monday 10:00 in Tbilisi (UTC+4, no daylight saving) is 06:00 UTC.
	schedule, loc, err := ParseCron("0 10 * * 1", "Asia/Tbilisi")
	if err != nil {
		t.Fatal(err)
	}
	if loc.String() != "Asia/Tbilisi" {
		t.Fatalf("location = %s", loc)
	}
	from := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC) // a Saturday
	got := schedule.Next(from).UTC()
	want := time.Date(2026, 12, 7, 6, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("next = %s, want %s", got, want)
	}
}

func TestParseCron_FollowsDaylightSaving(t *testing.T) {
	// 09:00 in Berlin is 08:00 UTC in winter and 07:00 UTC in summer.
	schedule, _, err := ParseCron("0 9 * * *", "Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	winter := schedule.Next(time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)).UTC()
	summer := schedule.Next(time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC)).UTC()
	if winter.Hour() != 8 || summer.Hour() != 7 {
		t.Fatalf("winter %s, summer %s", winter, summer)
	}
}

func TestParseCron_WithoutZoneKeepsTheDefaultAndInlinePrefix(t *testing.T) {
	if _, loc, err := ParseCron("*/5 * * * *", ""); err != nil || loc != time.Local {
		t.Fatalf("plain expression: loc %v, err %v", loc, err)
	}
	schedule, loc, err := ParseCron("CRON_TZ=Asia/Tokyo 0 9 * * *", "")
	if err != nil || loc.String() != "Asia/Tokyo" {
		t.Fatalf("inline prefix: loc %v, err %v", loc, err)
	}
	if got := schedule.Next(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)).UTC().Hour(); got != 0 {
		t.Fatalf("09:00 Tokyo should be 00:00 UTC, got hour %d", got)
	}
}

func TestParseCron_Rejects(t *testing.T) {
	for name, tc := range map[string][2]string{
		"unknown zone":             {"0 10 * * 1", "Mars/Olympus"},
		"zone given twice":         {"CRON_TZ=UTC 0 10 * * 1", "Asia/Tbilisi"},
		"bad expression":           {"not a cron", "Asia/Tbilisi"},
		"bad expression, no zone":  {"61 * * * *", ""},
		"six fields are not valid": {"0 0 10 * * 1", ""},
	} {
		if _, _, err := ParseCron(tc[0], tc[1]); err == nil {
			t.Errorf("%s: expected an error for %q in %q", name, tc[0], tc[1])
		}
	}
}

func TestScheduledEventVars_AreInTheTriggersZone(t *testing.T) {
	tbilisi, err := time.LoadLocation("Asia/Tbilisi")
	if err != nil {
		t.Fatal(err)
	}
	// Sunday 21:30 UTC is already Monday 01:30 in Tbilisi.
	occurrence := time.Date(2026, 12, 6, 21, 30, 0, 0, time.UTC)
	vars := ScheduledEventVars(occurrence, tbilisi)
	want := map[string]string{
		"scheduled_at":       "2026-12-07T01:30:00+04:00",
		"scheduled_date":     "2026-12-07",
		"scheduled_time":     "01:30",
		"scheduled_weekday":  "Monday",
		"scheduled_timezone": "Asia/Tbilisi",
	}
	for k, v := range want {
		if vars[k] != v {
			t.Errorf("%s = %q, want %q", k, vars[k], v)
		}
	}
	if utc := ScheduledEventVars(occurrence, nil); utc["scheduled_date"] != "2026-12-06" {
		t.Errorf("nil location should mean UTC, got %q", utc["scheduled_date"])
	}
}
