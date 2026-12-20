package projectdom

import (
	"errors"
	"strings"
	"testing"
)

func TestValidatePagesSettings(t *testing.T) {
	tests := []struct {
		name     string
		settings map[string]any
		// wantErr is a substring of the error message; empty means valid.
		wantErr string
	}{
		{name: "nil settings", settings: nil},
		{name: "no pages key", settings: map[string]any{"start_page": "backlog"}},
		{name: "other keys are not validated", settings: map[string]any{"jev": "not an object", "pages": map[string]any{}}},
		{name: "empty pages object", settings: map[string]any{"pages": map[string]any{}}},
		{name: "empty hidden", settings: map[string]any{"pages": map[string]any{"hidden": []any{}}}},
		{name: "every page hidden", settings: map[string]any{"pages": map[string]any{"hidden": []any{"timeline", "backlog", "sprints", "docs", "files"}}}},
		{name: "string slice", settings: map[string]any{"pages": map[string]any{"hidden": []string{"docs"}}}},
		{name: "pages is null", settings: map[string]any{"pages": nil}, wantErr: "pages must be an object"},
		{name: "pages is an array", settings: map[string]any{"pages": []any{"timeline"}}, wantErr: "pages must be an object"},
		{name: "unknown key under pages", settings: map[string]any{"pages": map[string]any{"order": []any{}}}, wantErr: "pages.order is not a known key"},
		{name: "hidden is null", settings: map[string]any{"pages": map[string]any{"hidden": nil}}, wantErr: "pages.hidden must be an array"},
		{name: "hidden is a string", settings: map[string]any{"pages": map[string]any{"hidden": "timeline"}}, wantErr: "pages.hidden must be an array"},
		{name: "non-string item", settings: map[string]any{"pages": map[string]any{"hidden": []any{"timeline", 3.0}}}, wantErr: "pages.hidden[1] must be a string"},
		{name: "unknown page", settings: map[string]any{"pages": map[string]any{"hidden": []any{"board"}}}, wantErr: `pages.hidden[0] "board" is not a page ID`},
		{name: "page IDs are case-sensitive", settings: map[string]any{"pages": map[string]any{"hidden": []any{"Timeline"}}}, wantErr: `"Timeline" is not a page ID`},
		{name: "duplicate page", settings: map[string]any{"pages": map[string]any{"hidden": []any{"docs", "files", "docs"}}}, wantErr: `pages.hidden[2] "docs" is listed more than once`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePagesSettings(tt.settings)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				return
			}
			if !errors.Is(err, ErrSettingsInvalid) {
				t.Fatalf("expected ErrSettingsInvalid, got %v", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tt.wantErr)
			}
		})
	}
}
