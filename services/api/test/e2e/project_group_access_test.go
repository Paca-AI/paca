package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/bootstrap/defaultroles"
	"github.com/Paca-AI/api/internal/events"
)

const adminRolesPath = "/api/v1/admin/roles"

func groupMemberPath(group string, account uuid.UUID) string {
	return groupsPath + "/" + group + "/members/" + account.String()
}

func roleSet(ids ...string) map[string]any {
	if ids == nil {
		ids = []string{}
	}
	return map[string]any{"role_ids": ids}
}

// groupActivity returns the members the activity log was told came or went with a
// group, as "topic project role". projects maps ids to names; no entry of theirs
// may contain secret.
func groupActivity(t *testing.T, env *e2eEnv, projects map[string]string, secret string) []string {
	t.Helper()
	entries, err := env.redisClient.XRange(env.ctx, events.StreamActivities, "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, entry := range entries {
		project, ok := projects[fmt.Sprint(entry.Values["project_id"])]
		if !ok {
			continue // of another test
		}
		raw := fmt.Sprint(entry.Values["payload"])
		if strings.Contains(raw, secret) {
			t.Errorf("an entry of %s names the group: %s", project, raw)
		}
		var payload struct {
			ViaGroup bool   `json:"via_group"`
			RoleName string `json:"role_name"`
		}
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.ViaGroup {
			out = append(out, fmt.Sprint(entry.Values["type"], " ", project, " ", payload.RoleName))
		}
	}
	return out
}

func projectNames(t *testing.T, env *e2eEnv, client *http.Client) []string {
	t.Helper()
	names := namesOf(itemsOf(t, mustDoJSON(t, env, client, http.MethodGet, "/api/v1/projects", nil, http.StatusOK), "items"))
	slices.Sort(names)
	return names
}

// One session throughout: what somebody may see follows their groups from one
// request to the next.
func TestE2EProjectGroupAccess_FollowsTheGroup(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	group, other := createGroup(t, env, owner, "Secret Clients"), createGroup(t, env, owner, "Other")
	one, two := createProjectIn(t, env, owner, "One", group), createProjectIn(t, env, owner, "Two", group)
	createProject(t, env, owner, "Outside")
	member := createRole(t, env, owner, adminRolesPath, "Group member",
		policyOf(allow([]string{"projects:read", "tasks:read", "tasks:write", "project.members:read"}, "project/*", "project/*/*")))
	reader := createRole(t, env, owner, adminRolesPath, "Group reader", policyOf(allow([]string{"projects:read"}, "project/*")))
	user := newUser(t, env, "colleague")
	client := newLoggedInClient(t, env, "colleague", rulesPassword)
	path := groupMemberPath(group, user)
	project := func(id string) string { return "/api/v1/projects/" + id }
	expectProjects := func(what string, want ...string) {
		t.Helper()
		if got := projectNames(t, env, client); !slices.Equal(got, want) {
			t.Errorf("%s: projects = %v, want %v", what, got, want)
		}
	}
	expectProjects("before")
	expectStatus(t, env, client, http.MethodGet, project(one), nil, http.StatusForbidden)

	set := assertDataMap(t, mustDoJSON(t, env, owner, http.MethodPut, path, roleSet(member), http.StatusOK))
	if set["account_id"] != user.String() || set["type"] != "human" || set["name"] != "colleague" || set["username"] != "colleague" || set["limited_by_allowlist"] != false ||
		!slices.Equal(namesOf(itemsOf(t, envelope{Data: set}, "roles")), []string{"Group member"}) {
		t.Errorf("member = %v", set)
	}
	expectProjects("joined", "One", "Two")
	mustDoJSON(t, env, client, http.MethodGet, project(one), nil, http.StatusOK)
	members := itemsOf(t, mustDoJSON(t, env, client, http.MethodGet, project(one)+"/members?role_id="+member, nil, http.StatusOK), "items")
	if len(members) != 1 || len(itemsOf(t, envelope{Data: members[0]}, "roles")) != 0 ||
		!slices.Equal(namesOf(itemsOf(t, envelope{Data: members[0]}, "group_roles")), []string{"Group member"}) {
		t.Errorf("the project's member list = %v", members)
	}

	// A project created in the group, and one that leaves it.
	three := createProjectIn(t, env, owner, "Three", group)
	mustDoJSON(t, env, client, http.MethodGet, project(three), nil, http.StatusOK)
	mustDoJSON(t, env, owner, http.MethodPut, project(two)+"/group", moveTo(other), http.StatusOK)
	expectStatus(t, env, client, http.MethodGet, project(two), nil, http.StatusForbidden)
	expectProjects("moved away", "One", "Three")
	mustDoJSON(t, env, owner, http.MethodPut, project(two)+"/group", moveTo(group), http.StatusOK)
	mustDoJSON(t, env, client, http.MethodGet, project(two), nil, http.StatusOK)

	// Another role applies at once too.
	mustDoJSON(t, env, client, http.MethodGet, project(one)+"/tasks", nil, http.StatusOK)
	mustDoJSON(t, env, owner, http.MethodPut, path, roleSet(reader), http.StatusOK)
	expectStatus(t, env, client, http.MethodGet, project(one)+"/tasks", nil, http.StatusForbidden)
	mustDoJSON(t, env, client, http.MethodGet, project(one), nil, http.StatusOK)

	mustDoJSON(t, env, owner, http.MethodPut, path, roleSet(), http.StatusNoContent)
	for _, id := range []string{one, two, three} {
		expectStatus(t, env, client, http.MethodGet, project(id), nil, http.StatusForbidden)
	}
	expectProjects("left")
	mustDoJSON(t, env, owner, http.MethodPut, path, roleSet(), http.StatusNoContent)

	// One entry for every time they came to a project or left it, not for the
	// change of role in between.
	want := []string{
		"member.added One Group member", "member.added Two Group member", "member.added Three Group member",
		"member.removed Two Group member", "member.added Two Group member",
		"member.removed One Group reader", "member.removed Two Group reader", "member.removed Three Group reader",
	}
	got := groupActivity(t, env, map[string]string{one: "One", two: "Two", three: "Three"}, "Secret Clients")
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("activity = %v, want %v", got, want)
	}
}

