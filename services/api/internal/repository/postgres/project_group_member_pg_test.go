package postgres

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
	roledom "github.com/Paca-AI/api/internal/domain/role"
)

func (f *projectGroupFx) setMember(group, account uuid.UUID, roles ...uuid.UUID) *projectgroupdom.Member {
	f.t.Helper()
	m, err := f.groups.SetMember(f.t.Context(), projectgroupdom.SetMemberInput{GroupID: group, AccountID: account, RoleIDs: roles})
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

func (f *projectGroupFx) addDirect(project, account uuid.UUID, roles ...uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	if err := f.projects.AddMember(f.t.Context(), &projectdom.ProjectMember{ID: id, ProjectID: project, AccountID: account}, roles, nil); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *projectGroupFx) move(project uuid.UUID, group *uuid.UUID) {
	f.t.Helper()
	if moved, err := f.projects.MoveToGroup(f.t.Context(), project, group); err != nil || !moved {
		f.t.Fatalf("moved %v, %v", moved, err)
	}
}

// memberID returns the active membership of the account, uuid.Nil for none.
func (f *projectGroupFx) memberID(project, account uuid.UUID) uuid.UUID {
	f.t.Helper()
	m, err := f.projects.FindMember(f.t.Context(), project, account)
	if errors.Is(err, projectdom.ErrMemberNotFound) {
		return uuid.Nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return m.ID
}

// consistent checks what has to hold after every operation: whoever has a role
// through a group is a member of the project, every member has a role, and every
// role given in a project belongs to a member.
func (f *projectGroupFx) consistent(what string) {
	f.t.Helper()
	for problem, query := range map[string]string{
		"group roles without a membership": `SELECT count(*) FROM effective_role_attachments e
			WHERE e.project_group_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM project_members pm
			  WHERE pm.project_id = e.project_id AND pm.account_id = e.account_id AND pm.deleted_at IS NULL)`,
		"memberships without a role": `SELECT count(*) FROM project_members pm JOIN projects p ON p.id = pm.project_id AND p.deleted_at IS NULL
			WHERE pm.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM effective_role_attachments e
			  WHERE e.project_id = pm.project_id AND e.account_id = pm.account_id)`,
		"direct roles without a membership": `SELECT count(*) FROM role_attachments ra
			WHERE ra.project_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM project_members pm
			  WHERE pm.project_id = ra.project_id AND pm.account_id = ra.account_id AND pm.deleted_at IS NULL)`,
	} {
		var n int
		if err := f.db.Get(&n, query); err != nil {
			f.t.Fatal(err)
		}
		if n != 0 {
			f.t.Errorf("%s: %d %s", what, n, problem)
		}
	}
}

func TestProjectGroupMember_JoinAndLeave_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	group := f.group("g")
	p, q, outside := f.projectIn("p", &group), f.projectIn("q", &group), f.projectIn("outside", nil)
	viewer, editor := f.role(rolePolicyRead), f.role(rolePolicyRead)

	u := f.user(false)
	direct := f.addDirect(p, u, viewer)
	m := f.setMember(group, u, editor)
	if m == nil || m.AccountID != u || m.Type != "human" || len(m.Roles) != 1 || m.Roles[0].ID != editor || m.LimitedByAllowlist {
		t.Fatalf("member = %+v", m)
	}
	f.consistent("joined")
	wantStrings(t, "grants", f.grants(u), grantIn(viewer, p), grantIn(editor, p), grantIn(editor, q))
	if got := f.memberID(p, u); got != direct {
		t.Errorf("a second membership: %v, had %v", got, direct)
	}
	inQ := f.memberID(q, u)

	// Another role in the group changes no membership.
	f.setMember(group, u, viewer, editor, viewer)
	wantStrings(t, "grants with two roles", f.grants(u), grantIn(viewer, p), grantIn(viewer, p), grantIn(editor, p), grantIn(viewer, q), grantIn(editor, q))
	f.setMember(group, u, editor)

	if m := f.setMember(group, u); m != nil {
		t.Errorf("still in the group: %+v", m)
	}
	f.consistent("left")
	wantStrings(t, "grants after leaving", f.grants(u), grantIn(viewer, p))
	if f.memberID(p, u) != direct || f.memberID(q, u) != uuid.Nil {
		t.Error("leaving took the direct membership, or left the other one")
	}
	if m := f.setMember(group, u); m != nil {
		t.Errorf("leaving twice: %+v", m)
	}

	// Coming back takes up the membership that history points at. A role left over
	// from before is not given back with it.
	pgExec(t, f.db, `INSERT INTO role_attachments (role_id, account_id, project_id) VALUES ($1, $2, $3)`, viewer, u, q)
	f.setMember(group, u, editor)
	f.consistent("joined again")
	if got := f.memberID(q, u); got != inQ {
		t.Errorf("membership = %v, want the earlier %v", got, inQ)
	}
	wantStrings(t, "grants after coming back", f.grants(u), grantIn(viewer, p), grantIn(editor, p), grantIn(editor, q))
	if f.memberID(outside, u) != uuid.Nil {
		t.Error("a member of a project outside the group")
	}
}

// A direct member without any role is a member until a group takes over.
func TestProjectGroupMember_DirectWithoutRole_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	group := f.group("g")
	p := f.projectIn("p", &group)
	role := f.role(rolePolicyRead)
	idle, joiner, other := f.user(false), f.user(false), f.user(false)
	f.member(p, idle, false)
	f.member(p, joiner, false)

	f.setMember(group, other, role)
	f.setMember(group, other)
	f.setMember(group, joiner, role)
	f.setMember(group, joiner)
	if f.memberID(p, idle) == uuid.Nil {
		t.Error("somebody else's change ended a direct membership")
	}
	if f.memberID(p, joiner) != uuid.Nil {
		t.Error("a member without a role after leaving the group")
	}
}

