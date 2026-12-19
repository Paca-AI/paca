package postgres

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"testing"

	"github.com/google/uuid"

	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// cellNumbers renders cells as "column/lane" → the task numbers in order.
func cellNumbers(cells []taskdom.ViewCell) map[string][]int {
	out := map[string][]int{}
	for _, c := range cells {
		for _, tk := range c.Tasks {
			key := c.Column + "/" + c.Swimlane
			out[key] = append(out[key], int(tk.TaskNumber))
		}
	}
	return out
}

func (f *groupFx) view(q taskdom.ViewQuery) []taskdom.ViewCell {
	f.t.Helper()
	cells, err := f.repo.ListTaskView(context.Background(), f.p, q)
	if err != nil {
		f.t.Fatal(err)
	}
	return cells
}

// Every dimension places a task where the single-group listing finds it.
func TestTaskViewColumnsAgreeWithGroupFilter(t *testing.T) {
	f := newGroupFx(t)
	dims := []taskdom.ViewDimension{
		{By: "status"}, {By: "sprint"}, {By: "type"}, {By: "reporter"}, {By: "assignee"},
		{By: "importance"}, {By: "tags"},
		{By: "size", FieldType: "select"}, {By: "labels", FieldType: "multi_select"},
		{By: "done", FieldType: "boolean"}, {By: "pts", FieldType: "number"},
	}
	for _, d := range dims {
		cells := f.view(taskdom.ViewQuery{Column: d, Limit: 50})
		if len(cells) == 0 {
			t.Fatalf("%s: no cells", d.By)
		}
		placed := map[int]bool{}
		for _, c := range cells {
			got := []int{}
			for _, tk := range c.Tasks {
				got = append(got, int(tk.TaskNumber))
				placed[int(tk.TaskNumber)] = true
			}
			sort.Ints(got)
			want := f.numbers(&taskdom.TaskGroup{By: d.By, Key: c.Column, FieldType: d.FieldType}, nil)
			if !reflect.DeepEqual(got, want) || int(c.Total) != len(want) {
				t.Errorf("%s=%s: cell holds %v (total %d), the group lists %v", d.By, c.Column, got, c.Total, want)
			}
		}
		if len(placed) != 4 {
			t.Errorf("%s: placed %d of 4 tasks", d.By, len(placed))
		}
	}
}

// A task is in one lane, the one TaskFilter.Lane selects, and each cell is
// limited, counted and paged on its own.
func TestTaskViewSwimlanes(t *testing.T) {
	f := newGroupFx(t)
	for _, lane := range []taskdom.ViewDimension{{By: "tags"}, {By: "assignee"}, {By: "labels", FieldType: "multi_select"}} {
		seen := 0
		for _, c := range f.view(taskdom.ViewQuery{Column: taskdom.ViewDimension{By: "sprint"}, Swimlane: &lane, Limit: 50}) {
			seen += len(c.Tasks)
			filter := taskdom.TaskFilter{Lane: &taskdom.TaskGroup{By: lane.By, Key: c.Swimlane, FieldType: lane.FieldType}}
			n, err := f.repo.CountTasks(context.Background(), f.p, filter)
			if err != nil || int(n) != len(c.Tasks) {
				t.Errorf("%s lane %s: %d tasks, filter counts %d, %v", lane.By, c.Swimlane, len(c.Tasks), n, err)
			}
		}
		if seen != 4 {
			t.Errorf("%s: %d placements, want each task once", lane.By, seen)
		}
	}

	q := taskdom.ViewQuery{
		Column:   taskdom.ViewDimension{By: "sprint"},
		Swimlane: &taskdom.ViewDimension{By: "reporter"},
		Limit:    1,
		SumField: "pts",
	}
	cells := f.view(q)
	want := map[string][]int{"__backlog/__none": {1}, fmt.Sprintf("__backlog/%s", f.m1): {2}}
	if got := cellNumbers(cells); !reflect.DeepEqual(got, want) {
		t.Fatalf("limit 1: got %v, want %v", got, want)
	}
	for _, c := range cells {
		if c.Swimlane == "__none" && (c.Total != 3 || c.FieldSum != 10) {
			t.Errorf("total %d sum %v, want 3 and 10", c.Total, c.FieldSum)
		}
	}

	// The next page of one cell, from the cursor of its last task.
	cursor := taskdom.EncodeTaskCursor(cells[0].Tasks[0], q.Sort)
	for _, c := range cells {
		if c.Swimlane == "__none" {
			cursor = taskdom.EncodeTaskCursor(c.Tasks[0], q.Sort)
		}
	}
	rest, _, err := f.repo.ListTasks(context.Background(), f.p, taskdom.TaskFilter{
		Group:       &taskdom.TaskGroup{By: "sprint", Key: "__backlog"},
		Lane:        &taskdom.TaskGroup{By: "reporter", Key: "__none"},
		CursorAfter: &cursor,
	}, 50, q.Sort)
	if err != nil || len(rest) != 2 || rest[0].TaskNumber != 3 || rest[1].TaskNumber != 4 {
		t.Fatalf("next page = %v, %v", rest, err)
	}

	q.CellLimits = map[taskdom.ViewCellKey]int{{Column: "__backlog", Swimlane: "__none"}: 2}
	if got := cellNumbers(f.view(q))["__backlog/__none"]; !reflect.DeepEqual(got, []int{1, 3}) {
		t.Errorf("cell limit: got %v", got)
	}
}

func TestTaskViewSortPositionsScopeAndColumnKeys(t *testing.T) {
	f := newGroupFx(t)
	status := taskdom.ViewDimension{By: "status"}

	got := cellNumbers(f.view(taskdom.ViewQuery{Column: status, Limit: 50, Sort: taskdom.TaskSort{By: "importance"}}))
	if !reflect.DeepEqual(got["__none/__all"], []int{4, 1}) {
		t.Errorf("by importance: %v", got)
	}

	// An unknown view has no positions: the order is the creation order.
	viewID := uuid.New()
	got = cellNumbers(f.view(taskdom.ViewQuery{Column: status, Limit: 50, Sort: taskdom.TaskSort{By: "view_position", ViewID: &viewID}}))
	if !reflect.DeepEqual(got["__none/__all"], []int{1, 4}) {
		t.Errorf("by position: %v", got)
	}

	got = cellNumbers(f.view(taskdom.ViewQuery{Column: status, Limit: 50, ColumnKeys: []string{"__none"}}))
	if len(got) != 1 {
		t.Errorf("column keys: %v", got)
	}

	// Scope with no grant lists nothing.
	cells, err := f.repo.ListTaskView(f.ctx("tasks:read", "task"), f.p, taskdom.ViewQuery{Column: status, Limit: 50})
	if err != nil || len(cells) != 0 {
		t.Errorf("no grant: %v, %v", cells, err)
	}
}
