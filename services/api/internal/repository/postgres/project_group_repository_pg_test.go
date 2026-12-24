package postgres

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/bootstrap/defaultroles"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/migrations"
)

type projectGroupFx struct {
	*iamFx
	groups   *ProjectGroupRepository
	projects *ProjectRepository
}

func newProjectGroupFx(t *testing.T) *projectGroupFx {
	t.Helper()
	db := newIAMPGTestDB(t)
	return &projectGroupFx{iamFx: newIAMFx(t, db), groups: NewProjectGroupRepository(db), projects: NewProjectRepository(db)}
}

func (f *projectGroupFx) group(name string) uuid.UUID {
	f.t.Helper()
	g := &projectgroupdom.Group{ID: uuid.New(), Name: name, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := f.groups.Create(f.t.Context(), g); err != nil {
		f.t.Fatal(err)
	}
	return g.ID
}

func (f *projectGroupFx) projectIn(name string, group *uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	if err := f.projects.Create(f.t.Context(), &projectdom.Project{ID: id, Name: name, CreatedAt: time.Now(), ProjectGroupID: group}, projectdom.ProjectSetup{}); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *projectGroupFx) groupOf(project uuid.UUID) *uuid.UUID {
	f.t.Helper()
	p, err := f.projects.FindByID(f.t.Context(), project)
	if err != nil {
		f.t.Fatal(err)
	}
	return p.ProjectGroupID
}

// Every page continues where the one before ended, also between projects and
// groups of the same name, and in the order GET /project-groups has.
func TestProjectListByGroup_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	member := f.user(false)

	// Two groups named alike apart from case, and one that sorts first.
	beta, betaToo, alpha := f.group("Beta"), f.group("beta"), f.group("alpha")
	for i := range 60 {
		group := []*uuid.UUID{&beta, &betaToo, &alpha, nil}[i%4]
		// Project names are unique apart from case.
		id := f.projectIn(fmt.Sprintf("%s %02d", []string{"site", "Site"}[i%2], i/2), group)
		if i%3 == 0 {
			f.member(id, member, false)
		}
	}
	f.member(f.projectIn("left", &alpha), member, true)
	gone := f.projectIn("gone", &alpha)
	f.member(gone, member, false)
	pgExec(t, f.db, `UPDATE projects SET deleted_at = NOW() WHERE id = $1`, gone)

	groups, err := f.groups.List(iam.WithScope(t.Context(), "project_group", iam.True()), projectgroupdom.Viewer{AllProjects: true})
	if err != nil {
		t.Fatal(err)
	}
	groupOrder := make([]uuid.UUID, len(groups))
	for i, g := range groups {
		groupOrder[i] = g.ID
	}
	if len(groups) != 3 || groups[0].ID != alpha {
		t.Fatalf("groups = %+v", groups)
	}

	for _, tc := range []struct {
		name      string
		accountID *uuid.UUID
		total     int64
	}{{"everyone's", nil, 61}, {"a member's", &member, 20}} {
		t.Run(tc.name, func(t *testing.T) {
			all, total, err := f.projects.ListByGroup(t.Context(), tc.accountID, 0, 100)
			if err != nil || total != tc.total || int64(len(all)) != tc.total {
				t.Fatalf("%d of %d, %v; want %d", len(all), total, err, tc.total)
			}
			var paged []uuid.UUID
			for offset := 0; offset < len(all); offset += 7 {
				page, _, err := f.projects.ListByGroup(t.Context(), tc.accountID, offset, 7)
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range page {
					paged = append(paged, p.ID)
				}
			}
			rank := func(p *projectdom.Project) int {
				if p.ProjectGroupID == nil {
					return len(groupOrder)
				}
				return slices.Index(groupOrder, *p.ProjectGroupID)
			}
			for i, p := range all {
				if paged[i] != p.ID {
					t.Fatalf("the pages differ from the whole list at %d", i)
				}
				if i > 0 && rank(all[i-1]) > rank(p) {
					t.Errorf("%q comes after a project of a later group", p.Name)
				}
			}
			if first := all[0].Name; tc.accountID == nil && first != "left" {
				t.Errorf("first project = %q, want the first by name of the first group", first)
			}
		})
	}
}