func TestProjectGroupMember_MoveAndCreate_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	g1, g2 := f.group("g1"), f.group("g2")
	p := f.projectIn("p", &g1)
	r1, r2, given := f.role(rolePolicyRead), f.role(rolePolicyRead), f.role(rolePolicyRead)
	only1, both, only2, direct := f.user(false), f.user(false), f.user(false), f.user(false)
	f.setMember(g1, only1, r1)
	f.setMember(g1, both, r1)
	f.setMember(g2, both, r2)
	f.setMember(g2, only2, r2)
	f.addDirect(p, direct, given)
	bothID := f.memberID(p, both)

	access := func(what string, want map[uuid.UUID][]string) {
		t.Helper()
		f.consistent(what)
		for account, grants := range want {
			got := f.grants(account)
			got = slices.DeleteFunc(got, func(g string) bool { return g[len(g)-36:] != p.String() })
			wantStrings(t, what+": access to p", got, grants...)
		}
	}
	access("in g1", map[uuid.UUID][]string{only1: {grantIn(r1, p)}, both: {grantIn(r1, p)}, only2: nil, direct: {grantIn(given, p)}})
	f.move(p, &g2)
	access("moved to g2", map[uuid.UUID][]string{only1: nil, both: {grantIn(r2, p)}, only2: {grantIn(r2, p)}, direct: {grantIn(given, p)}})
	if f.memberID(p, both) != bothID {
		t.Error("the move replaced a membership that continues")
	}
	f.move(p, nil)
	access("moved out", map[uuid.UUID][]string{only1: nil, both: nil, only2: nil, direct: {grantIn(given, p)}})
	f.move(p, &g1)
	access("moved back", map[uuid.UUID][]string{only1: {grantIn(r1, p)}, both: {grantIn(r1, p)}, only2: nil, direct: {grantIn(given, p)}})

	// The creator of a project in the group is in the group too.
	created := &projectdom.Project{ID: uuid.New(), Name: "new", CreatedAt: time.Now(), ProjectGroupID: &g1}
	if err := f.projects.Create(t.Context(), created, projectdom.ProjectSetup{
		Roles:   []projectdom.SetupRole{{Name: "Admin", Policy: []byte(rolePolicyRead)}},
		Creator: &only1, CreatorRole: "Admin",
	}); err != nil {
		t.Fatal(err)
	}
	f.consistent("created")
	members, err := f.projects.ListAllMembers(t.Context(), created.ID)
	if err != nil || len(members) != 2 {
		t.Fatalf("members of the new project = %+v, %v", members, err)
	}
	for _, m := range members {
		if len(m.GroupRoles) != 1 || m.GroupRoles[0].ID != r1 || (len(m.Roles) == 1) != (m.AccountID == only1) {
			t.Errorf("member %+v", m)
		}
	}

	// A project deleted since then is neither joined nor left.
	if err := f.projects.Delete(t.Context(), created.ID); err != nil {
		t.Fatal(err)
	}
	f.setMember(g1, only2, r1)
	f.setMember(g1, only1)
	f.consistent("after a project was deleted")
}

