package iam

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestControls(t *testing.T) {
	proj, other := uuid.NewString(), uuid.NewString()
	role, second := uuid.NewString(), uuid.NewString()
	caller, target := User(uuid.NewString()), Agent(uuid.NewString())

	assign := func(resource string) Grant {
		return Grant{RoleID: uuid.NewString(), Policy: &Policy{Statements: []Statement{{
			Effect: EffectAllow, Actions: []string{string(ActionRolesAssign)}, Resources: []string{resource},
		}}}}
	}
	reads := func(id, project, resource string) Grant {
		return Grant{RoleID: id, ProjectID: project, Policy: &Policy{Statements: []Statement{{
			Effect: EffectAllow, Actions: []string{"tasks:read"}, Resources: []string{resource},
		}}}}
	}
	platform := Grant{RoleID: role}
	inProj := Grant{RoleID: role, ProjectID: proj}

	cases := []struct {
		name         string
		target, held []Grant
		want         bool
	}{
		{"target with no roles", nil, nil, true},
		{"role neither held nor assignable", []Grant{platform}, nil, false},
		{"same role held platform-wide", []Grant{platform}, []Grant{platform}, true},
		{"platform holding covers a project attachment", []Grant{inProj}, []Grant{platform}, true},
		{"same role held in that project", []Grant{inProj}, []Grant{inProj}, true},
		{"held only in another project", []Grant{inProj}, []Grant{{RoleID: role, ProjectID: other}}, false},
		{"project holding does not cover a platform attachment", []Grant{platform}, []Grant{inProj}, false},
		{"may assign the platform role", []Grant{platform}, []Grant{assign("role/*")}, true},
		{"may assign in that project", []Grant{inProj}, []Grant{assign("project/" + proj + "/role/*")}, true},
		{"platform assign does not reach a project", []Grant{inProj}, []Grant{assign("role/*")}, false},
		{"other roles cover its permissions", []Grant{reads(role, "", "task/*")}, []Grant{reads("own", "", "task/*")}, true},
		{"other roles cover only part of it", []Grant{reads(role, "", "task/*")}, []Grant{reads("own", "", "task/1")}, false},
		{"a project attachment counts only inside its project", []Grant{reads(role, proj, "*")}, []Grant{reads("own", "", "project/"+proj+"/*")}, true},
		{"permissions held in another project do not count", []Grant{reads(role, proj, "*")}, []Grant{reads("own", "", "project/"+other+"/*")}, false},
		{"every attachment must pass", []Grant{inProj, {RoleID: second, ProjectID: other}}, []Grant{inProj}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{grants: map[string][]Grant{caller.ID: tc.held, target.ID: tc.target}}
			got, err := NewAuthorizer(store, NewRegistry(), NewAttributeSchema()).Controls(context.Background(), caller, target.ID, groupRolesOf{})
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("Controls = %v, want %v", got, tc.want)
			}
		})
	}
}

// groupRolesOf holds the project group roles of each account.
type groupRolesOf map[string][]GroupGrant

func (m groupRolesOf) GroupGrants(_ context.Context, accountID string) ([]GroupGrant, error) {
	return m[accountID], nil
}

