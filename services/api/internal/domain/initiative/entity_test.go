package initiativedom

import (
	"encoding/json"
	"testing"
)

func TestMetricProgress(t *testing.T) {
	ptr := func(f float64) *float64 { return &f }
	cases := []struct {
		name                      string
		baseline, target, current float64
		want                      *float64
	}{
		{"rising", 8, 15, 11.5, ptr(0.5)},
		{"falling", 10, 0, 5, ptr(0.5)},
		{"no range", 3, 3, 4, nil},
		{"range and distance overflow", -1e308, 1e308, 1e308, nil},
		{"ratio overflows", 0, 5e-324, 1, nil},
	}
	for _, c := range cases {
		m := Metric{Baseline: &c.baseline, Target: &c.target, Current: &c.current}
		got := m.Progress()
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: Progress() = %v, want %v", c.name, got, c.want)
		}
		if _, err := json.Marshal(got); err != nil {
			t.Errorf("%s: progress cannot be encoded: %v", c.name, err)
		}
	}
}
