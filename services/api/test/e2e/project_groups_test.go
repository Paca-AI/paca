package e2e_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/bootstrap/defaultroles"
)

const groupsPath = "/api/v1/project-groups"

func createGroup(t *testing.T, env *e2eEnv, client *http.Client, name string) string {
	t.Helper()
	return createdID(t, mustDoJSON(t, env, client, http.MethodPost, groupsPath, map[string]any{"name": name}, http.StatusCreated))
}

func createProjectIn(t *testing.T, env *e2eEnv, client *http.Client, name, groupID string) string {
	t.Helper()
	return createdID(t, mustDoJSON(t, env, client, http.MethodPost, "/api/v1/projects",
		map[string]any{"name": name, "project_group_id": groupID}, http.StatusCreated))
}

func moveTo(groupID any) map[string]any { return map[string]any{"project_group_id": groupID} }

// itemsOf returns the objects listed under key.
func itemsOf(t *testing.T, out envelope, key string) []map[string]any {
	t.Helper()
	raw, ok := assertDataMap(t, out)[key].([]any)
	if !ok {
		t.Fatalf("no %s in %v", key, out.Data)
	}
	items := make([]map[string]any, len(raw))
	for i, v := range raw {
		items[i], _ = v.(map[string]any)
	}
	return items
}

func namesOf(items []map[string]any) []string {
	names := make([]string, len(items))
	for i, item := range items {
		names[i], _ = item["name"].(string)
	}
	return names
}

// An external user, even one who administers their own project, never learns of
// a group they have no project in, neither from a list nor from an error. (The
// activity entry of a move is covered in service/project.)
func TestE2EProjectGroups_NoLeakToOutsiders(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)

	secret, shared := createGroup(t, env, owner, "Secret Clients"), createGroup(t, env, owner, "Shared Work")
	mine := createProjectIn(t, env, owner, "Mine", secret)
	theirs := createProjectIn(t, env, owner, "Theirs", secret)
	createProjectIn(t, env, owner, "Also Theirs", shared)
	base := "/api/v1/projects/" + mine

	// The project leaves the secret group before the external user joins.
	mustDoJSON(t, env, owner, http.MethodPut, base+"/group", moveTo(shared), http.StatusOK)
	createRole(t, env, owner, "/api/v1/admin/roles", "EXTERNAL", policyOf(allow([]string{"projects:create"}, "project")))
	external := newUser(t, env, "external", "EXTERNAL")
	memberID := addMember(t, env, owner, mine, external, builtinProjectRole(t, env, mine, defaultroles.ProjectAdmin))
	client := newLoggedInClient(t, env, "external", rulesPassword)

	unknown := uuid.NewString()
	bodies := map[string]string{}
	for _, tc := range []struct {
		method, path string
		body         any
		want         int
	}{
		{http.MethodGet, groupsPath, nil, http.StatusOK},
		{http.MethodPost, groupsPath, map[string]any{"name": "Secret Clients"}, http.StatusForbidden},
		{http.MethodPatch, groupsPath + "/" + secret, map[string]any{"name": "x"}, http.StatusForbidden},
		{http.MethodPatch, groupsPath + "/" + unknown, map[string]any{"name": "x"}, http.StatusForbidden},
		{http.MethodDelete, groupsPath + "/" + secret, nil, http.StatusForbidden},
		{http.MethodDelete, groupsPath + "/" + unknown, nil, http.StatusForbidden},
		{http.MethodGet, "/api/v1/projects", nil, http.StatusOK},
		{http.MethodGet, "/api/v1/projects?sort=group&include=open_task_count", nil, http.StatusOK},
		{http.MethodPost, "/api/v1/projects", map[string]any{"name": "New", "project_group_id": secret}, http.StatusForbidden},
		{http.MethodPost, "/api/v1/projects", map[string]any{"name": "New", "project_group_id": unknown}, http.StatusForbidden},
		{http.MethodPut, base + "/group", moveTo(secret), http.StatusForbidden},
		{http.MethodPut, base + "/group", moveTo(unknown), http.StatusForbidden},
		{http.MethodPut, "/api/v1/projects/" + theirs + "/group", moveTo(nil), http.StatusForbidden},
		{http.MethodPut, "/api/v1/projects/" + theirs + "/star", map[string]any{"starred": true}, http.StatusForbidden},
		{http.MethodPut, "/api/v1/projects/" + theirs + "/opened", nil, http.StatusForbidden},
		{http.MethodPut, base + "/star", map[string]any{"starred": true}, http.StatusNoContent},
		{http.MethodPut, base + "/opened", nil, http.StatusNoContent},
		{http.MethodGet, "/api/v1/users/me/project-shortlist", nil, http.StatusOK},
		{http.MethodGet, base, nil, http.StatusOK},
		{http.MethodPatch, base, map[string]any{"name": "Mine Now"}, http.StatusOK},
	} {
		status, out := doJSON(t, env, client, tc.method, tc.path, tc.body)
		if status != tc.want {
			t.Errorf("%s %s: want %d, got %d (%s)", tc.method, tc.path, tc.want, status, out.Error)
		}
		out.RequestID = ""
		raw, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		for _, leak := range []string{"Secret Clients", secret, theirs} {
			if strings.Contains(string(raw), leak) {
				t.Errorf("%s %s leaks %q: %s", tc.method, tc.path, leak, raw)
			}
		}
		// A refusal for a real group reads like one for an unknown group.
		if tc.want == http.StatusForbidden {
			if bodies[string(raw)] = tc.path; len(bodies) > 1 {
				t.Errorf("%s %s: refusals differ: %v", tc.method, tc.path, bodies)
			}
		}
	}

	groups := itemsOf(t, mustDoJSON(t, env, client, http.MethodGet, groupsPath, nil, http.StatusOK), "items")
	if len(groups) != 1 || groups[0]["name"] != "Shared Work" || groups[0]["project_count"] != float64(1) || len(groups[0]["actions"].([]any)) != 0 {
		t.Errorf("groups = %v, want only the group of the own project, counting only that project", groups)
	}

	// Leaving the project ends the view of its group.
	mustDoJSON(t, env, owner, http.MethodDelete, base+"/members/"+memberID, nil, http.StatusOK)
	if left := itemsOf(t, mustDoJSON(t, env, client, http.MethodGet, groupsPath, nil, http.StatusOK), "items"); len(left) != 0 {
		t.Errorf("groups after leaving = %v", left)
	}
}