// A viewer sees the groups of the projects they see, and those the scope
// covers. The count is of the projects they see.
func TestProjectGroupVisibility_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	member, stranger := f.user(false), f.user(false)
	shared, private, empty, dead := f.group("shared"), f.group("private"), f.group("empty"), f.group("dead")
	f.member(f.projectIn("a", &shared), member, false)
	f.projectIn("b", &shared)
	f.member(f.projectIn("c", &private), member, true)
	gone := f.projectIn("d", &dead)
	f.member(gone, member, false)
	pgExec(t, f.db, `UPDATE projects SET deleted_at = NOW() WHERE id = $1`, gone)

	onlyEmpty := &iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: iam.ValueList{empty.String()}}
	for _, tc := range []struct {
		name   string
		viewer projectgroupdom.Viewer
		scope  *iam.Node
		want   map[uuid.UUID]int
	}{
		{"a member", projectgroupdom.Viewer{AccountID: member}, iam.False(), map[uuid.UUID]int{shared: 1}},
		{"a stranger", projectgroupdom.Viewer{AccountID: stranger}, iam.False(), map[uuid.UUID]int{}},
		{"a stranger with one group", projectgroupdom.Viewer{AccountID: stranger}, onlyEmpty, map[uuid.UUID]int{empty: 0}},
		{"a member with one group", projectgroupdom.Viewer{AccountID: member}, onlyEmpty, map[uuid.UUID]int{shared: 1, empty: 0}},
		{"a reader of all projects", projectgroupdom.Viewer{AccountID: stranger, AllProjects: true}, iam.False(), map[uuid.UUID]int{shared: 2, private: 1}},
		{"a manager who sees no project", projectgroupdom.Viewer{AccountID: stranger}, iam.True(), map[uuid.UUID]int{shared: 0, private: 0, empty: 0, dead: 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := iam.WithScope(t.Context(), "project_group", tc.scope)
			groups, err := f.groups.List(ctx, tc.viewer)
			if err != nil {
				t.Fatal(err)
			}
			got := map[uuid.UUID]int{}
			for _, g := range groups {
				got[g.ID] = g.ProjectCount
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("groups = %v, want %v", got, tc.want)
			}
			for _, id := range []uuid.UUID{shared, private, empty, dead} {
				_, visible := tc.want[id]
				if _, err := f.groups.Find(ctx, tc.viewer, id); (err == nil) != visible || (!visible && !errors.Is(err, projectgroupdom.ErrNotFound)) {
					t.Errorf("find: %v, visible %v", err, visible)
				}
			}
		})
	}
}

func TestProjectGroupDelete_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	group, other := f.group("g"), f.group("other")
	in, elsewhere := f.projectIn("in", &group), f.projectIn("elsewhere", &other)
	gone := f.projectIn("gone", &group)
	pgExec(t, f.db, `UPDATE projects SET deleted_at = NOW() WHERE id = $1`, gone)

	projects, err := f.groups.Delete(t.Context(), group)
	if err != nil || !slices.Equal(projects, []projectgroupdom.Project{{ID: in, Name: "in"}}) {
		t.Fatalf("delete: %v, %v", projects, err)
	}
	if f.groupOf(in) != nil || *f.groupOf(elsewhere) != other {
		t.Error("wrong projects lost their group")
	}
	if _, err := f.groups.Delete(t.Context(), group); !errors.Is(err, projectgroupdom.ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
	if err := f.groups.Rename(t.Context(), group, "x"); !errors.Is(err, projectgroupdom.ErrNotFound) {
		t.Errorf("renamed after the delete: %v", err)
	}
}

