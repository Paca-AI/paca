package postgres

import (
	"encoding/json"
	"errors"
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
