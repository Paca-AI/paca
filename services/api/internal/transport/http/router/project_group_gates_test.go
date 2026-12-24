package router

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

type bodyGateCase struct {
	name               string
	grants             []iam.Grant
	method, path, body string
	want               int
}

func runBodyGateCases(t *testing.T, cases []bodyGateCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkGate(t, c.grants, c.method, c.path, c.body, c.want) })
	}
}

// Without rights an unknown group answers like a known one: 403, from the gate.
func TestProjectGroupGates(t *testing.T) {
	group := uuid.NewString()
	one := "/api/v1/project-groups/" + group
	const all = "/api/v1/project-groups"
	grant := func(action string, resources ...string) []iam.Grant {
		return []iam.Grant{platformRole(allow([]string{action}, resources...))}
	}
	runBodyGateCases(t, []bodyGateCase{
		{"write creates", grant("project_groups:write", "project_group/*"), http.MethodPost, all, `{}`, http.StatusNoContent},
		{"write on one group does not create", grant("project_groups:write", "project_group/"+group), http.MethodPost, all, `{}`, http.StatusForbidden},
		{"read does not create", grant("project_groups:read", "project_group/*"), http.MethodPost, all, `{}`, http.StatusForbidden},
		{"write on one group renames it", grant("project_groups:write", "project_group/"+group), http.MethodPatch, one, `{}`, http.StatusNoContent},
		{"write on one group deletes it", grant("project_groups:write", "project_group/"+group), http.MethodDelete, one, "", http.StatusNoContent},
		{"write on another group", grant("project_groups:write", "project_group/"+uuid.NewString()), http.MethodDelete, one, "", http.StatusForbidden},
		{"read does not rename", grant("project_groups:read", "project_group/*"), http.MethodPatch, one, `{}`, http.StatusForbidden},
		{"projects:create does not rename", grant("projects:create", "project_group/*"), http.MethodPatch, one, `{}`, http.StatusForbidden},
		{"a project role gives nothing", []iam.Grant{projectRole(uuid.NewString(), allow([]string{"*"}, "*"))}, http.MethodPatch, one, `{}`, http.StatusForbidden},
		{"everyone may ask for the list", nil, http.MethodGet, all, "", http.StatusNoContent},
	})
}