// Who may move what is covered case by case at the gate (router,
// TestProjectMoveGates); this is one of each answer against the real stack.
func TestE2EProjectGroups_Moving(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	group, other := createGroup(t, env, owner, "Group"), createGroup(t, env, owner, "Other")
	project := createProject(t, env, owner, "Moving")
	base := "/api/v1/projects/" + project
	createRole(t, env, owner, "/api/v1/admin/roles", "INTO_GROUPS", policyOf(allow([]string{"projects:create"}, "project_group/*")))
	edits := createRole(t, env, owner, base+"/roles", "Edits", policyOf(allow([]string{"projects:read", "projects:write"}, "project/"+project)))
	addMember(t, env, owner, project, newUser(t, env, "lead", "INTO_GROUPS"), builtinProjectRole(t, env, project, defaultroles.ProjectAdmin))
	addMember(t, env, owner, project, newUser(t, env, "editor", "INTO_GROUPS"), edits)
	lead, editor := newLoggedInClient(t, env, "lead", rulesPassword), newLoggedInClient(t, env, "editor", rulesPassword)
	expectGroup := func(want any) {
		t.Helper()
		if got := assertDataMap(t, mustDoJSON(t, env, owner, http.MethodGet, base, nil, http.StatusOK))["project_group_id"]; got != want {
			t.Errorf("project_group_id = %v, want %v", got, want)
		}
	}

	if got := assertDataMap(t, mustDoJSON(t, env, lead, http.MethodPut, base+"/group", moveTo(group), http.StatusOK))["project_group_id"]; got != group {
		t.Errorf("moved to %v, want %v", got, group)
	}
	mustDoJSON(t, env, editor, http.MethodPut, base+"/group", moveTo(other), http.StatusForbidden)
	expectGroup(group)
	unknown := uuid.NewString()
	for _, out := range []envelope{
		mustDoJSON(t, env, lead, http.MethodPut, base+"/group", moveTo(unknown), http.StatusNotFound),
		mustDoJSON(t, env, lead, http.MethodPost, "/api/v1/projects", map[string]any{"name": "New", "project_group_id": unknown}, http.StatusNotFound),
	} {
		if out.ErrorCode != "PROJECT_GROUP_NOT_FOUND" {
			t.Errorf("unknown group: %q", out.ErrorCode)
		}
	}
	expectStatus(t, env, lead, http.MethodPut, base+"/group", map[string]any{}, http.StatusBadRequest)
	expectStatus(t, env, owner, http.MethodPut, "/api/v1/projects/"+unknown+"/group", moveTo(group), http.StatusNotFound)

	// An edit of the project does not move it.
	mustDoJSON(t, env, owner, http.MethodPatch, base, map[string]any{"name": "Edited", "project_group_id": other}, http.StatusOK)
	expectGroup(group)
	mustDoJSON(t, env, lead, http.MethodPut, base+"/group", moveTo(nil), http.StatusOK)
	expectGroup(nil)
}

