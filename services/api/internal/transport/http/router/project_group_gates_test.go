package router

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// noGroupRoles is a lookup where nobody is in a project group.
type noGroupRoles struct{}

func (noGroupRoles) GroupRoleIDs(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}
func (noGroupRoles) GroupGrants(context.Context, string) ([]iam.GroupGrant, error) { return nil, nil }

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

// Moving a project needs projects:write on it, roles:assign for every role
// inside it, and projects:create on the group it goes to.
func TestProjectMoveGates(t *testing.T) {
	project, group, other := uuid.NewString(), uuid.NewString(), uuid.NewString()
	inside := []string{"project/" + project, "project/" + project + "/*"}
	write := allow([]string{"projects:write"}, inside...)
	assign := allow([]string{"roles:assign"}, inside...)
	admin := projectRole(project, write, assign)
	intoGroup := platformRole(allow([]string{"projects:create"}, "project_group/"+group))
	target := "/api/v1/projects/" + project + "/group"
	into, out := `{"project_group_id":"`+group+`"}`, `{"project_group_id":null}`

	runBodyGateCases(t, []bodyGateCase{
		{"every rule holds", []iam.Grant{admin, intoGroup}, http.MethodPut, target, into, http.StatusNoContent},
		{"taking out needs no group", []iam.Grant{admin}, http.MethodPut, target, out, http.StatusNoContent},
		{"edits the project but assigns no role", []iam.Grant{projectRole(project, write), intoGroup}, http.MethodPut, target, into, http.StatusForbidden},
		{"edits the project but assigns no role, out", []iam.Grant{projectRole(project, write)}, http.MethodPut, target, out, http.StatusForbidden},
		{"assigns all roles but one", []iam.Grant{projectRole(project, write, assign,
			deny([]string{"roles:assign"}, "project/"+project+"/role/"+uuid.NewString())), intoGroup}, http.MethodPut, target, into, http.StatusForbidden},
		{"assigns only one role", []iam.Grant{projectRole(project, write,
			allow([]string{"roles:assign"}, "project/"+project+"/role/"+uuid.NewString())), intoGroup}, http.MethodPut, target, into, http.StatusForbidden},
		{"assigns roles of another project", []iam.Grant{projectRole(project, write), projectRole(other, assign), intoGroup}, http.MethodPut, target, into, http.StatusForbidden},
		{"assigns roles but may not edit the project", []iam.Grant{projectRole(project, assign), intoGroup}, http.MethodPut, target, into, http.StatusForbidden},
		{"no right on the target group", []iam.Grant{admin}, http.MethodPut, target, into, http.StatusForbidden},
		{"a right on another group", []iam.Grant{admin, platformRole(allow([]string{"projects:create"}, "project_group/"+other))}, http.MethodPut, target, into, http.StatusForbidden},
		{"projects:create without groups", []iam.Grant{admin, platformRole(allow([]string{"projects:create"}, "project"))}, http.MethodPut, target, into, http.StatusForbidden},
		{"a project role cannot give the group right", []iam.Grant{admin,
			projectRole(project, allow([]string{"projects:create"}, "project_group/"+group, "project_group/*"))}, http.MethodPut, target, into, http.StatusForbidden},
		{"a differently cased key is the same key", []iam.Grant{admin}, http.MethodPut, target, `{"Project_Group_ID":"` + group + `"}`, http.StatusForbidden},
		{"the last of two keys counts", []iam.Grant{admin}, http.MethodPut, target, `{"project_group_id":null,"project_group_id":"` + group + `"}`, http.StatusForbidden},
		// The handler answers these with 400.
		{"a body that does not decode names no group", []iam.Grant{admin}, http.MethodPut, target, `{"project_group_id":"x"}`, http.StatusNoContent},
		{"but the project rules still hold", []iam.Grant{projectRole(project, write)}, http.MethodPut, target, `{"project_group_id":"x"}`, http.StatusForbidden},
	})
}

