package iam

import (
	"context"
	"testing"
)

// AuthorizeBulk must answer as Authorize / AuthorizeChange do for each
// resource on its own.
func TestAuthorizeBulk_MatchesSingleChecks(t *testing.T) {
	denyWhere := func(key, value string) Statement {
		return Statement{
			Effect: EffectDeny, Actions: []string{"tasks:write"}, Resources: []string{"project/*"},
			Conditions: Conditions{"StringEquals": {key: ValueList{value}}},
		}
	}
	loader := &fakeLoader{
		kind: "task",
		data: map[string]map[string][]string{
			"open":   {"task.status_id": {"s1"}, "task.assignee_id": {"u2"}},
			"locked": {"task.status_id": {"locked"}},
		},
		projects: map[string]string{"open": "p1", "locked": "p1", "other": "p2"},
	}
	allowAll := allow("tasks:write", "project/*", nil)
	cases := map[string]struct {
		statements []Statement
		change     BulkChange
	}{
		"no conditions":               {[]Statement{allowAll}, BulkChange{}},
		"denied by current state":     {[]Statement{allowAll, denyWhere("task.status_id", "locked")}, BulkChange{}},
		"denied by new state":         {[]Statement{allowAll, denyWhere("task.status_id", "locked")}, BulkChange{Set: map[string][]string{"task.status_id": {"locked"}}}},
		"denied by added assignee":    {[]Statement{allowAll, denyWhere("task.assignee_id", "u3")}, BulkChange{Append: map[string][]string{"task.assignee_id": {"u3"}}}},
		"allowed with added assignee": {[]Statement{allowAll, denyWhere("task.assignee_id", "u9")}, BulkChange{Append: map[string][]string{"task.assignee_id": {"u3"}}}},
	}
	for name, c := range cases {
		a, st := newTestAuthorizer([]Grant{{RoleID: "r", Policy: pol(c.statements...)}}, loader)
		for _, ids := range [][]string{{"open"}, {"locked"}, {"open", "locked"}, {"open", "other"}} {
			want := true
			for _, id := range ids {
				resource := "project/p1/task/" + id
				over := c.change.Set
				if added := c.change.Append["task.assignee_id"]; added != nil {
					over = map[string][]string{"task.assignee_id": append(append([]string{}, loader.data[id]["task.assignee_id"]...), added...)}
				}
				res, err := a.Authorize(context.Background(), u1, "tasks:write", resource)
				if len(over) > 0 {
					res, err = a.AuthorizeChange(context.Background(), u1, "tasks:write", resource, over)
				}
				if err != nil {
					t.Fatal(err)
				}
				// A missing resource is refused once the gate has to load it.
				if c.change.Append != nil && loader.projects[id] != "p1" {
					res.Allowed = false
				}
				want = want && res.Allowed
			}
			st.calls = 0
			got, err := a.AuthorizeBulk(context.Background(), u1, "tasks:write", "p1", "task", ids, c.change)
			if err != nil {
				t.Fatal(err)
			}
			if got.Allowed != want {
				t.Errorf("%s %v: AuthorizeBulk = %v, want %v", name, ids, got.Allowed, want)
			}
			if st.calls != 1 {
				t.Errorf("%s %v: grants read %d times, want 1", name, ids, st.calls)
			}
		}
	}
}