func TestE2EProjectGroups_Managing(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	seedUser(t, env, "manager", rulesPassword, "Manager")
	assignPlatformRole(t, env, "manager", "ADMIN")
	admin := newLoggedInClient(t, env, "manager", rulesPassword)

	created := assertDataMap(t, mustDoJSON(t, env, admin, http.MethodPost, groupsPath, map[string]any{"name": "  beta "}, http.StatusCreated))
	beta, _ := created["id"].(string)
	if created["name"] != "beta" || created["project_count"] != float64(0) || len(created["actions"].([]any)) != 4 {
		t.Errorf("created = %v", created)
	}
	alpha := createGroup(t, env, admin, "Zulu")
	for _, name := range []any{"", "   ", strings.Repeat("x", 101)} {
		if out := mustDoJSON(t, env, admin, http.MethodPost, groupsPath, map[string]any{"name": name}, http.StatusBadRequest); out.ErrorCode != "PROJECT_GROUP_NAME_INVALID" {
			t.Errorf("name %q: %q", name, out.ErrorCode)
		}
	}
	renamed := assertDataMap(t, mustDoJSON(t, env, admin, http.MethodPatch, groupsPath+"/"+alpha, map[string]any{"name": "Alpha"}, http.StatusOK))
	if renamed["id"] != alpha || renamed["name"] != "Alpha" {
		t.Errorf("renamed = %v", renamed)
	}

	inBeta := createProjectIn(t, env, owner, "One", beta)
	createProject(t, env, owner, "Two")
	createProjectIn(t, env, owner, "Three", alpha)
	if got := namesOf(itemsOf(t, mustDoJSON(t, env, admin, http.MethodGet, groupsPath, nil, http.StatusOK), "items")); !slices.Equal(got, []string{"Alpha", "beta"}) {
		t.Errorf("groups = %v", got)
	}
	list := func(query string) []string {
		t.Helper()
		return namesOf(itemsOf(t, mustDoJSON(t, env, owner, http.MethodGet, "/api/v1/projects"+query, nil, http.StatusOK), "items"))
	}
	if got := list("?sort=group"); !slices.Equal(got, []string{"Three", "One", "Two"}) {
		t.Errorf("by group = %v", got)
	}
	if got := append(list("?sort=group&page_size=2"), list("?sort=group&page_size=2&page=2")...); !slices.Equal(got, []string{"Three", "One", "Two"}) {
		t.Errorf("by group, paged = %v", got)
	}
	if got := list(""); !slices.Equal(got, []string{"One", "Two", "Three"}) {
		t.Errorf("default order = %v", got)
	}

	mustDoJSON(t, env, admin, http.MethodDelete, groupsPath+"/"+beta, nil, http.StatusNoContent)
	if got := assertDataMap(t, mustDoJSON(t, env, owner, http.MethodGet, "/api/v1/projects/"+inBeta, nil, http.StatusOK))["project_group_id"]; got != nil {
		t.Errorf("project_group_id after the delete = %v", got)
	}
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		if out := mustDoJSON(t, env, admin, method, groupsPath+"/"+beta, map[string]any{"name": "x"}, http.StatusNotFound); out.ErrorCode != "PROJECT_GROUP_NOT_FOUND" {
			t.Errorf("%s a deleted group: %q", method, out.ErrorCode)
		}
	}
}

