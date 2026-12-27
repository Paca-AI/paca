package postgres

import (
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
	roledom "github.com/Paca-AI/api/internal/domain/role"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// groupRole gives the account a role in the group by writing the row alone,
// without the memberships that go with it.
func (f *projectGroupFx) groupRole(group, account, role uuid.UUID) {
	f.t.Helper()
	pgExec(f.t, f.db, `INSERT INTO project_group_members (group_id, account_id, role_id) VALUES ($1, $2, $3)`, group, account, role)
}

// grants returns "role@project" for every grant of the account.
func (f *projectGroupFx) grants(account uuid.UUID) []string {
	f.t.Helper()
	list, err := NewIAMStore(f.db).ListGrants(f.t.Context(), iam.Principal{ID: account.String()})
	if err != nil {
		f.t.Fatal(err)
	}
	out := make([]string, len(list))
	for i, g := range list {
		out[i] = g.RoleID + "@" + g.ProjectID
	}
	slices.Sort(out)
	return out
}

func grantIn(role, project uuid.UUID) string { return role.String() + "@" + project.String() }

func wantStrings(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// A role held through a group needs the group's row and a membership, and only
// counts in the projects of that group.
func TestProjectGroupGrants_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	group, other := f.group("g"), f.group("other")
	p, q, elsewhere := f.projectIn("p", &group), f.projectIn("q", &group), f.projectIn("elsewhere", &other)
	role := f.role(allowAllPolicy)

	t.Run("needs both", func(t *testing.T) {
		u := f.user(false)
		f.groupRole(group, u, role)
		wantStrings(t, "grants without a membership", f.grants(u))
		f.member(p, u, false)
		wantStrings(t, "grants", f.grants(u), grantIn(role, p))

		// The group row alone decides: the membership that is left behind grants
		// nothing, so a change that forgets it fails closed.
		pgExec(t, f.db, `DELETE FROM project_group_members WHERE account_id = $1`, u)
		wantStrings(t, "grants after the group row is gone", f.grants(u))
	})
	t.Run("a full-access role stays inside the group", func(t *testing.T) {
		u := f.user(false)
		f.groupRole(group, u, role)
		for _, project := range []uuid.UUID{p, q, elsewhere} {
			f.member(project, u, false)
		}
		wantStrings(t, "grants", f.grants(u), grantIn(role, p), grantIn(role, q))
		list, err := NewIAMStore(f.db).ListGrants(t.Context(), iam.Principal{ID: u.String()})
		if err != nil {
			t.Fatal(err)
		}
		for resource, want := range map[string]bool{
			"project/" + p.String():               true,
			"project/" + elsewhere.String():       false,
			"project_group/" + group.String():     false,
			"user/" + u.String():                  false,
			"project/" + q.String() + "/member/x": true,
		} {
			if got := iam.Evaluate(list, iam.Request{Action: "projects:write", Resource: resource}).Allowed; got != want {
				t.Errorf("projects:write on %s = %v, want %v", resource, got, want)
			}
		}
	})
	t.Run("a deleted project or account counts no more", func(t *testing.T) {
		u := f.user(false)
		gone := f.projectIn("gone", &group)
		f.groupRole(group, u, role)
		f.member(gone, u, false)
		f.member(p, u, false)
		pgExec(t, f.db, `UPDATE projects SET deleted_at = NOW() WHERE id = $1`, gone)
		wantStrings(t, "grants", f.grants(u), grantIn(role, p))
		pgExec(t, f.db, `UPDATE accounts SET deleted_at = NOW() WHERE id = $1`, u)
		wantStrings(t, "grants of a deleted user", f.grants(u))
	})
	t.Run("an agent only where its allow-list names the project", func(t *testing.T) {
		a := f.agent(nil, false)
		f.groupRole(group, a, role)
		f.member(p, a, false)
		f.member(q, a, false)
		wantStrings(t, "grants without a list", f.grants(a), grantIn(role, p), grantIn(role, q))
		pgExec(t, f.db, `UPDATE agents SET allowed_project_ids = to_jsonb(ARRAY[$2::text]) WHERE id = $1`, a, q.String())
		wantStrings(t, "grants", f.grants(a), grantIn(role, q))
		pgExec(t, f.db, `UPDATE agents SET allowed_project_ids = '[]' WHERE id = $1`, a)
		wantStrings(t, "grants with an empty list", f.grants(a))
	})
}

// Readers of "which roles apply here" see roles held through the group; readers
// of the roles given in a project keep seeing only those.
func TestProjectGroupRoleReaders_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	roles := NewRoleRepository(f.db)
	group := f.group("g")
	p, q := f.projectIn("p", &group), f.projectIn("q", &group)
	direct, viaGroup, both := f.role(rolePolicyRead), f.role(rolePolicyRead), f.role(rolePolicyRead)
	u, v := f.user(false), f.user(false)
	f.member(p, u, false)
	f.member(p, v, false)
	for _, r := range []uuid.UUID{direct, both} {
		f.attach(r, u, &p)
	}
	for _, r := range []uuid.UUID{viaGroup, both} {
		f.groupRole(group, u, r)
	}

	ids := func(roles []roledom.Summary) []string {
		out := make([]string, len(roles))
		for i, r := range roles {
			out[i] = r.ID.String()
		}
		slices.Sort(out)
		return out
	}
	members, err := f.projects.ListAllMembers(t.Context(), p)
	if err != nil || len(members) != 2 {
		t.Fatalf("members = %v, %v", members, err)
	}
	for _, m := range members {
		if m.AccountID == v {
			wantStrings(t, "v's roles", ids(append(m.Roles, m.GroupRoles...)))
			continue
		}
		wantStrings(t, "roles", ids(m.Roles), direct.String(), both.String())
		wantStrings(t, "group roles", ids(m.GroupRoles), viaGroup.String(), both.String())
	}
	for role, want := range map[uuid.UUID]int64{direct: 1, viaGroup: 1, both: 1, f.role(rolePolicyRead): 0} {
		if n, err := f.projects.CountMembers(t.Context(), p, projectdom.MemberFilter{RoleID: &role}); err != nil || n != want {
			t.Errorf("members with the role = %d, %v; want %d", n, err, want)
		}
	}

	// Only the roles given in p, with everybody who holds them there.
	w := f.user(false)
	f.member(p, w, false)
	f.groupRole(group, w, both)
	attached, err := roles.ListAttached(t.Context(), u, &p)
	if err != nil {
		t.Fatal(err)
	}
	given := make([]string, len(attached))
	for i, r := range attached {
		given[i] = fmt.Sprintf("%s: %d", r.ID, r.AttachmentCount)
	}
	slices.Sort(given)
	wantStrings(t, "roles given in the project", given, direct.String()+": 1", both.String()+": 2")

	// u holds "both" twice in p. Nobody in the group is a member of q, as with a
	// deleted user when q comes into the group.
	for _, tc := range []struct {
		name    string
		role    uuid.UUID
		project *uuid.UUID
		want    int
	}{
		{"direct, workspace", direct, nil, 1}, {"direct, p", direct, &p, 1}, {"direct, q", direct, &q, 0},
		{"group, workspace", viaGroup, nil, 1}, {"group, p", viaGroup, &p, 1}, {"group, q", viaGroup, &q, 0},
		{"both, workspace", both, nil, 3}, {"both, p", both, &p, 2}, {"both, q", both, &q, 0},
	} {
		r, err := roles.FindByID(t.Context(), tc.role, tc.project)
		if err != nil || r.AttachmentCount != tc.want {
			t.Errorf("%s: count = %+v, %v; want %d", tc.name, r, err, tc.want)
		}
		var listed []*roledom.Role
		if tc.project == nil {
			listed, _, _, err = roles.ListPlatform(t.Context(), roledom.RoleFilter{IDs: []uuid.UUID{tc.role}}, nil, 10)
		} else {
			listed, _, _, err = roles.ListForProject(t.Context(), *tc.project, roledom.RoleFilter{IDs: []uuid.UUID{tc.role}}, nil, 10)
		}
		if err != nil || (len(listed) == 1) != (tc.want > 0) || (len(listed) == 1 && listed[0].AttachmentCount != tc.want) {
			t.Errorf("%s: listed %+v, %v; want count %d", tc.name, listed, err, tc.want)
		}
	}
}
