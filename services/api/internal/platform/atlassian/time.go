package atlassian

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

// Time is a time as Jira writes it. Jira uses several layouts: issue fields
// have "2006-01-02T15:04:05.000-0700", which encoding/json does not read,
// sprints use RFC 3339, and due dates are dates alone. The zero Time means
// the field was empty.
type Time struct {
	time.Time
}

var timeLayouts = []string{
	"2006-01-02T15:04:05.000-0700",
	time.RFC3339Nano,
	"2006-01-02T15:04:05-0700",
	time.DateOnly,
}

// UnmarshalJSON reads any of Jira's layouts, and null or "" as the zero Time.
func (t *Time) UnmarshalJSON(data []byte) error {
	if bytes.Equal(data, []byte("null")) {
		*t = Time{}
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("atlassian: time: %w", err)
	}
	if s == "" {
		*t = Time{}
		return nil
	}
	for _, layout := range timeLayouts {
		if parsed, err := time.Parse(layout, s); err == nil {
			*t = Time{parsed}
			return nil
		}
	}
	return fmt.Errorf("atlassian: unrecognized time %q", s)
}
