package e2e_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
)

// bulkTasksViaAPI POSTs body to /tasks/<op> and returns the response, which
// the caller closes.
func bulkTasksViaAPI(t *testing.T, env *e2eEnv, client *http.Client, token, projectID, op string, body map[string]any) *http.Response {
	t.Helper()
	req := mustRequest(env.ctx, t, http.MethodPost,
		fmt.Sprintf("%s/api/v1/projects/%s/tasks/%s", env.base, projectID, op), jsonBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	return mustDo(t, client, req)
}

func bulkTasksOK(t *testing.T, env *e2eEnv, client *http.Client, token, projectID, op string, body map[string]any) map[string]any {
	t.Helper()
	resp := bulkTasksViaAPI(t, env, client, token, projectID, op, body)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusOK)
	var e envelope
	decodeJSON(t, resp, &e)
	return assertDataMap(t, e)
}

func taskAssignees(task map[string]any) []string {
	raw, _ := task["assignee_ids"].([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

func TestE2ETaskBulk_UpdateAssigneesAndDelete(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	seedTaskMemberUser(t, env, "task-bulk-owner", "taskbulkpass1")
	client, token := taskMemberLogin(t, env, "task-bulk-owner", "taskbulkpass1")
	projID := createProjectForTasksViaAPI(t, env, client, token)

	owner, err := env.userRepo.FindByUsername(env.ctx, "task-bulk-owner")
	if err != nil {
		t.Fatalf("find owner: %v", err)
	}
	ownerMember := memberIDForUser(listProjectMembersViaAPI(t, env, client, token, projID), owner.ID.String())
	otherMember := addProjectMemberWithAutomationPerms(t, env, client, token, projID, "task-bulk-other", "taskbulkpass2")
	doneID := statusIDByName(listTaskStatusesViaAPI(t, env, client, token, projID), "Done")
	if ownerMember == "" || doneID == "" {
		t.Fatalf("setup: owner member %q, done status %q", ownerMember, doneID)
	}

	a := createTaskViaAPI(t, env, client, token, projID, "bulk a")
	b := createTaskViaAPI(t, env, client, token, projID, "bulk b")
	c := createTaskViaAPI(t, env, client, token, projID, "bulk c")
	patchTaskFieldsViaAPI(t, env, client, token, projID, a, map[string]any{"assignee_ids": []string{ownerMember}})

	t.Run("status on every task", func(t *testing.T) {
		data := bulkTasksOK(t, env, client, token, projID, "bulk-update", map[string]any{
			"task_ids": []string{a, b, c, a}, "status_id": doneID,
		})
		updated, _ := data["updated"].([]any)
		failed, _ := data["failed"].([]any)
		if len(updated) != 3 || len(failed) != 0 {
			t.Fatalf("updated %d failed %d, want 3 and 0: %v", len(updated), len(failed), data)
		}
		for _, id := range []string{a, b, c} {
			if got := getTaskViaAPI(t, env, client, token, projID, id)["status_id"]; got != doneID {
				t.Errorf("task %s status = %v, want %s", id, got, doneID)
			}
		}
	})

	t.Run("add keeps each task's assignees", func(t *testing.T) {
		bulkTasksOK(t, env, client, token, projID, "bulk-update", map[string]any{
			"task_ids": []string{a, b}, "add_assignee_ids": []string{otherMember},
		})
		wantA := []string{ownerMember, otherMember}
		slices.Sort(wantA)
		if got := taskAssignees(getTaskViaAPI(t, env, client, token, projID, a)); !slices.Equal(got, wantA) {
			t.Errorf("a assignees = %v, want %v", got, wantA)
		}
		if got := taskAssignees(getTaskViaAPI(t, env, client, token, projID, b)); !slices.Equal(got, []string{otherMember}) {
			t.Errorf("b assignees = %v, want [%s]", got, otherMember)
		}
	})

	t.Run("replace with none unassigns", func(t *testing.T) {
		bulkTasksOK(t, env, client, token, projID, "bulk-update", map[string]any{
			"task_ids": []string{a, b}, "assignee_ids": []string{},
		})
		for _, id := range []string{a, b} {
			if got := taskAssignees(getTaskViaAPI(t, env, client, token, projID, id)); len(got) != 0 {
				t.Errorf("task %s assignees = %v, want none", id, got)
			}
		}
	})

	// Unassigning by hand stops auto-assign, as a single unassign does: an
	// auto task left in auto mode with no assignees would be reassigned.
	t.Run("replace turns auto-assign off", func(t *testing.T) {
		auto := createTaskViaAPIWithBody(t, env, client, token, projID, map[string]any{
			"title": "bulk auto", "assignment_mode": "auto",
		})
		autoID, _ := auto["id"].(string)
		if auto["assignment_mode"] != "auto" {
			t.Fatalf("created task assignment_mode = %v, want auto", auto["assignment_mode"])
		}
		bulkTasksOK(t, env, client, token, projID, "bulk-update", map[string]any{
			"task_ids": []string{autoID}, "assignee_ids": []string{},
		})
		if got := getTaskViaAPI(t, env, client, token, projID, autoID)["assignment_mode"]; got != "manual" {
			t.Errorf("assignment_mode after bulk unassign = %v, want manual", got)
		}
	})

	t.Run("a task that fails is reported, the others still change", func(t *testing.T) {
		data := bulkTasksOK(t, env, client, token, projID, "bulk-update", map[string]any{
			"task_ids": []string{a, b}, "parent_task_id": a,
		})
		updated, _ := data["updated"].([]any)
		failed, _ := data["failed"].([]any)
		if len(updated) != 1 || len(failed) != 1 {
			t.Fatalf("updated %d failed %d, want 1 and 1: %v", len(updated), len(failed), data)
		}
		f, _ := failed[0].(map[string]any)
		if f["task_id"] != a || f["error_code"] == "" {
			t.Errorf("failure = %v, want task %s with an error code", f, a)
		}
		if got := getTaskViaAPI(t, env, client, token, projID, b)["parent_task_id"]; got != a {
			t.Errorf("b parent = %v, want %s", got, a)
		}
	})

	t.Run("bad requests", func(t *testing.T) {
		for name, body := range map[string]map[string]any{
			"no tasks":       {"task_ids": []string{}, "status_id": doneID},
			"no change":      {"task_ids": []string{a}},
			"add and assign": {"task_ids": []string{a}, "assignee_ids": []string{}, "add_assignee_ids": []string{otherMember}},
		} {
			resp := bulkTasksViaAPI(t, env, client, token, projID, "bulk-update", body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("%s: status %d, want 400", name, resp.StatusCode)
			}
		}
	})

	t.Run("delete", func(t *testing.T) {
		data := bulkTasksOK(t, env, client, token, projID, "bulk-delete", map[string]any{
			"task_ids": []string{b, c},
		})
		deleted, _ := data["deleted"].([]any)
		if len(deleted) != 2 {
			t.Fatalf("deleted %v, want 2 tasks", data)
		}
		for _, id := range []string{b, c} {
			req := mustRequest(env.ctx, t, http.MethodGet,
				fmt.Sprintf("%s/api/v1/projects/%s/tasks/%s", env.base, projID, id), nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp := mustDo(t, client, req)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusNotFound {
				t.Errorf("task %s after delete: status %d, want 404", id, resp.StatusCode)
			}
		}
		getTaskViaAPI(t, env, client, token, projID, a) // untouched
	})
}

// A member who may only read tasks is refused, and no task changes.
func TestE2ETaskBulk_ReaderIsRefused(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	seedTaskMemberUser(t, env, "task-bulk-owner2", "taskbulkpass3")
	client, token := taskMemberLogin(t, env, "task-bulk-owner2", "taskbulkpass3")
	projID := createProjectForTasksViaAPI(t, env, client, token)
	doneID := statusIDByName(listTaskStatusesViaAPI(t, env, client, token, projID), "Done")
	a := createTaskViaAPI(t, env, client, token, projID, "bulk reader a")

	seedUser(t, env, "task-bulk-reader", "taskbulkpass4", "Reader")
	reader, err := env.userRepo.FindByUsername(env.ctx, "task-bulk-reader")
	if err != nil {
		t.Fatalf("find reader: %v", err)
	}
	roleID := createProjectRoleViaAPI(t, env, client, token, projID, "reader", "projects:read", "tasks:read")
	addMemberViaAPI(t, env, client, token, projID, reader.ID.String(), roleID)
	rClient, rToken := taskMemberLogin(t, env, "task-bulk-reader", "taskbulkpass4")

	for op, body := range map[string]map[string]any{
		"bulk-update": {"task_ids": []string{a}, "status_id": doneID},
		"bulk-delete": {"task_ids": []string{a}},
	} {
		resp := bulkTasksViaAPI(t, env, rClient, rToken, projID, op, body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", op, resp.StatusCode)
		}
	}
	if got := getTaskViaAPI(t, env, client, token, projID, a)["status_id"]; got == doneID {
		t.Error("the reader's bulk update changed the task")
	}
}
