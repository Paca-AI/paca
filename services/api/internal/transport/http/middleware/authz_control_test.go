package middleware

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// groupRoles is a lookup of the project group roles of each account.
type groupRoles struct {
	grants map[string][]iam.GroupGrant
	err    error
}

func (g groupRoles) GroupGrants(_ context.Context, accountID string) ([]iam.GroupGrant, error) {
	return g.grants[accountID], g.err
}

func TestRequireControl(t *testing.T) {
	agentID, userID, role := uuid.New(), uuid.New(), uuid.New()
	target := iam.Principal{Type: iam.PrincipalAgent, ID: agentID.String()}
	user := iam.Principal{Type: iam.PrincipalUser, ID: userID.String()}

	run := func(a *iam.Authorizer, groups iam.GroupRoles) int {
		gate := RequireControl(a, groups, "agentId")
		rec, _ := serveChat(t, "/agents/{agentId}/env-vars", "/agents/"+agentID.String()+"/env-vars", `{}`, asCaller(userID, uuid.Nil), gate)
		return rec.Code
	}
	withGrants := func(held []iam.Grant) *iam.Authorizer {
		return newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{
			target: {{RoleID: role.String()}}, user: held,
		}})
	}

	for _, tc := range []struct {
		name   string
		a      *iam.Authorizer
		groups iam.GroupRoles
		want   int
	}{
		{"agents:write alone", withGrants([]iam.Grant{platformGrant([]string{"agents:write"}, []string{"*"})}), groupRoles{}, http.StatusForbidden},
		{"may assign the agent's role", withGrants(assignGrant("role/*")), groupRoles{}, http.StatusNoContent},
		{"holds the agent's role", withGrants([]iam.Grant{{RoleID: role.String()}}), groupRoles{}, http.StatusNoContent},
		{"a role in a group they cannot assign", withGrants(assignGrant("role/*")), groupRoles{grants: map[string][]iam.GroupGrant{agentID.String(): {{GroupID: "g", RoleID: role.String()}}}}, http.StatusForbidden},
		{"store error", newFakeIAM(&fakeIAMStore{err: errors.New("db")}), groupRoles{}, http.StatusInternalServerError},
		{"group lookup error", withGrants(assignGrant("role/*")), groupRoles{err: errors.New("db")}, http.StatusInternalServerError},
		{"no group lookup", withGrants(assignGrant("role/*")), nil, http.StatusInternalServerError},
		{"no authorizer", nil, groupRoles{}, http.StatusInternalServerError},
	} {
		if got := run(tc.a, tc.groups); got != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestRequireControlForEmail(t *testing.T) {
	targetID, userID, role := uuid.New(), uuid.New(), uuid.New()
	a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{
		{Type: iam.PrincipalUser, ID: targetID.String()}: {{RoleID: role.String()}},
	}})
	gate := RequireControlForEmail(a, groupRoles{}, "userId")
	for body, want := range map[string]int{
		`{"full_name":"New"}`:             http.StatusNoContent,
		`{"full_name":"New","email":""}`:  http.StatusNoContent,
		`{"email":"a@b.co"}`:              http.StatusForbidden,
		`{"EMAIL":"a@b.co"}`:              http.StatusForbidden,
		`{"email":"","email":"a@b.co"}`:   http.StatusForbidden,
		`{"email":"a@b.co"} {"email":""}`: http.StatusForbidden,
	} {
		rec, _ := serveChat(t, "/users/{userId}", "/users/"+targetID.String(), body, asCaller(userID, uuid.Nil), gate)
		if rec.Code != want {
			t.Errorf("%s: status = %d, want %d", body, rec.Code, want)
		}
	}
}

type defaultRoleStub struct {
	id  string
	err error
}

func (defaultRoleStub) AccountRoleIDs(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

func (defaultRoleStub) MemberRoleIDs(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

func (d defaultRoleStub) DefaultRole(context.Context) (iam.Grant, error) {
	if d.id == "" {
		return iam.Grant{}, d.err
	}
	return iam.Grant{RoleID: d.id, Policy: &iam.Policy{Statements: []iam.Statement{
		{Effect: iam.EffectAllow, Actions: []string{"users:read"}, Resources: []string{"user/*"}},
	}}}, d.err
}

func TestRequireDefaultRole(t *testing.T) {
	userID, role := uuid.New(), uuid.New()
	def := defaultRoleStub{id: role.String()}
	for _, tc := range []struct {
		name     string
		held     []iam.Grant
		defaults RoleLookup
		want     int
	}{
		{"users:write alone", []iam.Grant{platformGrant([]string{"users:write"}, []string{"*"})}, def, http.StatusForbidden},
		{"holds the default role", []iam.Grant{{RoleID: role.String()}}, def, http.StatusNoContent},
		{"may assign the default role", assignGrant("role/" + role.String()), def, http.StatusNoContent},
		{"other roles cover its permissions", []iam.Grant{platformGrant([]string{"users:*"}, []string{"user/*"})}, def, http.StatusNoContent},
		{"other roles cover only part of it", []iam.Grant{platformGrant([]string{"users:read"}, []string{"user/1"})}, def, http.StatusForbidden},
		{"holds it only in a project", []iam.Grant{{RoleID: role.String(), ProjectID: uuid.NewString()}}, def, http.StatusForbidden},
		{"no default role", nil, defaultRoleStub{}, http.StatusNoContent},
		{"lookup error", nil, defaultRoleStub{err: errors.New("db")}, http.StatusInternalServerError},
		{"no lookup", nil, nil, http.StatusInternalServerError},
	} {
		a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{
			{Type: iam.PrincipalUser, ID: userID.String()}: tc.held,
		}})
		rec, _ := serveChat(t, "/users", "/users", `{}`, asCaller(userID, uuid.Nil), RequireDefaultRole(a, tc.defaults))
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, rec.Code, tc.want)
		}
	}
}
