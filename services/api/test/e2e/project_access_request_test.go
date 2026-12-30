package e2e_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// accessNotifications returns the type, project name and actor of the caller's
// notifications, newest first.
func accessNotifications(t *testing.T, env *e2eEnv, client *http.Client) [][3]string {
	t.Helper()
	got := [][3]string{}
	for _, n := range itemsOf(t, mustDoJSON(t, env, client, http.MethodGet, "/api/v1/users/me/notifications", nil, http.StatusOK), "items") {
		name, _ := n["project_name"].(string)
		actor, _ := n["actor_username"].(string)
		if full, _ := n["actor_full_name"].(string); (full == "") != (actor == "") {
			t.Errorf("notification names its actor halfway: %v", n)
		}
		got = append(got, [3]string{n["type"].(string), name, actor})
	}
	return got
}

func TestE2EAccessRequest_AskDeclineAskApprove(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	projectID := createProject(t, env, owner, "Secret")
	project := "/api/v1/projects/" + projectID
	requests := project + "/access-requests"

	ann := newUser(t, env, "ann")
	annClient := newLoggedInClient(t, env, "ann", rulesPassword)
	viewer := newUser(t, env, "viewer")
	viewerRole := builtinProjectRole(t, env, projectID, "Viewer")
	addMember(t, env, owner, projectID, viewer, viewerRole)
	viewerClient := newLoggedInClient(t, env, "viewer", rulesPassword)

	pending := func(want ...string) {
		t.Helper()
		items := itemsOf(t, mustDoJSON(t, env, owner, http.MethodGet, requests, nil, http.StatusOK), "items")
		if len(items) != len(want) {
			t.Fatalf("pending requests: %v, want %v", items, want)
		}
		for i, q := range items {
			if q["username"] != want[i] || q["user_id"] == "" {
				t.Errorf("request %d: %v, want %s", i, q, want[i])
			}
		}
	}
	ask := func(client *http.Client) {
		t.Helper()
		mustDoJSON(t, env, client, http.MethodPost, requests, map[string]any{"message": "I review the designs"}, http.StatusNoContent)
	}

	expectStatus(t, env, annClient, http.MethodGet, project, nil, http.StatusForbidden)
	ask(annClient)
	ask(annClient)
	ask(viewerClient) // a member already
	pending("ann")
	if got := accessNotifications(t, env, owner); len(got) != 1 || got[0] != [3]string{"access_requested", "Secret", "ann"} {
		t.Errorf("owner's notifications: %v", got)
	}
	if got := accessNotifications(t, env, viewerClient); len(got) != 0 {
		t.Errorf("a viewer cannot decide, but was told: %v", got)
	}

	// Asking gives nothing by itself, and only those who manage members decide.
	expectStatus(t, env, annClient, http.MethodGet, project, nil, http.StatusForbidden)
	for _, client := range []*http.Client{annClient, viewerClient} {
		expectStatus(t, env, client, http.MethodGet, requests, nil, http.StatusForbidden)
		expectStatus(t, env, client, http.MethodDelete, requests+"/"+ann.String(), nil, http.StatusForbidden)
	}

	for range 2 { // the second finds nothing left to decline
		expectStatus(t, env, owner, http.MethodDelete, requests+"/"+ann.String(), nil, http.StatusNoContent)
	}
	pending()
	if got := accessNotifications(t, env, annClient); len(got) != 1 || got[0] != [3]string{"access_declined", "", ""} {
		t.Errorf("after declining: %v, want one that names neither the project nor who declined", got)
	}

	ask(annClient)
	pending("ann")
	addMember(t, env, owner, projectID, ann, viewerRole)
	pending()
	if got := accessNotifications(t, env, annClient); len(got) != 2 || got[0] != [3]string{"access_approved", "Secret", "owner"} {
		t.Errorf("after approving: %v", got)
	}
	expectStatus(t, env, annClient, http.MethodGet, project, nil, http.StatusOK)
}

// Joining a project through its group settles a request too, whether the person
// joins the group or the project does.
func TestE2EAccessRequest_SettledByAProjectGroup(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	group := createGroup(t, env, owner, "Clients")
	inGroup, outside := createProjectIn(t, env, owner, "In group", group), createProject(t, env, owner, "Outside")
	reader := createRole(t, env, owner, adminRolesPath, "Group reader", policyOf(allow([]string{"projects:read"}, "project/*")))
	ann := newUser(t, env, "ann")
	client := newLoggedInClient(t, env, "ann", rulesPassword)
	for _, id := range []string{inGroup, outside} {
		mustDoJSON(t, env, client, http.MethodPost, "/api/v1/projects/"+id+"/access-requests", map[string]any{}, http.StatusNoContent)
	}

	mustDoJSON(t, env, owner, http.MethodPut, groupMemberPath(group, ann), roleSet(reader), http.StatusOK)
	if got := accessNotifications(t, env, client); len(got) != 1 || got[0] != [3]string{"access_approved", "In group", "owner"} {
		t.Errorf("after joining the group: %v", got)
	}
	mustDoJSON(t, env, owner, http.MethodPut, "/api/v1/projects/"+outside+"/group", moveTo(group), http.StatusOK)
	if got := accessNotifications(t, env, client); len(got) != 2 || got[0] != [3]string{"access_approved", "Outside", "owner"} {
		t.Errorf("after the project joined the group: %v", got)
	}

	// Leaving again does not bring the old requests back.
	mustDoJSON(t, env, owner, http.MethodPut, groupMemberPath(group, ann), roleSet(), http.StatusNoContent)
	for _, id := range []string{inGroup, outside} {
		if items := itemsOf(t, mustDoJSON(t, env, owner, http.MethodGet, "/api/v1/projects/"+id+"/access-requests", nil, http.StatusOK), "items"); len(items) != 0 {
			t.Errorf("pending after leaving the group: %v", items)
		}
	}
}

func TestE2EAccessRequest_Refusals(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	requests := "/api/v1/projects/" + createProject(t, env, owner, "Secret") + "/access-requests"
	newUser(t, env, "ann")
	ann := newLoggedInClient(t, env, "ann", rulesPassword)

	// The answer does not say whether a project exists.
	expectStatus(t, env, ann, http.MethodPost, "/api/v1/projects/"+uuid.NewString()+"/access-requests", map[string]any{}, http.StatusNoContent)
	expectStatus(t, env, ann, http.MethodPost, "/api/v1/projects/nope/access-requests", map[string]any{}, http.StatusBadRequest)
	expectStatus(t, env, &http.Client{}, http.MethodPost, requests, map[string]any{}, http.StatusUnauthorized)

	long := make([]rune, 501)
	for i := range long {
		long[i] = 'é'
	}
	expectStatus(t, env, ann, http.MethodPost, requests, map[string]any{"message": string(long)}, http.StatusBadRequest)
	expectStatus(t, env, ann, http.MethodPost, requests, map[string]any{"message": string(long[:500])}, http.StatusNoContent)
}
