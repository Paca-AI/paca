package automationdom

import (
	"fmt"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

// ParseCron parses a cron trigger's expression and returns its schedule and
// the zone its occurrences are expressed in.
//
// timezone is an IANA name. When set, the expression is evaluated in that
// zone; an expression that carries its own "CRON_TZ=" or "TZ=" prefix is
// rejected then, so the two can never disagree. When empty, behaviour is
// unchanged: robfig/cron's default, the server's local zone.
func ParseCron(expression, timezone string) (cron.Schedule, *time.Location, error) {
	expression = strings.TrimSpace(expression)
	loc := time.Local
	if timezone != "" {
		l, err := time.LoadLocation(timezone)
		if err != nil {
			return nil, nil, fmt.Errorf("unknown timezone %q", timezone)
		}
		if strings.HasPrefix(expression, "CRON_TZ=") || strings.HasPrefix(expression, "TZ=") {
			return nil, nil, fmt.Errorf("set the time zone in timezone, not inside the expression")
		}
		loc = l
	}
	schedule, err := cron.ParseStandard(expression)
	if err != nil {
		return nil, nil, err
	}
	if spec, ok := schedule.(*cron.SpecSchedule); ok {
		if timezone != "" {
			spec.Location = loc
		} else {
			loc = spec.Location // honours an inline CRON_TZ= prefix
		}
	}
	return schedule, loc, nil
}

// ScheduledTimezoneVar is the event var holding the IANA name of a cron
// trigger's zone ("Local" when the trigger sets none).
const ScheduledTimezoneVar = "scheduled_timezone"

// ScheduledEventVars are the {{event.*}} placeholders a cron-triggered run
// gets: the occurrence that fired, in the trigger's own time zone. They let a
// recurring automation give each run's work a distinct name, e.g.
// "Weekly report {{event.scheduled_date}}".
func ScheduledEventVars(occurrence time.Time, loc *time.Location) map[string]string {
	if loc == nil {
		loc = time.UTC
	}
	at := occurrence.In(loc)
	return map[string]string{
		"scheduled_at":      at.Format(time.RFC3339),
		"scheduled_date":    at.Format("2006-01-02"),
		"scheduled_time":    at.Format("15:04"),
		"scheduled_weekday": at.Weekday().String(),
		// The zone's name, so a later step can compute "today" where the
		// schedule lives (see the worker's dynamic "now" dates).
		ScheduledTimezoneVar: loc.String(),
	}
}