func TestProjectGroupMember_AgentAllowlist_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	agents := NewAgentRepository(f.db)
	group := f.group("g")
	p, q, r := f.projectIn("p", &group), f.projectIn("q", &group), f.projectIn("r", &group)
	role, given := f.role(rolePolicyRead), f.role(rolePolicyRead)
	a := f.agent(nil, false)
	allow := func(ids ...uuid.UUID) {
		t.Helper()
		if err := agents.SetAllowedProjectIDs(t.Context(), a, &ids); err != nil {
			t.Fatal(err)
		}
		f.consistent("allow-list changed")
	}

	allow(q)
	f.addDirect(r, a, given) // a direct member from before its list left r out
	if m := f.setMember(group, a, role); m.Type != "agent" || !m.LimitedByAllowlist {
		t.Errorf("member = %+v", m)
	}
	f.consistent("joined")
	wantStrings(t, "grants", f.grants(a), grantIn(role, q), grantIn(given, r))
	if f.memberID(p, a) != uuid.Nil {
		t.Error("a member of a project outside the allow-list")
	}

	// What the list hides is still there to be judged: whoever controls the
	// agent can change the list.
	hidden, err := f.groups.GroupGrants(t.Context(), a.String())
	if err != nil || len(hidden) != 1 || hidden[0].GroupID != group.String() || hidden[0].RoleID != role.String() || hidden[0].Policy == nil {
		t.Errorf("group grants = %+v, %v", hidden, err)
	}

	allow(p)
	wantStrings(t, "grants after the list changed", f.grants(a), grantIn(role, p), grantIn(given, r))
	allow()
	wantStrings(t, "grants with an empty list", f.grants(a), grantIn(given, r))
	if err := agents.SetAllowedProjectIDs(t.Context(), a, nil); err != nil {
		t.Fatal(err)
	}
	f.consistent("list removed")
	wantStrings(t, "grants without a list", f.grants(a), grantIn(role, p), grantIn(role, q), grantIn(role, r), grantIn(given, r))
	if members, _, err := f.groups.ListMembers(t.Context(), group, "", 10, nil); err != nil || len(members) != 1 || members[0].LimitedByAllowlist {
		t.Errorf("members = %+v, %v", members, err)
	}

	// Every way into the group follows the list.
	allow(q)
	s := f.projectIn("s", &group)
	elsewhere := f.projectIn("elsewhere", nil)
	f.move(elsewhere, &group)
	f.consistent("projects added")
	if f.memberID(s, a) != uuid.Nil || f.memberID(elsewhere, a) != uuid.Nil {
		t.Error("a member of a project outside the allow-list")
	}
}

func TestProjectGroupMember_Refusals_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	group := f.group("g")
	p := f.projectIn("p", &group)
	role, owned := f.role(rolePolicyRead), f.role(rolePolicyRead)
	pgExec(t, f.db, `UPDATE roles SET project_id = $2 WHERE id = $1`, owned, p)
	u, deleted, projectAgent := f.user(false), f.user(true), f.agent(&p, false)

	for _, tc := range []struct {
		name    string
		group   uuid.UUID
		account uuid.UUID
		roles   []uuid.UUID
		want    error
	}{
		{"unknown group", uuid.New(), u, []uuid.UUID{role}, projectgroupdom.ErrNotFound},
		{"unknown group, leaving", uuid.New(), u, nil, projectgroupdom.ErrNotFound},
		{"unknown account", group, uuid.New(), []uuid.UUID{role}, roledom.ErrUserNotFound},
		{"deleted user", group, deleted, []uuid.UUID{role}, roledom.ErrUserNotFound},
		{"agent of one project", group, projectAgent, []uuid.UUID{role}, projectdom.ErrAgentNotInvitable},
		{"unknown role", group, u, []uuid.UUID{role, uuid.New()}, roledom.ErrNotAttachable},
		{"role of a project", group, u, []uuid.UUID{owned}, roledom.ErrNotAttachable},
	} {
		_, err := f.groups.SetMember(t.Context(), projectgroupdom.SetMemberInput{GroupID: tc.group, AccountID: tc.account, RoleIDs: tc.roles})
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
	if members, _, err := f.groups.ListMembers(t.Context(), group, "", 10, nil); err != nil || len(members) != 0 {
		t.Errorf("a refused change was stored: %+v, %v", members, err)
	}
	if _, _, err := f.groups.ListMembers(t.Context(), uuid.New(), "", 10, nil); !errors.Is(err, projectgroupdom.ErrNotFound) {
		t.Errorf("members of an unknown group: %v", err)
	}
}

