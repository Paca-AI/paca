package middleware

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

func TestRequireControl(t *testing.T) {
	agentID, userID, role := uuid.New(), uuid.New(), uuid.New()
	target := iam.Principal{Type: iam.PrincipalAgent, ID: agentID.String()}
	user := iam.Principal{Type: iam.PrincipalUser, ID: userID.String()}

	run := func(a *iam.Authorizer) int {
		gate := RequireControl(a, "agentId")
		rec, _ := serveChat(t, "/agents/{agentId}/env-vars", "/agents/"+agentID.String()+"/env-vars", `{}`, asCaller(userID, uuid.Nil), gate)
		return rec.Code
	}
	withGrants := func(held []iam.Grant) *iam.Authorizer {
		return newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{
			target: {{RoleID: role.String()}}, user: held,
		}})
	}

	for _, tc := range []struct {
		name string
		a    *iam.Authorizer
		want int
	}{
		{"agents:write alone", withGrants([]iam.Grant{platformGrant([]string{"agents:write"}, []string{"*"})}), http.StatusForbidden},
		{"may assign the agent's role", withGrants(assignGrant("role/*")), http.StatusNoContent},
		{"holds the agent's role", withGrants([]iam.Grant{{RoleID: role.String()}}), http.StatusNoContent},
		{"store error", newFakeIAM(&fakeIAMStore{err: errors.New("db")}), http.StatusInternalServerError},
		{"no authorizer", nil, http.StatusInternalServerError},
	} {
		if got := run(tc.a); got != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestRequireControlForEmail(t *testing.T) {
	targetID, userID, role := uuid.New(), uuid.New(), uuid.New()
	a := newFakeIAM(&fakeIAMStore{grants: map[iam.Principal][]iam.Grant{
		{Type: iam.PrincipalUser, ID: targetID.String()}: {{RoleID: role.String()}},
	}})
	gate := RequireControlForEmail(a, "userId")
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