// Creating a project is authorized where it goes: on the group it names, or on
// "project" without one. Neither right gives the other.
func TestProjectCreateGates(t *testing.T) {
	group := uuid.NewString()
	create := func(resources ...string) []iam.Grant {
		return []iam.Grant{platformRole(allow([]string{"projects:create"}, resources...))}
	}
	const target = "/api/v1/projects"
	plain, grouped := `{"name":"P"}`, `{"name":"P","project_group_id":"`+group+`"}`
	runBodyGateCases(t, []bodyGateCase{
		{"on project, no group", create("project"), http.MethodPost, target, plain, http.StatusNoContent},
		{"on project, null group", create("project"), http.MethodPost, target, `{"name":"P","project_group_id":null}`, http.StatusNoContent},
		{"on project, in a group", create("project"), http.MethodPost, target, grouped, http.StatusForbidden},
		{"on this group, in it", create("project_group/" + group), http.MethodPost, target, grouped, http.StatusNoContent},
		{"on this group, no group", create("project_group/" + group), http.MethodPost, target, plain, http.StatusForbidden},
		{"on another group", create("project_group/" + uuid.NewString()), http.MethodPost, target, grouped, http.StatusForbidden},
		{"on every group", create("project_group/*"), http.MethodPost, target, grouped, http.StatusNoContent},
		{"on everything", create("*"), http.MethodPost, target, grouped, http.StatusNoContent},
		{"on every group but this", []iam.Grant{platformRole(allow([]string{"projects:create"}, "project_group/*"),
			deny([]string{"projects:create"}, "project_group/"+group))}, http.MethodPost, target, grouped, http.StatusForbidden},
	})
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
		{"read shows the members", grant("project_groups:read", "project_group/"+group), http.MethodGet, one + "/members", "", http.StatusNoContent},
		{"write does not show the members", grant("project_groups:write", "project_group/"+group), http.MethodGet, one + "/members", "", http.StatusForbidden},
		{"read on another group does not", grant("project_groups:read", "project_group/"+uuid.NewString()), http.MethodGet, one + "/members", "", http.StatusForbidden},
		{"projects:create does not", grant("projects:create", "project_group/*"), http.MethodGet, one + "/members", "", http.StatusForbidden},
		{"a project role does not", []iam.Grant{projectRole(uuid.NewString(), allow([]string{"*"}, "*"))}, http.MethodGet, one + "/members", "", http.StatusForbidden},
		{"everyone may ask for the list", nil, http.MethodGet, all, "", http.StatusNoContent},
	})
}

// Changing who is in a group needs project_groups:write and project_groups:read on
// it, as the answer shows a member, and roles:assign, as a role of that group, for
// every role that is given or taken.
func TestProjectGroupMemberGates(t *testing.T) {
	group, other, role, held := uuid.NewString(), uuid.NewString(), uuid.NewString(), groupRoleHeld.String()
	target := "/api/v1/project-groups/" + group + "/members/" + uuid.NewString()
	write := allow([]string{"project_groups:write", "project_groups:read"}, "project_group/"+group)
	lead := func(resources ...string) []iam.Grant {
		return []iam.Grant{platformRole(write, allow([]string{"roles:assign"}, resources...))}
	}
	in := func(group, role string) string { return "project_group/" + group + "/role/" + role }
	add, keep, remove := `{"role_ids":["`+held+`","`+role+`"]}`, `{"role_ids":["`+held+`"]}`, `{"role_ids":[]}`
	runBodyGateCases(t, []bodyGateCase{
		{"gives a role they may assign", lead(in(group, role)), http.MethodPut, target, add, http.StatusNoContent},
		{"gives any role", lead(in(group, "*")), http.MethodPut, target, add, http.StatusNoContent},
		{"everything in the group", lead("project_group/" + group + "/*"), http.MethodPut, target, remove, http.StatusNoContent},
		{"gives a role they may not assign", lead(in(group, uuid.NewString())), http.MethodPut, target, add, http.StatusForbidden},
		{"takes a role they may not assign", lead(in(group, role)), http.MethodPut, target, remove, http.StatusForbidden},
		{"takes one by leaving role_ids out", lead(in(group, role)), http.MethodPut, target, `{}`, http.StatusForbidden},
		{"swaps a role they may not take", lead(in(group, role)), http.MethodPut, target, `{"role_ids":["` + role + `"]}`, http.StatusForbidden},
		{"takes a role they may assign", lead(in(group, held)), http.MethodPut, target, remove, http.StatusNoContent},
		{"changes nothing", []iam.Grant{platformRole(write)}, http.MethodPut, target, keep, http.StatusNoContent},
		{"assigns in another group", lead(in(other, "*")), http.MethodPut, target, add, http.StatusForbidden},
		{"assigns the role platform-wide", lead("role/*"), http.MethodPut, target, add, http.StatusForbidden},
		{"assigns the role in projects", lead("project/*"), http.MethodPut, target, add, http.StatusForbidden},
		{"one role denied", []iam.Grant{platformRole(write, allow([]string{"roles:assign"}, in(group, "*")),
			deny([]string{"roles:assign"}, in(group, role)))}, http.MethodPut, target, add, http.StatusForbidden},
		{"assigns without managing the group", []iam.Grant{platformRole(allow([]string{"roles:assign"}, in(group, "*")))}, http.MethodPut, target, add, http.StatusForbidden},
		{"manages without reading the group", []iam.Grant{platformRole(allow([]string{"project_groups:write"}, "project_group/"+group),
			allow([]string{"roles:assign"}, in(group, "*")))}, http.MethodPut, target, add, http.StatusForbidden},
		{"manages another group", []iam.Grant{platformRole(allow([]string{"project_groups:write", "project_groups:read"}, "project_group/"+other),
			allow([]string{"roles:assign"}, in(group, "*")))}, http.MethodPut, target, add, http.StatusForbidden},
		{"reads the group", []iam.Grant{platformRole(allow([]string{"project_groups:read"}, "project_group/"+group),
			allow([]string{"roles:assign"}, in(group, "*")))}, http.MethodPut, target, add, http.StatusForbidden},
		{"a project role gives nothing", []iam.Grant{projectRole(uuid.NewString(), allow([]string{"*"}, "*"))}, http.MethodPut, target, add, http.StatusForbidden},
		// The handler answers this with 400.
		{"a body that does not decode", []iam.Grant{platformRole(write)}, http.MethodPut, target, `{"role_ids":["x"]}`, http.StatusNoContent},
	})
}