// The target has one role in a group. Which projects the group has never shows
// up here: only what holds for any project counts.
func TestControls_ProjectGroupRoles(t *testing.T) {
	group, other, proj, role := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	user, target := User(uuid.NewString()), Agent(uuid.NewString())
	assignOn := []string{string(ActionRolesAssign)}
	assign := func(resource string) []Grant {
		return []Grant{grantOf("", allowStmt(assignOn, []string{resource}, nil))}
	}
	reads := func(resources ...string) *Policy {
		return &Policy{Statements: []Statement{allowStmt([]string{"tasks:read"}, resources, nil)}}
	}
	in := func(group, role string, p *Policy) []GroupGrant {
		return []GroupGrant{{GroupID: group, RoleID: role, Policy: p}}
	}
	conditional := &Policy{Statements: []Statement{
		allowStmt([]string{"tasks:read"}, []string{"*"}, Conditions{"StringEquals": {"principal.type": {"user"}}})}}

	cases := []struct {
		name   string
		policy *Policy // of the target's role in the group
		held   []Grant
		groups []GroupGrant // of the caller
		want   bool
	}{
		{"no right", reads("*"), nil, nil, false},
		{"assigns it in the group", reads("*"), assign("project_group/" + group + "/role/" + role), nil, true},
		{"assigns another role in the group", reads("*"), assign("project_group/" + group + "/role/" + uuid.NewString()), nil, false},
		{"assigns it in another group", reads("*"), assign("project_group/" + other + "/role/*"), nil, false},
		{"assigns it in every project", reads("*"), assign("project/*/role/" + role), nil, true},
		{"assigns it in one project", reads("*"), assign("project/" + proj + "/role/*"), nil, false},
		{"in every project but one", reads("*"), []Grant{grantOf("", allowStmt(assignOn, []string{"project/*"}, nil),
			denyStmt(assignOn, []string{"project/" + proj + "/*"}, nil))}, nil, false},
		{"assigns it platform-wide", reads("*"), assign("role/*"), nil, false},
		{"holds it platform-wide", reads("*"), []Grant{{RoleID: role}}, nil, true},
		{"holds it in one project", reads("*"), []Grant{{RoleID: role, ProjectID: proj, Policy: reads("*")}}, nil, false},
		{"holds it in the group", conditional, nil, in(group, role, conditional), true},
		{"holds more in the group", reads("*"), nil, in(group, "own", reads("project/*")), true},
		{"holds less in the group", reads("*"), nil, in(group, "own", reads("project/*/task/1")), false},
		{"holds it in another group", reads("*"), nil, in(other, role, reads("*")), false},
		{"a group role assigns nothing in the group", reads("*"), nil,
			in(group, "own", &Policy{Statements: []Statement{allowStmt(assignOn, []string{"*"}, nil)}}), false},
		{"other roles allow it in every project", reads("*"), []Grant{{RoleID: "own", Policy: reads("project/*")}}, nil, true},
		{"other roles allow it in one project", reads("*"), []Grant{{RoleID: "own", Policy: reads("project/" + proj + "/*")}}, nil, false},
		{"a role that names a project", reads("project/" + proj + "/*"), nil, nil, false},
		{"a role that gives nothing in projects", reads("user/*"), nil, nil, true},
		{"a role with an unreadable policy", nil, []Grant{{RoleID: "own", Policy: reads("*")}}, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{grants: map[string][]Grant{user.ID: tc.held}}
			roles := groupRolesOf{target.ID: in(group, role, tc.policy), user.ID: tc.groups}
			controls := func(caller Principal) bool {
				t.Helper()
				got, err := NewAuthorizer(store, NewRegistry(), NewAttributeSchema()).Controls(context.Background(), caller, target.ID, roles)
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			if got := controls(user); got != tc.want {
				t.Errorf("Controls = %v, want %v", got, tc.want)
			}
			// The grants the group gives in the projects of today change nothing.
			store.grants[target.ID] = []Grant{{RoleID: role, ProjectID: proj, Policy: tc.policy, ViaGroup: true}}
			if got := controls(user); got != tc.want {
				t.Errorf("with a project, Controls = %v, want %v", got, tc.want)
			}
			// An agent's own group roles may not reach every project of the group.
			if got := controls(Agent(user.ID)); got != (tc.want && tc.groups == nil) {
				t.Errorf("as an agent, Controls = %v", got)
			}
			// A direct role is still judged where it is held.
			store.grants[target.ID] = []Grant{{RoleID: "direct", ProjectID: other}}
			if controls(user) {
				t.Error("the direct role was not judged")
			}
		})
	}
}

func TestAuthorizeAll(t *testing.T) {
	proj, other := uuid.NewString(), uuid.NewString()
	caller := User(uuid.NewString())
	every := "project/" + proj + "/role/*"
	assign := []string{string(ActionRolesAssign)}
	one := []string{"project/" + proj + "/role/" + uuid.NewString()}
	cond := Conditions{"StringEquals": {"principal.id": {caller.ID}}}

	cases := []struct {
		name string
		held []Grant
		want bool
	}{
		{"no roles", nil, false},
		{"everything", []Grant{grantOf("", allowStmt([]string{"*"}, []string{"*"}, nil))}, true},
		{"every project", []Grant{grantOf("", allowStmt([]string{"*"}, []string{"project", "project/*"}, nil))}, true},
		{"project role on the whole project", []Grant{grantOf(proj, allowStmt([]string{"*"}, []string{"project/" + proj + "/*"}, nil))}, true},
		{"every role of the project", []Grant{grantOf(proj, allowStmt(assign, []string{every}, nil))}, true},
		{"one role only", []Grant{grantOf(proj, allowStmt(assign, one, nil))}, false},
		{"another action", []Grant{grantOf(proj, allowStmt([]string{"roles:write"}, []string{every}, nil))}, false},
		{"workspace roles only", []Grant{grantOf("", allowStmt(assign, []string{"role/*"}, nil))}, false},
		{"conditional", []Grant{grantOf(proj, allowStmt(assign, []string{every}, cond))}, false},
		{"one role denied", []Grant{grantOf(proj, allowStmt(assign, []string{every}, nil), denyStmt(assign, one, nil))}, false},
		{"one role denied on a condition", []Grant{grantOf(proj, allowStmt(assign, []string{every}, nil), denyStmt(assign, one, cond))}, false},
		{"held in another project", []Grant{grantOf(other, allowStmt([]string{"*"}, []string{"*"}, nil))}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{grants: map[string][]Grant{caller.ID: tc.held}}
			a := NewAuthorizer(store, NewRegistry(), NewAttributeSchema())
			got, err := a.AuthorizeAll(context.Background(), caller, ActionRolesAssign, every)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("AuthorizeAll = %v, want %v", got, tc.want)
			}
		})
	}

	store := &fakeStore{grants: map[string][]Grant{"": {grantOf("", allowStmt([]string{"*"}, []string{"*"}, nil))}}}
	a := NewAuthorizer(store, NewRegistry(), NewAttributeSchema())
	if got, err := a.AuthorizeAll(context.Background(), Principal{}, ActionRolesAssign, every); got || err != nil {
		t.Fatalf("without a caller: %v, %v; want refused", got, err)
	}
}