// A group lead hands out the roles their roles:assign names, in their group. A
// project's admin has no say in its group, however they became one.
func TestE2EProjectGroupAccess_WhoMayGiveIt(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	group, other := createGroup(t, env, owner, "Led"), createGroup(t, env, owner, "Not Led")
	project := createProjectIn(t, env, owner, "Project", group)
	everything := policyOf(allow([]string{"*"}, "project/*", "project/*/*"))
	mayGive := createRole(t, env, owner, adminRolesPath, "May give", policyOf(allow([]string{"projects:read"}, "project/*")))
	mayNot := createRole(t, env, owner, adminRolesPath, "May not give", everything)
	createRole(t, env, owner, adminRolesPath, "LEAD", policyOf(
		allow([]string{"project_groups:read", "project_groups:write"}, "project_group/"+group),
		allow([]string{"roles:assign"}, "project_group/"+group+"/role/"+mayGive)))
	newUser(t, env, "lead", "LEAD")
	lead := newLoggedInClient(t, env, "lead", rulesPassword)
	user, holder := newUser(t, env, "someone"), newUser(t, env, "holder")
	mustDoJSON(t, env, owner, http.MethodPut, groupMemberPath(group, holder), roleSet(mayNot), http.StatusOK)

	mustDoJSON(t, env, lead, http.MethodPut, groupMemberPath(group, user), roleSet(mayGive), http.StatusOK)
	expectStatus(t, env, lead, http.MethodPut, groupMemberPath(group, user), roleSet(mayNot), http.StatusForbidden)
	expectStatus(t, env, lead, http.MethodPut, groupMemberPath(group, user), roleSet(mayGive, mayNot), http.StatusForbidden)
	expectStatus(t, env, lead, http.MethodPut, groupMemberPath(group, holder), roleSet(), http.StatusForbidden)
	expectStatus(t, env, lead, http.MethodPut, groupMemberPath(group, holder), map[string]any{}, http.StatusForbidden)
	mustDoJSON(t, env, lead, http.MethodPut, groupMemberPath(group, holder), roleSet(mayGive, mayNot), http.StatusOK)
	expectStatus(t, env, lead, http.MethodPut, groupMemberPath(other, user), roleSet(mayGive), http.StatusForbidden)
	expectStatus(t, env, lead, http.MethodGet, groupsPath+"/"+other+"/members", nil, http.StatusForbidden)
	if got := namesOf(itemsOf(t, mustDoJSON(t, env, lead, http.MethodGet, groupsPath+"/"+group+"/members", nil, http.StatusOK), "items")); !slices.Equal(got, []string{"holder", "someone"}) {
		t.Errorf("members = %v", got)
	}
	mustDoJSON(t, env, lead, http.MethodPut, groupMemberPath(group, user), roleSet(), http.StatusNoContent)

	direct := newUser(t, env, "direct")
	addMember(t, env, owner, project, direct, builtinProjectRole(t, env, project, defaultroles.ProjectAdmin))
	unknown := uuid.NewString()
	for _, name := range []string{"direct", "holder"} { // holder administers the project through the group
		client := newLoggedInClient(t, env, name, rulesPassword)
		mustDoJSON(t, env, client, http.MethodPatch, "/api/v1/projects/"+project, map[string]any{"description": name}, http.StatusOK)
		for _, id := range []string{group, unknown} {
			base := groupsPath + "/" + id
			expectStatus(t, env, client, http.MethodPatch, base, map[string]any{"name": "x"}, http.StatusForbidden)
			expectStatus(t, env, client, http.MethodDelete, base, nil, http.StatusForbidden)
			expectStatus(t, env, client, http.MethodGet, base+"/members", nil, http.StatusForbidden)
			expectStatus(t, env, client, http.MethodPut, base+"/members/"+user.String(), roleSet(mayGive), http.StatusForbidden)
			expectStatus(t, env, client, http.MethodPut, base+"/members/"+direct.String(), roleSet(), http.StatusForbidden)
		}
		expectStatus(t, env, client, http.MethodPost, groupsPath, map[string]any{"name": "x"}, http.StatusForbidden)
	}
}

