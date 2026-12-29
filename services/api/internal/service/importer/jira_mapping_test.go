package importsvc

import (
	"encoding/json"
	"testing"

	importdom "github.com/Paca-AI/api/internal/domain/importer"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/atlassian"
)

func TestIssueNumber(t *testing.T) {
	for key, want := range map[string]int64{"OPS-12": 12, "MY_TEAM-7": 7, "OPS": 0, "OPS-x": 0, "OPS-": 0} {
		if got := issueNumber(key); got != want {
			t.Errorf("issueNumber(%q) = %d, want %d", key, got, want)
		}
	}
}

func TestPrefixFromKey(t *testing.T) {
	for key, want := range map[string]string{"OPS": "OPS", "MY_TEAM": "MYTEAM", "ABCDEFGHIJKL": "ABCDEFGHIJ", "___": "PROJ"} {
		if got := prefixFromKey(key); got != want {
			t.Errorf("prefixFromKey(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestStatusCategory(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		want      taskdom.StatusCategory
	}{
		{"To Do", "new", taskdom.StatusCategoryTodo},
		{"Product Backlog", "new", taskdom.StatusCategoryBacklog},
		{"In Review", "indeterminate", taskdom.StatusCategoryInProgress},
		{"Closed", "done", taskdom.StatusCategoryDone},
		{"Odd", "", taskdom.StatusCategoryTodo},
	} {
		if got := statusCategory(atlassian.Status{Name: tc.name, StatusCategory: atlassian.StatusCategory{Key: tc.key}}); got != tc.want {
			t.Errorf("%s/%s = %s, want %s", tc.name, tc.key, got, tc.want)
		}
	}
}

func TestImportanceByPriority(t *testing.T) {
	got := importanceByPriority([]atlassian.Priority{
		{ID: "1", Name: "Blocker"}, {ID: "2", Name: "P1"}, {ID: "3", Name: "P2"}, {ID: "4", Name: "Medium"},
		{ID: "5", Name: "P4"}, {ID: "6", Name: "P5"}, {ID: "7", Name: "Trivial"}, {ID: "8", Name: "P9"},
	})
	// Eight priorities in four bands, two each; Jira's own names keep theirs.
	want := map[string]int{"1": 150, "2": 150, "3": 75, "4": 35, "5": 35, "6": 35, "7": 10, "8": 10}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("priority %s = %d, want %d", id, got[id], w)
		}
	}
}

func TestLinkType(t *testing.T) {
	for name, want := range map[string]struct {
		typ  taskdom.LinkType
		same bool
	}{
		"Blocks": {taskdom.LinkTypeBlocks, true}, "Duplicate": {taskdom.LinkTypeDuplicates, true},
		"Relates": {taskdom.LinkTypeRelatesTo, true}, "Cloners": {taskdom.LinkTypeRelatesTo, false},
	} {
		typ, same := linkType(atlassian.LinkType{Name: name})
		if typ != want.typ || same != want.same {
			t.Errorf("%s = %s %v", name, typ, same)
		}
	}
}

func TestCurrentSprint(t *testing.T) {
	parse := func(s string) []atlassian.Sprint {
		sp, err := atlassian.ParseSprints(json.RawMessage(s))
		if err != nil {
			t.Fatal(err)
		}
		return sp
	}
	for raw, want := range map[string]int64{
		`[{"id":1,"state":"closed"},{"id":2,"state":"active"},{"id":3,"state":"future"}]`:                                                                                                                                          2,
		`[{"id":3,"state":"future","startDate":"2025-03-01T00:00:00Z"},{"id":4,"state":"future","startDate":"2025-02-01T00:00:00Z"},{"id":1,"state":"closed"}]`:                                                                    4,
		`[{"id":1,"state":"closed","endDate":"2025-01-01T00:00:00Z"},{"id":2,"state":"closed","endDate":"2025-02-01T00:00:00Z","completeDate":"2025-01-20T00:00:00Z"},{"id":5,"state":"closed","endDate":"2025-01-10T00:00:00Z"}]`: 2,
	} {
		if got := currentSprint(parse(raw)); got == nil || got.ID != want {
			t.Errorf("%s = %+v, want sprint %d", raw, got, want)
		}
	}
	if currentSprint(nil) != nil {
		t.Error("a sprint out of nothing")
	}
}

func TestStoryPoints(t *testing.T) {
	raw := map[string]json.RawMessage{"a": json.RawMessage(`null`), "b": json.RawMessage(`2.5`), "c": json.RawMessage(`-1`)}
	if p, rounded := storyPoints(raw, []string{"a", "c", "b"}); p == nil || *p != 3 || !rounded {
		t.Errorf("points = %v, rounded %v, want 3, rounded", p, rounded)
	}
	if p, _ := storyPoints(raw, []string{"a", "missing"}); p != nil {
		t.Errorf("points = %v, want none", *p)
	}
	if p, rounded := storyPoints(map[string]json.RawMessage{"a": json.RawMessage(`5.0`)}, []string{"a"}); p == nil || *p != 5 || rounded {
		t.Errorf("points = %v, rounded %v, want 5, not rounded", p, rounded)
	}
}

func TestNotes(t *testing.T) {
	n := newNotes([]importdom.Note{{Code: importdom.NoteLinkOutside, Detail: "Blocks", Count: 2}})
	n.add(importdom.NoteLinkOutside, "Blocks", 1)
	n.add(importdom.NoteRestrictedComment, "", 0)
	n.add(importdom.NoteRestrictedComment, "", 3)
	n.drop(importdom.NoteLinkOutside)
	n.add(importdom.NoteLinkOutside, "Relates", 1)
	got := n.list()
	if len(got) != 2 || got[0] != (importdom.Note{Code: importdom.NoteRestrictedComment, Count: 3}) ||
		got[1] != (importdom.Note{Code: importdom.NoteLinkOutside, Detail: "Relates", Count: 1}) {
		t.Errorf("notes = %+v", got)
	}
}
