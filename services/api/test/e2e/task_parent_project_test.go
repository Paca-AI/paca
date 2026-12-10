package e2e_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"
)

// sendTaskWrite sends a task create (POST, taskID empty) or update (PATCH)
// and returns the response for the caller to assert on and close.
func sendTaskWrite(t *testing.T, env *e2eEnv, client *http.Client, token, projID, taskID string, body map[string]any) *http.Response {
	t.Helper()
	method, target := http.MethodPost, fmt.Sprintf("%s/api/v1/projects/%s/tasks", env.base, projID)
	if taskID != "" {
		method, target = http.MethodPatch, target+"/"+taskID
	}
	req := mustRequest(env.ctx, t, method, target, jsonBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	return mustDo(t, client, req)
}

// A task's parent must be a task of the same project: a member of one project
// must not be able to hang a task under a task of a project they cannot read.
func TestE2ETaskParent_MustBeInTheSameProject(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	// The owner of the other project, and a task in it.
	seedTaskMemberUser(t, env, "parent-owner", "parentownerpass1")
	ownerClient, ownerToken := taskMemberLogin(t, env, "parent-owner", "parentownerpass1")
	otherProjID := createProjectForTasksViaAPI(t, env, ownerClient, ownerToken)
	foreignTask := idOf(createTaskViaAPIWithBody(t, env, ownerClient, ownerToken, otherProjID, map[string]any{"title": "Foreign task"}))

	// A user who is not a member of that project, with a project of their own.
	seedTaskMemberUser(t, env, "parent-outsider", "parentoutsiderpass1")
	client, token := taskMemberLogin(t, env, "parent-outsider", "parentoutsiderpass1")
	projID := createProjectForTasksViaAPI(t, env, client, token)
	local := idOf(createTaskViaAPIWithBody(t, env, client, token, projID, map[string]any{"title": "Local task"}))
	localParent := idOf(createTaskViaAPIWithBody(t, env, client, token, projID, map[string]any{"title": "Local parent"}))

	parentOf := func(t *testing.T, taskID string) any {
		t.Helper()
		req := mustRequest(env.ctx, t, http.MethodGet,
			fmt.Sprintf("%s/api/v1/projects/%s/tasks/%s", env.base, projID, taskID), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		var e envelope
		decodeJSON(t, resp, &e)
		return assertDataMap(t, e)["parent_task_id"]
	}

	t.Run("create_refuses_a_parent_from_another_project", func(t *testing.T) {
		resp := sendTaskWrite(t, env, client, token, projID, "", map[string]any{"title": "Child", "parent_task_id": foreignTask})
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusBadRequest)
		assertErrorCode(t, resp, "TASK_PARENT_NOT_IN_PROJECT")
	})

	// Same answer as for a task of another project, so the error does not say
	// which ids exist elsewhere.
	t.Run("create_refuses_a_parent_that_does_not_exist", func(t *testing.T) {
		resp := sendTaskWrite(t, env, client, token, projID, "", map[string]any{"title": "Child", "parent_task_id": uuid.NewString()})
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusBadRequest)
		assertErrorCode(t, resp, "TASK_PARENT_NOT_IN_PROJECT")
	})

	t.Run("update_refuses_a_parent_from_another_project", func(t *testing.T) {
		resp := sendTaskWrite(t, env, client, token, projID, local, map[string]any{"parent_task_id": foreignTask})
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusBadRequest)
		assertErrorCode(t, resp, "TASK_PARENT_NOT_IN_PROJECT")
		if got := parentOf(t, local); got != nil {
			t.Fatalf("expected the task to keep no parent, got %v", got)
		}
	})

	t.Run("a_parent_from_the_same_project_is_still_accepted", func(t *testing.T) {
		resp := sendTaskWrite(t, env, client, token, projID, local, map[string]any{"parent_task_id": localParent})
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		if got := parentOf(t, local); got != localParent {
			t.Fatalf("expected parent %s, got %v", localParent, got)
		}
	})
}

// Rows written before the parent was checked can still point at a task of
// another project. The epic filter must not follow them: it answers from the
// listed project's own tree only.
func TestE2ETaskFilters_EpicIgnoresParentsFromOtherProjects(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	seedTaskMemberUser(t, env, "epic-scope-user", "epicscopepass1")
	client, token := taskMemberLogin(t, env, "epic-scope-user", "epicscopepass1")
	projID := createProjectForTasksViaAPI(t, env, client, token)
	otherProjID := createProjectForTasksViaAPI(t, env, client, token)

	epicTypeOf := func(project string) string {
		for _, tt := range listTaskTypesViaAPI(t, env, client, token, project) {
			if tt["name"] == "Epic" && tt["is_system"] == true {
				return idOf(tt)
			}
		}
		t.Fatal("project has no system Epic task type")
		return ""
	}
	create := func(project, title string, extra map[string]any) string {
		body := map[string]any{"title": title}
		for k, v := range extra {
			body[k] = v
		}
		return idOf(createTaskViaAPIWithBody(t, env, client, token, project, body))
	}

	foreignEpic := create(otherProjID, "Foreign epic", map[string]any{"task_type_id": epicTypeOf(otherProjID)})
	foreignStory := create(otherProjID, "Foreign story", map[string]any{"parent_task_id": foreignEpic})
	stray := create(projID, "Stray", nil)
	strayChild := create(projID, "Stray child", map[string]any{"parent_task_id": stray})

	// The API refuses this link, so it is written the way an old row holds it.
	if _, err := env.db.ExecContext(env.ctx, `UPDATE tasks SET parent_task_id = $1 WHERE id = $2`, foreignStory, stray); err != nil {
		t.Fatalf("link a task to a parent in another project: %v", err)
	}

	list := func(q url.Values) []string {
		q.Set("page_size", "100")
		return itemIDs(listTasksPage(t, env, client, token, projID, q))
	}

	t.Run("epic_ids_does_not_reach_this_project_through_a_foreign_epic", func(t *testing.T) {
		if got := list(url.Values{"epic_ids": {foreignEpic}, "epic_depth": {"5"}}); len(got) != 0 {
			t.Fatalf("expected no tasks, got %v", got)
		}
		if got := list(url.Values{"epic_ids": {foreignStory}, "epic_depth": {"5"}}); len(got) != 0 {
			t.Fatalf("expected no tasks, got %v", got)
		}
	})

	t.Run("epic_id_null_does_not_count_a_foreign_epic_as_an_ancestor", func(t *testing.T) {
		if got, want := list(url.Values{"epic_id": {"null"}, "epic_depth": {"5"}}), []string{stray, strayChild}; !idsEqualSet(got, want) {
			t.Fatalf("expected %v, got %v", want, got)
		}
	})
}