// What is refused, and that no answer a project's admin gets names the group.
func TestE2EProjectGroupAccess_Refusals(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	const secret = "Secret Clients"
	group := createGroup(t, env, owner, secret)
	project := createProjectIn(t, env, owner, "Project", group)
	base := "/api/v1/projects/" + project
	role := createRole(t, env, owner, adminRolesPath, "Through the group", policyOf(allow([]string{"projects:read"}, "project/*")))
	ofProject := builtinProjectRole(t, env, project, defaultroles.ProjectAdmin)
	user := newUser(t, env, "member")
	addMember(t, env, owner, project, newUser(t, env, "padmin"), ofProject)
	admin := newLoggedInClient(t, env, "padmin", rulesPassword)
	path := groupMemberPath(group, user)

	for _, tc := range []struct {
		name, path string
		body       any
		status     int
		code       string
	}{
		{"a role of one project", path, roleSet(ofProject), http.StatusUnprocessableEntity, "ROLE_NOT_ATTACHABLE"},
		{"an unknown role", path, roleSet(uuid.NewString()), http.StatusUnprocessableEntity, "ROLE_NOT_ATTACHABLE"},
		{"an unknown account", groupMemberPath(group, uuid.New()), roleSet(role), http.StatusNotFound, "USER_NOT_FOUND"},
		{"an unknown group", groupMemberPath(uuid.NewString(), user), roleSet(role), http.StatusNotFound, "PROJECT_GROUP_NOT_FOUND"},
		{"no role_ids", path, map[string]any{}, http.StatusBadRequest, "BAD_REQUEST"},
	} {
		if out := mustDoJSON(t, env, owner, http.MethodPut, tc.path, tc.body, tc.status); out.ErrorCode != tc.code {
			t.Errorf("%s: %q, want %q", tc.name, out.ErrorCode, tc.code)
		}
	}
	if out := mustDoJSON(t, env, owner, http.MethodGet, groupsPath+"/"+uuid.NewString()+"/members", nil, http.StatusNotFound); out.ErrorCode != "PROJECT_GROUP_NOT_FOUND" {
		t.Errorf("members of an unknown group: %q", out.ErrorCode)
	}

	mustDoJSON(t, env, owner, http.MethodPut, path, roleSet(role), http.StatusOK)
	var memberID string
	if err := env.db.GetContext(env.ctx, &memberID, `SELECT id FROM project_members WHERE project_id = $1 AND account_id = $2`, project, user); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path string
		body         any
		status       int
		code         string
	}{
		{http.MethodGet, base + "/members", nil, http.StatusOK, ""},
		{http.MethodDelete, base + "/members/" + memberID, nil, http.StatusConflict, "PROJECT_MEMBER_FROM_GROUP"},
		{http.MethodPost, base + "/members", map[string]any{"user_id": user, "role_ids": []string{ofProject}}, http.StatusConflict, "PROJECT_MEMBER_ALREADY_ADDED"},
		{http.MethodPut, base + "/members/" + memberID + "/roles", roleSet(ofProject), http.StatusOK, ""},
		{http.MethodPut, base + "/members/" + memberID + "/roles", roleSet(), http.StatusOK, ""},
		{http.MethodGet, base + "/roles", nil, http.StatusOK, ""},
		{http.MethodGet, base + "/activities", nil, http.StatusOK, ""},
	} {
		out := mustDoJSON(t, env, admin, tc.method, tc.path, tc.body, tc.status)
		raw, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		if out.ErrorCode != tc.code || strings.Contains(string(raw), secret) || strings.Contains(string(raw), group) {
			t.Errorf("%s %s: %s", tc.method, tc.path, raw)
		}
	}
	// The member kept the group's role through all of that.
	mustDoJSON(t, env, newLoggedInClient(t, env, "member", rulesPassword), http.MethodGet, base, nil, http.StatusOK)

	if out := mustDoJSON(t, env, owner, http.MethodDelete, groupsPath+"/"+group, nil, http.StatusConflict); out.ErrorCode != "PROJECT_GROUP_HAS_MEMBERS" {
		t.Errorf("deleting the group: %q", out.ErrorCode)
	}
	if out := mustDoJSON(t, env, owner, http.MethodDelete, adminRolesPath+"/"+role, nil, http.StatusConflict); out.ErrorCode != "ROLE_USED_BY_PROJECT_GROUP" {
		t.Errorf("deleting the role: %q", out.ErrorCode)
	}
	mustDoJSON(t, env, owner, http.MethodPut, path, roleSet(), http.StatusNoContent)
	mustDoJSON(t, env, owner, http.MethodDelete, groupsPath+"/"+group, nil, http.StatusNoContent)
}