func TestProjectMoveToGroup_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	a, b, unknown := f.group("a"), f.group("b"), uuid.New()
	project := f.projectIn("p", nil)
	for _, tc := range []struct {
		name  string
		to    *uuid.UUID
		moved bool
		err   error
		want  *uuid.UUID
	}{
		{"nothing to take out", nil, false, nil, nil},
		{"into a group", &a, true, nil, &a},
		{"into the same group", &a, false, nil, &a},
		{"into another group", &b, true, nil, &b},
		{"into an unknown group", &unknown, false, projectgroupdom.ErrNotFound, &b},
		{"out", nil, true, nil, nil},
	} {
		moved, err := f.projects.MoveToGroup(t.Context(), project, tc.to)
		if moved != tc.moved || !errors.Is(err, tc.err) {
			t.Errorf("%s: moved %v, %v", tc.name, moved, err)
		}
		if got := f.groupOf(project); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: in %v, want %v", tc.name, got, tc.want)
		}
	}

	// A project read before the move and written after it keeps the new group.
	stale, err := f.projects.FindByID(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.projects.MoveToGroup(t.Context(), project, &a); err != nil {
		t.Fatal(err)
	}
	stale.Name = "renamed"
	if err := f.projects.Update(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	if got := f.groupOf(project); got == nil || *got != a {
		t.Errorf("an edit undid the move: %v", got)
	}

	pgExec(t, f.db, `UPDATE projects SET deleted_at = NOW() WHERE id = $1`, project)
	if moved, err := f.projects.MoveToGroup(t.Context(), project, &b); moved || err != nil {
		t.Errorf("a deleted project: moved %v, %v", moved, err)
	}
	err = f.projects.Create(t.Context(), &projectdom.Project{ID: uuid.New(), Name: "new", CreatedAt: time.Now(), ProjectGroupID: &unknown}, projectdom.ProjectSetup{})
	if !errors.Is(err, projectgroupdom.ErrNotFound) {
		t.Errorf("created in an unknown group: %v", err)
	}
}

// Moves, renames and deletes of groups at the same time neither lose a change
// nor wait for each other in a circle.
func TestProjectGroupConcurrency_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	a, b := f.group("a"), f.group("b")
	projects := make([]uuid.UUID, 6)
	for i := range projects {
		projects[i] = f.projectIn(fmt.Sprintf("p%d", i), &a)
	}

	errs := make(chan error)
	run := func(times int, do func(int) error) {
		go func() {
			var err error
			for i := range times {
				err = errors.Join(err, do(i))
			}
			errs <- err
		}()
	}
	for i, project := range projects {
		run(10, func(n int) error {
			_, err := f.projects.MoveToGroup(t.Context(), project, []*uuid.UUID{&a, &b, nil}[(i+n)%3])
			return err
		})
		run(10, func(n int) error {
			_, err := f.db.ExecContext(t.Context(), `UPDATE projects SET description = $2 WHERE id = $1`, project, fmt.Sprint(n))
			return err
		})
	}
	run(20, func(n int) error { return f.groups.Rename(t.Context(), a, fmt.Sprintf("a%d", n)) })
	run(20, func(n int) error { return f.groups.Rename(t.Context(), b, fmt.Sprintf("b%d", n)) })
	run(20, func(n int) error {
		g := &projectgroupdom.Group{ID: uuid.New(), Name: "short-lived", CreatedAt: time.Now(), UpdatedAt: time.Now()}
		if err := f.groups.Create(t.Context(), g); err != nil {
			return err
		}
		_, err := f.groups.Delete(t.Context(), g.ID)
		return err
	})
	for range 2*len(projects) + 3 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	for i, project := range projects {
		if got, want := f.groupOf(project), []*uuid.UUID{&a, &b, nil}[(i+9)%3]; !reflect.DeepEqual(got, want) {
			t.Errorf("project %d is in %v, want %v", i, got, want)
		}
	}
	groups, err := f.groups.List(iam.WithScope(t.Context(), "project_group", iam.True()), projectgroupdom.Viewer{})
	if err != nil || len(groups) != 2 || groups[0].Name != "a19" || groups[1].Name != "b19" {
		t.Errorf("groups = %+v, %v", groups, err)
	}
}

