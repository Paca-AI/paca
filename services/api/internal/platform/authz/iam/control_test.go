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
			got, err := NewAuthorizer(store, NewRegistry(), NewAttributeSchema()).Controls(context.Background(), caller, target.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("Controls = %v, want %v", got, tc.want)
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