// An agent joins the projects its allow-list names, and only somebody who could
// give it the group's roles there may widen the list.
func TestE2EProjectGroupAccess_AgentAllowlist(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	group := createGroup(t, env, owner, "Group")
	one := createProjectIn(t, env, owner, "One", group)
	two := createProjectIn(t, env, owner, "Two", group)
	role := createRole(t, env, owner, adminRolesPath, "Agent role", policyOf(allow([]string{"projects:read"}, "project/*")))
	agentPath := "/api/v1/admin/agents"
	id := createdID(t, mustDoJSON(t, env, owner, http.MethodPost, agentPath, map[string]any{
		"name": "Bot", "handle": "bot", "agent_type": "llm", "llm_provider": "openai", "llm_model": "gpt-4o", "llm_api_key": "sk-test",
	}, http.StatusCreated))
	agentPath += "/" + id
	mustDoJSON(t, env, owner, http.MethodPut, agentPath+"/roles", roleSet(), http.StatusOK)
	mustDoJSON(t, env, owner, http.MethodPatch, agentPath, map[string]any{"allowed_project_ids": []string{}}, http.StatusOK)
	in := func() []string {
		t.Helper()
		var names []string
		if err := env.db.SelectContext(env.ctx, &names, `SELECT p.name FROM project_members pm JOIN projects p ON p.id = pm.project_id
			WHERE pm.account_id = $1 AND pm.deleted_at IS NULL ORDER BY p.name`, id); err != nil {
			t.Fatal(err)
		}
		return names
	}

	set := assertDataMap(t, mustDoJSON(t, env, owner, http.MethodPut, groupsPath+"/"+group+"/members/"+id, roleSet(role), http.StatusOK))
	if set["type"] != "agent" || set["username"] != "bot" || set["limited_by_allowlist"] != true || len(in()) != 0 {
		t.Errorf("member = %v, in %v", set, in())
	}

	createRole(t, env, owner, adminRolesPath, "AGENT_EDITOR", policyOf(allow([]string{"agents:read", "agents:write"}, "agent", "agent/*")))
	newUser(t, env, "editor", "AGENT_EDITOR")
	editor := newLoggedInClient(t, env, "editor", rulesPassword)
	expectStatus(t, env, editor, http.MethodPatch, agentPath, map[string]any{"allowed_project_ids": nil}, http.StatusForbidden)
	if len(in()) != 0 {
		t.Errorf("the refused change let the agent into %v", in())
	}

	mustDoJSON(t, env, owner, http.MethodPatch, agentPath, map[string]any{"allowed_project_ids": []string{one}}, http.StatusOK)
	if got := in(); !slices.Equal(got, []string{"One"}) {
		t.Errorf("in %v", got)
	}
	mustDoJSON(t, env, owner, http.MethodPatch, agentPath, map[string]any{"allowed_project_ids": nil}, http.StatusOK)
	if got := in(); !slices.Equal(got, []string{"One", "Two"}) {
		t.Errorf("in %v", got)
	}
	want := []string{"member.added One Agent role", "member.added Two Agent role"}
	if got := groupActivity(t, env, map[string]string{one: "One", two: "Two"}, group); !slices.Equal(got, want) {
		t.Errorf("activity = %v, want %v", got, want)
	}

	// Deleting it in one project takes it out of the group and the other project.
	mustDoJSON(t, env, owner, http.MethodDelete, "/api/v1/projects/"+one+"/agents/"+id, nil, http.StatusOK)
	members := itemsOf(t, mustDoJSON(t, env, owner, http.MethodGet, groupsPath+"/"+group+"/members", nil, http.StatusOK), "items")
	if got := in(); len(got) != 0 || len(members) != 0 {
		t.Errorf("the deleted agent is still in %v, group members %v", got, members)
	}
}