// In one project a group member can be given more, but not be removed.
func TestProjectGroupMember_InOneProject_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	roles := NewRoleRepository(f.db)
	group := f.group("g")
	p := f.projectIn("p", &group)
	viaGroup, extra := f.role(rolePolicyRead), f.role(rolePolicyRead)
	u, a := f.user(false), f.agent(nil, false)
	f.setMember(group, u, viaGroup)
	f.setMember(group, a, viaGroup)

	for name, remove := range map[string]func() error{
		"by account":       func() error { return f.projects.RemoveMember(t.Context(), p, u) },
		"by membership":    func() error { return f.projects.RemoveMemberByMemberID(t.Context(), f.memberID(p, u)) },
		"the agent itself": func() error { return f.projects.RemoveAgentMember(t.Context(), p, a) },
	} {
		if err := remove(); !errors.Is(err, projectdom.ErrMemberFromGroup) {
			t.Errorf("removing %s: %v", name, err)
		}
	}
	add := &projectdom.ProjectMember{ID: uuid.New(), ProjectID: p, AccountID: u}
	if err := f.projects.AddMember(t.Context(), add, []uuid.UUID{extra}, nil); !errors.Is(err, projectdom.ErrMemberAlreadyAdded) {
		t.Errorf("adding a group member: %v", err)
	}

	replace := func(ids ...uuid.UUID) error {
		_, err := roles.ReplaceAttachments(t.Context(), roledom.ReplaceAttachmentsInput{AccountID: u, ProjectID: &p, RoleIDs: ids})
		return err
	}
	if err := replace(extra); err != nil {
		t.Fatal(err)
	}
	wantStrings(t, "grants with an extra role", f.grants(u), grantIn(viaGroup, p), grantIn(extra, p))
	if err := replace(); err != nil {
		t.Fatal(err)
	}
	f.consistent("extra role taken")
	wantStrings(t, "grants without it", f.grants(u), grantIn(viaGroup, p))

	// Roles for somebody who left meanwhile would count for nothing.
	f.setMember(group, u)
	if err := replace(extra); !errors.Is(err, roledom.ErrMemberNotFound) {
		t.Errorf("roles for an ended membership: %v", err)
	}
	f.consistent("roles refused")
}

