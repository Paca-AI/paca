package taskdom

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDecodeTaskCursorSortValues(t *testing.T) {
	// Zero importance, an empty title and NULL optional fields are valid.
	task := &Task{ID: uuid.New(), CreatedAt: time.Date(2026, 12, 27, 20, 19, 39, 0, time.UTC)}
	for _, sort := range []TaskSort{
		{By: "importance"}, {By: "title"}, {By: "view_position"},
		{By: "story_points"}, {By: "start_date"}, {By: "due_date"},
		{By: "estimate", CFType: "number"}, {By: "milestone", CFType: "date"}, {By: "category", CFType: "select"},
	} {
		cursor, err := DecodeTaskCursor(EncodeTaskCursor(task, sort))
		if err != nil || cursor.SortBy != sort.By || cursor.ID != task.ID.String() || !cursor.CreatedAt.Equal(task.CreatedAt) {
			t.Errorf("round trip %s: got %+v, %v", sort.By, cursor, err)
		}
	}
}

func TestDecodeTaskCursor(t *testing.T) {
	// Older cursors have no sort key.
	const key = `"ca":"2026-12-27T20:19:39.123456Z","id":"550e8400-e29b-41d4-a716-446655440000"`
	encode := base64.URLEncoding.EncodeToString
	token := encode([]byte(`{` + key + `}`))
	if cursor, err := DecodeTaskCursor(token); err != nil || cursor.SortBy != "" {
		t.Fatalf("decode old cursor: got %+v, %v", cursor, err)
	}

	for name, raw := range map[string]string{
		"missing padding":    strings.TrimRight(token, "="),
		"invalid JSON":       encode([]byte(`{"ca":`)),
		"invalid ID":         encode([]byte(`{"ca":"2026-12-27T20:19:39Z","id":"invalid"}`)),
		"missing timestamp":  encode([]byte(`{"id":"550e8400-e29b-41d4-a716-446655440000"}`)),
		"missing importance": encode([]byte(`{` + key + `,"sb":"importance"}`)),
		"missing title":      encode([]byte(`{` + key + `,"sb":"title"}`)),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeTaskCursor(raw); !errors.Is(err, ErrInvalidCursor) {
				t.Fatalf("expected ErrInvalidCursor, got %v", err)
			}
		})
	}
}