// A group is deleted while a project moves through it. Whoever comes first,
// neither side fails, and a project that lost its group to the delete is one the
// delete reports.
func TestProjectGroupDeleteDuringMoves_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	next := f.group("next")
	for name, moves := range map[string][]string{
		"in":                  {"in"},
		"in and on":           {"in", "on"},
		"in, on and back":     {"in", "on", "in", "on", "in"},
		"in, out and back in": {"in", "out", "in"},
	} {
		t.Run(name, func(t *testing.T) {
			project := f.projectIn(name, nil)
			for round := range 40 {
				group := f.group("short-lived")
				to := map[string]*uuid.UUID{"in": &group, "on": &next, "out": nil}
				start := make(chan struct{})
				type result struct {
					projects []projectgroupdom.Project
					err      error
				}
				deleted := make(chan result, 1)
				go func() {
					<-start
					projects, err := f.groups.Delete(t.Context(), group)
					deleted <- result{projects, err}
				}()
				close(start)
				inGroup := false
				for _, move := range moves {
					_, err := f.projects.MoveToGroup(t.Context(), project, to[move])
					if err != nil && (move != "in" || !errors.Is(err, projectgroupdom.ErrNotFound)) {
						t.Errorf("round %d: move %s: %v", round, move, err)
					}
					if err == nil {
						inGroup = move == "in"
					}
				}
				r := <-deleted
				if r.err != nil {
					t.Fatalf("round %d: delete: %v", round, r.err)
				}
				reported := slices.ContainsFunc(r.projects, func(p projectgroupdom.Project) bool { return p.ID == project })
				if inGroup && !reported {
					t.Errorf("round %d: the project lost its group and the delete did not say so", round)
				}
				if got := f.groupOf(project); got != nil && *got == group {
					t.Fatalf("round %d: still in the deleted group", round)
				}
				if _, err := f.projects.MoveToGroup(t.Context(), project, nil); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// An ADMIN from before project groups ends up with the shipped policy, and
// running the migration again adds nothing. One that already names them is kept.
func TestProjectGroupMigrationAdminGrant_PG(t *testing.T) {
	db := newIAMPGTestDB(t)
	sql, err := migrations.FS.ReadFile("000116_project_groups.sql")
	if err != nil {
		t.Fatal(err)
	}
	var shipped map[string]any
	for _, role := range defaultroles.Platform() {
		if role.Name == "ADMIN" {
			if err := json.Unmarshal(role.Policy, &shipped); err != nil {
				t.Fatal(err)
			}
		}
	}
	statements, _ := shipped["statements"].([]any)
	before := slices.DeleteFunc(slices.Clone(statements), func(s any) bool {
		return s.(map[string]any)["sid"] == "ProjectGroups"
	})
	if len(before) != len(statements)-1 {
		t.Fatalf("the shipped ADMIN has no ProjectGroups statement: %v", statements)
	}
	set := func(statements []any) {
		policy, err := json.Marshal(map[string]any{"version": shipped["version"], "statements": statements})
		if err != nil {
			t.Fatal(err)
		}
		pgExec(t, db, `DELETE FROM roles WHERE project_id IS NULL AND name = 'ADMIN'`)
		pgExec(t, db, `INSERT INTO roles (name, policy) VALUES ('ADMIN', $1::jsonb)`, string(policy))
	}
	sorted := func(statements any) []string {
		var out []string
		for _, s := range statements.([]any) {
			b, _ := json.Marshal(s)
			out = append(out, string(b))
		}
		slices.Sort(out)
		return out
	}
	migrated := func() []string {
		pgExec(t, db, string(sql))
		var raw []byte
		if err := db.Get(&raw, `SELECT policy FROM roles WHERE project_id IS NULL AND name = 'ADMIN'`); err != nil {
			t.Fatal(err)
		}
		var policy map[string]any
		if err := json.Unmarshal(raw, &policy); err != nil {
			t.Fatal(err)
		}
		return sorted(policy["statements"])
	}

	set(before)
	for range 2 {
		if got := migrated(); !slices.Equal(got, sorted(statements)) {
			t.Fatalf("migrated ADMIN = %v,\nshipped %v", got, sorted(statements))
		}
	}
	custom := []any{map[string]any{"effect": "Allow", "actions": []any{"project_groups:read"}, "resources": []any{"project_group/*"}}}
	set(custom)
	if got := migrated(); !slices.Equal(got, sorted(custom)) {
		t.Errorf("a customised ADMIN became %v", got)
	}
}