func TestProjectGroupMember_Deletions_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	group := f.group("g")
	p := f.projectIn("p", &group)
	role := f.role(rolePolicyRead)
	u, a, sa := f.user(false), f.agent(nil, false), f.serviceAccount(false)
	for _, account := range []uuid.UUID{u, a, sa} {
		f.setMember(group, account, role)
	}

	if err := NewRoleRepository(f.db).Delete(t.Context(), role); !errors.Is(err, roledom.ErrUsedByProjectGroup) {
		t.Errorf("deleting the group's role: %v", err)
	}
	if _, err := f.groups.Delete(t.Context(), group); !errors.Is(err, projectgroupdom.ErrHasMembers) {
		t.Errorf("deleting a group with members: %v", err)
	}
	if got := f.groupOf(p); got == nil || *got != group {
		t.Errorf("the refused delete took the project out: %v", got)
	}

	if err := NewAgentRepository(f.db).SoftDeleteGlobalAgentCascade(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if err := NewServiceAccountRepository(f.db).Delete(t.Context(), sa); err != nil {
		t.Fatal(err)
	}
	f.consistent("agent and service account deleted")

	// A deleted user keeps everything, as in a project, but can do nothing.
	if err := NewUserRepository(f.db).Delete(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	wantStrings(t, "grants of the deleted user", f.grants(u))
	members, _, err := f.groups.ListMembers(t.Context(), group, "", 10, nil)
	if err != nil || len(members) != 1 || members[0].AccountID != u || !members[0].Deleted {
		t.Fatalf("members = %+v, %v; want only the deleted user", members, err)
	}
	pgExec(t, f.db, `UPDATE accounts SET deleted_at = NULL WHERE id = $1`, u)
	wantStrings(t, "grants of the restored user", f.grants(u), grantIn(role, p))
	pgExec(t, f.db, `UPDATE accounts SET deleted_at = NOW() WHERE id = $1`, u)

	// They come to no further project.
	created, moved := f.projectIn("created", &group), f.projectIn("moved", nil)
	f.move(moved, &group)
	if f.memberID(p, u) == uuid.Nil || f.memberID(created, u) != uuid.Nil || f.memberID(moved, u) != uuid.Nil {
		t.Error("the deleted user left the project they were in, or joined another")
	}
	// So nobody holds the role there. In the workspace it stays in use, as the
	// group keeps it from being deleted.
	roles := NewRoleRepository(f.db)
	for name, tc := range map[string]struct {
		project *uuid.UUID
		want    int
	}{"workspace": {nil, 1}, "their project": {&p, 1}, "created": {&created, 0}, "moved": {&moved, 0}} {
		if r, err := roles.FindByID(t.Context(), role, tc.project); err != nil || r.AttachmentCount != tc.want {
			t.Errorf("%s: count = %+v, %v; want %d", name, r, err, tc.want)
		}
	}
	if err := roles.Delete(t.Context(), role); !errors.Is(err, roledom.ErrUsedByProjectGroup) {
		t.Errorf("deleting the role the deleted user holds: %v", err)
	}
	f.move(moved, nil)
	f.move(created, nil)

	f.setMember(group, u)
	if projects, err := f.groups.Delete(t.Context(), group); err != nil || len(projects) != 1 {
		t.Errorf("deleting the empty group: %v, %v", projects, err)
	}
	if err := roles.Delete(t.Context(), role); err != nil {
		t.Errorf("deleting the unused role: %v", err)
	}
	f.consistent("all gone")
}

func TestProjectGroupMember_List_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	group, other := f.group("g"), f.group("other")
	role := f.role(rolePolicyRead)
	var want []string
	for range 7 {
		u := f.user(false)
		f.setMember(group, u, role)
		want = append(want, "u_"+u.String()[:8])
	}
	a := f.agent(nil, false)
	pgExec(t, f.db, `UPDATE agents SET handle = 'zz-bot' WHERE id = $1`, a)
	pgExec(t, f.db, `UPDATE accounts SET name = 'Zoe Bot' WHERE id = $1`, a)
	f.setMember(group, a, role)
	f.setMember(other, f.user(false), role)
	slices.Sort(want)
	want = append(want, "Zoe Bot")

	var got []string
	var cursor *string
	for {
		page, next, err := f.groups.ListMembers(t.Context(), group, "", 3, cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range page {
			got = append(got, m.Name)
			if want := map[bool]string{true: "zz-bot", false: m.Name}[m.AccountID == a]; m.Username != want {
				t.Errorf("username = %q, want %q", m.Username, want)
			}
		}
		if next == nil {
			break
		}
		cursor = next
	}
	if !slices.Equal(got, want) {
		t.Errorf("pages = %v, want %v", got, want)
	}
	for search, want := range map[string]int{"zoe BOT": 1, "zz-": 1, "u_": 7, "zoe u_": 0, "%": 0} {
		if page, _, err := f.groups.ListMembers(t.Context(), group, search, 10, nil); err != nil || len(page) != want {
			t.Errorf("search %q: %d members, %v; want %d", search, len(page), err, want)
		}
	}
	bad := "nonsense"
	if _, _, err := f.groups.ListMembers(t.Context(), group, "", 3, &bad); !errors.Is(err, projectdom.ErrInvalidMemberCursor) {
		t.Errorf("bad cursor: %v", err)
	}
}

// What one account is a member of, over all its projects at once.
func TestListMembershipsOfAccount_PG(t *testing.T) {
	f := newProjectGroupFx(t)
	group := f.group("g")
	both, viaGroup, direct, deleted := f.projectIn("both", &group), f.projectIn("group", &group), f.projectIn("direct", nil), f.projectIn("deleted", &group)
	f.projectIn("outside", nil)
	viewer, editor := f.role(rolePolicyRead), f.role(rolePolicyRead)
	u, other := f.user(false), f.user(false)
	f.addDirect(both, u, viewer)
	f.addDirect(direct, u, viewer)
	f.addDirect(direct, other, editor)
	f.setMember(group, u, editor)
	f.setMember(group, other, viewer)
	pgExec(t, f.db, `UPDATE projects SET deleted_at = NOW() WHERE id = $1`, deleted)

	members, err := f.projects.ListMembershipsOfAccount(t.Context(), u)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(roles []roledom.Summary) (out []uuid.UUID) {
		for _, r := range roles {
			out = append(out, r.ID)
		}
		return out
	}
	want := map[uuid.UUID][2][]uuid.UUID{both: {{viewer}, {editor}}, viaGroup: {nil, {editor}}, direct: {{viewer}, nil}}
	for _, m := range members {
		w, ok := want[m.ProjectID]
		if !ok || m.AccountID != u || m.ID != f.memberID(m.ProjectID, u) || !slices.Equal(ids(m.Roles), w[0]) || !slices.Equal(ids(m.GroupRoles), w[1]) {
			t.Errorf("membership = %+v", m)
		}
	}
	if len(members) != len(want) {
		t.Errorf("%d memberships, want %d", len(members), len(want))
	}
}