func TestE2EProjectShortlistAndOpenTasks(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	userID := newUser(t, env, "reader")
	reader := newLoggedInClient(t, env, "reader", rulesPassword)

	projects, memberIDs := map[string]string{}, map[string]string{}
	for _, name := range []string{"Starred", "Opened", "Lost", "Deleted", "Hidden Tasks"} {
		id := createProject(t, env, owner, name)
		projects[name] = id
		role := builtinProjectRole(t, env, id, "Viewer")
		if name == "Hidden Tasks" {
			role = createRole(t, env, owner, "/api/v1/projects/"+id+"/roles", "No tasks", policyOf(allow([]string{"projects:read"}, "project/"+id)))
		}
		memberIDs[name] = addMember(t, env, owner, id, userID, role)
		mustDoJSON(t, env, owner, http.MethodPost, "/api/v1/projects/"+id+"/tasks", map[string]any{"title": "open"}, http.StatusCreated)
	}
	at := func(name string) string { return "/api/v1/projects/" + projects[name] }
	for _, name := range []string{"Starred", "Lost", "Deleted"} {
		mustDoJSON(t, env, reader, http.MethodPut, at(name)+"/star", map[string]any{"starred": true}, http.StatusNoContent)
	}
	for _, name := range []string{"Starred", "Opened", "Lost"} {
		mustDoJSON(t, env, reader, http.MethodPut, at(name)+"/opened", nil, http.StatusNoContent)
	}
	expectStatus(t, env, reader, http.MethodPut, at("Starred")+"/star", map[string]any{}, http.StatusBadRequest)

	mustDoJSON(t, env, owner, http.MethodDelete, at("Lost")+"/members/"+memberIDs["Lost"], nil, http.StatusOK)
	mustDoJSON(t, env, owner, http.MethodDelete, at("Deleted"), nil, http.StatusOK)
	out := mustDoJSON(t, env, reader, http.MethodGet, "/api/v1/users/me/project-shortlist", nil, http.StatusOK)
	if starred, recent := namesOf(itemsOf(t, out, "starred")), namesOf(itemsOf(t, out, "recent")); !slices.Equal(starred, []string{"Starred"}) || !slices.Equal(recent, []string{"Opened"}) {
		t.Errorf("starred %v, recent %v", starred, recent)
	}
	counted := itemsOf(t, mustDoJSON(t, env, reader, http.MethodGet, "/api/v1/users/me/project-shortlist?include=open_task_count", nil, http.StatusOK), "starred")
	if len(counted) != 1 || counted[0]["open_task_count"] != float64(1) {
		t.Errorf("starred with counts = %v", counted)
	}
	mine := mustDoJSON(t, env, owner, http.MethodGet, "/api/v1/users/me/project-shortlist", nil, http.StatusOK)
	if len(itemsOf(t, mine, "starred")) != 0 || len(itemsOf(t, mine, "recent")) != 0 {
		t.Errorf("another account's shortlist = %v", mine.Data)
	}

	counts := map[string]any{}
	for _, p := range itemsOf(t, mustDoJSON(t, env, reader, http.MethodGet, "/api/v1/projects?include=open_task_count", nil, http.StatusOK), "items") {
		if count, ok := p["open_task_count"]; ok {
			counts[p["name"].(string)] = count
		}
	}
	if len(counts) != 2 || counts["Starred"] != float64(1) || counts["Opened"] != float64(1) {
		t.Errorf("open task counts = %v, want one each where the tasks are readable", counts)
	}
}