// The roles an account holds in a project group count on every route that lets
// the caller act as it, one of each kind here, whether or not the group has a
// project yet.
func TestAccountChangesNeedControlOfItsGroupRoles(t *testing.T) {
	account, project := groupAccount.String(), "/api/v1/projects/"+uuid.NewString()
	everythingElse := platformRole(allow([]string{"*"}, "*"), deny([]string{"roles:assign"}, "*"))
	assign := platformRole(allow([]string{"roles:assign"}, "project_group/"+heldGroup.String()+"/role/"+groupRoleHeld.String()))
	routes := [][3]string{
		{http.MethodPatch, "/api/v1/admin/users/" + account + "/password", `{}`},
		{http.MethodPatch, "/api/v1/admin/users/" + account, `{"email":"a@b.co"}`},
		{http.MethodPost, "/api/v1/admin/service-accounts/" + account + "/api-keys", `{}`},
	}
	for _, agent := range []string{"/api/v1/admin/agents/" + account, project + "/agents/" + account} {
		routes = append(routes,
			[3]string{http.MethodPatch, agent, `{"allowed_project_ids":null}`},
			[3]string{http.MethodPost, agent + "/mcp-agent-key", ``},
			[3]string{http.MethodPost, agent + "/acp-bridge-token", ``},
			[3]string{http.MethodPost, agent + "/mcp-servers", `{}`},
			[3]string{http.MethodPost, agent + "/skills", `{}`},
			[3]string{http.MethodPost, agent + "/env-vars", `{}`})
	}
	var cases []bodyGateCase
	for _, r := range routes {
		stranger := strings.ReplaceAll(r[1], account, uuid.NewString())
		cases = append(cases,
			bodyGateCase{"no right on the role: " + r[0] + " " + r[1], []iam.Grant{everythingElse}, r[0], r[1], r[2], http.StatusForbidden},
			bodyGateCase{"may assign it: " + r[0] + " " + r[1], []iam.Grant{everythingElse, assign}, r[0], r[1], r[2], http.StatusNoContent},
			bodyGateCase{"in no group: " + r[0] + " " + r[1], []iam.Grant{everythingElse}, r[0], stranger, r[2], http.StatusNoContent})
	}
	runBodyGateCases(t, cases)
}
