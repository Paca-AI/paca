package e2e_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// A task's sprint, task type and assignees must belong to the task's project:
// a member of one project must not be able to attach their task to a sprint,
// type or member of another project (GHSA-5v29-jg4g-whmm).
func TestE2ETaskReferences_MustBeInTheSameProject(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	// Project B: has a sprint, a task type of its own and a member.
	seedTaskMemberUser(t, env, "ref-owner", "refownerpass1")
	ownerClient, ownerToken := taskMemberLogin(t, env, "ref-owner", "refownerpass1")
	projB := createProjectForTasksViaAPI(t, env, ownerClient, ownerToken)
	sprintB := createSprintViaAPI(t, env, ownerClient, ownerToken, projB, "Sprint B")
	var typeB string
	for _, tt := range listTaskTypesViaAPI(t, env, ownerClient, ownerToken, projB) {
		typeB = idOf(tt)
		break
	}
	if typeB == "" {
		t.Fatal("project B has no task type")
	}
	memberB := addProjectMemberWithAutomationPerms(t, env, ownerClient, ownerToken, projB, "ref-member-b", "refmemberbpass1")

	// Project A, with its own sprint and member, belongs to someone else.
	seedTaskMemberUser(t, env, "ref-attacker", "refattackerpass1")
	client, token := taskMemberLogin(t, env, "ref-attacker", "refattackerpass1")
	projA := createProjectForTasksViaAPI(t, env, client, token)
	sprintA := createSprintViaAPI(t, env, client, token, projA, "Sprint A")
	memberA := addProjectMemberWithAutomationPerms(t, env, client, token, projA, "ref-member-a", "refmemberapass1")
	local := idOf(createTaskViaAPIWithBody(t, env, client, token, projA, map[string]any{"title": "Local task"}))

	stored := func(t *testing.T, taskID string) map[string]any {
		t.Helper()
		req := mustRequest(env.ctx, t, http.MethodGet,
			fmt.Sprintf("%s/api/v1/projects/%s/tasks/%s", env.base, projA, taskID), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		var e envelope
		decodeJSON(t, resp, &e)
		return assertDataMap(t, e)
	}

	refused := map[string]map[string]any{
		"sprint_of_another_project":    {"sprint_id": sprintB},
		"task_type_of_another_project": {"task_type_id": typeB},
		"assignee_of_another_project":  {"assignee_ids": []string{memberB}},
		"mixed_assignees":              {"assignee_ids": []string{memberA, memberB}},
		"sprint_that_does_not_exist":   {"sprint_id": uuid.NewString()},
		"assignee_that_does_not_exist": {"assignee_ids": []string{uuid.NewString()}},
	}
	for name, fields := range refused {
		t.Run("create_refuses_"+name, func(t *testing.T) {
			body := map[string]any{"title": "Child"}
			for k, v := range fields {
				body[k] = v
			}
			resp := sendTaskWrite(t, env, client, token, projA, "", body)
			defer func() { _ = resp.Body.Close() }()
			assertStatus(t, resp, http.StatusBadRequest)
			assertErrorCode(t, resp, "TASK_REFERENCE_NOT_IN_PROJECT")
		})
		t.Run("update_refuses_"+name, func(t *testing.T) {
			resp := sendTaskWrite(t, env, client, token, projA, local, fields)
			defer func() { _ = resp.Body.Close() }()
			assertStatus(t, resp, http.StatusBadRequest)
			assertErrorCode(t, resp, "TASK_REFERENCE_NOT_IN_PROJECT")
		})
	}

	t.Run("a_refused_update_changes_nothing", func(t *testing.T) {
		got := stored(t, local)
		if got["sprint_id"] != nil {
			t.Fatalf("expected no sprint, got %v", got["sprint_id"])
		}
		if a, _ := got["assignee_ids"].([]any); len(a) != 0 {
			t.Fatalf("expected no assignees, got %v", a)
		}
	})

	t.Run("references_from_the_same_project_are_accepted", func(t *testing.T) {
		resp := sendTaskWrite(t, env, client, token, projA, local, map[string]any{
			"sprint_id": sprintA, "assignee_ids": []string{memberA},
		})
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		if got := stored(t, local)["sprint_id"]; got != sprintA {
			t.Fatalf("expected sprint %s, got %v", sprintA, got)
		}
	})
}