// Whoever can act as an account gets what its groups give it in the projects they
// have, get later, or an agent's allow-list hides today. Without a right to give
// it those roles, nobody touches its credentials or its setup.
func TestE2EProjectGroupAccess_ControlCountsEveryGroupRole(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	role := createRole(t, env, owner, adminRolesPath, "Agent role", policyOf(allow([]string{"projects:read"}, "project/*")))
	empty, hidden := createGroup(t, env, owner, "Empty"), createGroup(t, env, owner, "Hidden")
	createProjectIn(t, env, owner, "Not in the list", hidden)

	manage := allow([]string{"agents:read", "agents:write", "users:read", "users:write"}, "agent", "agent/*", "user", "user/*")
	workspace := allow([]string{"roles:assign"}, "role/*") // for the default role of a person
	createRole(t, env, owner, adminRolesPath, "MANAGER", policyOf(manage, workspace))
	createRole(t, env, owner, adminRolesPath, "LEAD", policyOf(manage, workspace,
		allow([]string{"roles:assign"}, "project_group/"+empty+"/role/"+role, "project_group/"+hidden+"/role/"+role)))
	newUser(t, env, "manager", "MANAGER")
	newUser(t, env, "lead", "LEAD")
	manager, lead := newLoggedInClient(t, env, "manager", rulesPassword), newLoggedInClient(t, env, "lead", rulesPassword)

	agent := func(handle string) string {
		t.Helper()
		path := "/api/v1/admin/agents"
		id := createdID(t, mustDoJSON(t, env, owner, http.MethodPost, path, map[string]any{
			"name": handle, "handle": handle, "agent_type": "acp", "acp_provider": "claude-code",
		}, http.StatusCreated))
		path += "/" + id
		mustDoJSON(t, env, owner, http.MethodPut, path+"/roles", roleSet(), http.StatusOK)
		mustDoJSON(t, env, owner, http.MethodPatch, path, map[string]any{"allowed_project_ids": []string{}}, http.StatusOK)
		return id
	}
	changes := func(id string) []struct {
		method, path string
		body         any
		ok           int
	} {
		path := "/api/v1/admin/agents/" + id
		return []struct {
			method, path string
			body         any
			ok           int
		}{
			{http.MethodPost, path + "/mcp-agent-key", nil, http.StatusOK},
			{http.MethodPatch, path, map[string]any{"allowed_project_ids": nil}, http.StatusOK},
		}
	}
	for _, group := range []string{empty, hidden} {
		id := agent("bot-" + group[:8])
		mustDoJSON(t, env, owner, http.MethodPut, groupsPath+"/"+group+"/members/"+id, roleSet(role), http.StatusOK)
		for _, c := range changes(id) {
			expectStatus(t, env, manager, c.method, c.path, c.body, http.StatusForbidden)
		}
		for _, c := range changes(id) {
			mustDoJSON(t, env, lead, c.method, c.path, c.body, c.ok)
		}
	}
	for _, c := range changes(agent("free")) { // in no group: as before
		mustDoJSON(t, env, manager, c.method, c.path, c.body, c.ok)
	}

	member, stranger := newUser(t, env, "member"), newUser(t, env, "stranger")
	mustDoJSON(t, env, owner, http.MethodPut, groupMemberPath(empty, member), roleSet(role), http.StatusOK)
	password := func(id string) string { return "/api/v1/admin/users/" + id + "/password" }
	body := map[string]any{"new_password": "Another-Passw0rd!"}
	expectStatus(t, env, manager, http.MethodPatch, password(member.String()), body, http.StatusForbidden)
	expectStatus(t, env, lead, http.MethodPatch, password(member.String()), body, http.StatusNoContent)
	expectStatus(t, env, manager, http.MethodPatch, password(stranger.String()), body, http.StatusNoContent)
}
