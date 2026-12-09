package handler_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

type bulkUpdateEnvelope struct {
	Data struct {
		Updated []struct {
			ID          uuid.UUID   `json:"id"`
			StatusID    *uuid.UUID  `json:"status_id"`
			AssigneeIDs []uuid.UUID `json:"assignee_ids"`
		} `json:"updated"`
		Failed []struct {
			TaskID    uuid.UUID `json:"task_id"`
			ErrorCode string    `json:"error_code"`
		} `json:"failed"`
	} `json:"data"`
	ErrorCode string `json:"error_code"`
}

func seedTasks(svc *fakeTaskSvc, projectID uuid.UUID, assignees ...[]uuid.UUID) []uuid.UUID {
	ids := make([]uuid.UUID, len(assignees))
	for i, a := range assignees {
		id := uuid.New()
		svc.tasks[id] = &taskdom.Task{ID: id, ProjectID: projectID, TaskNumber: int64(i + 1), Title: "t", AssigneeIDs: a}
		ids[i] = id
	}
	return ids
}

func TestTaskHandler_BulkUpdate_AppliesToEveryTaskAndReportsFailures(t *testing.T) {
	svc := newFakeTaskSvc()
	act := newFakeActivitySvc()
	r := buildTaskHandlerRouterWithActivity(svc, act)
	projectID, statusID, missing := uuid.New(), uuid.New(), uuid.New()
	ids := seedTasks(svc, projectID, nil, nil)

	w := doTaskRequestWithActor(r, http.MethodPost, "/projects/"+projectID.String()+"/tasks/bulk-update", map[string]any{
		"task_ids":  []uuid.UUID{ids[0], missing, ids[1], ids[0]},
		"status_id": statusID,
	}, uuid.New())
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	var env bulkUpdateEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Data.Updated) != 2 {
		t.Fatalf("updated %d tasks, want 2 (a repeated id counts once): %s", len(env.Data.Updated), w.Body)
	}
	for _, u := range env.Data.Updated {
		if u.StatusID == nil || *u.StatusID != statusID {
			t.Errorf("task %s status %v, want %s", u.ID, u.StatusID, statusID)
		}
	}
	if len(env.Data.Failed) != 1 || env.Data.Failed[0].TaskID != missing || env.Data.Failed[0].ErrorCode == "" {
		t.Fatalf("failed = %+v, want the missing task with its error code", env.Data.Failed)
	}
	// Each changed task gets its own task.updated activity, as a PATCH would.
	n := 0
	for _, a := range act.activities {
		if a.ActivityType == taskdom.ActivityTypeTaskUpdated {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d task.updated activities, want 2", n)
	}
}

func TestTaskHandler_BulkUpdate_AddsOrReplacesAssignees(t *testing.T) {
	svc := newFakeTaskSvc()
	r := buildTaskHandlerRouter(svc)
	projectID, ann, bob := uuid.New(), uuid.New(), uuid.New()
	path := "/projects/" + projectID.String() + "/tasks/bulk-update"

	ids := seedTasks(svc, projectID, []uuid.UUID{ann}, []uuid.UUID{bob}, nil)
	w := doTaskRequest(r, http.MethodPost, path, map[string]any{"task_ids": ids, "add_assignee_ids": []uuid.UUID{bob}})
	if w.Code != http.StatusOK {
		t.Fatalf("add: got %d: %s", w.Code, w.Body)
	}
	for id, want := range map[uuid.UUID][]uuid.UUID{ids[0]: {ann, bob}, ids[1]: {bob}, ids[2]: {bob}} {
		if got := svc.tasks[id].AssigneeIDs; !slices.Equal(got, want) {
			t.Errorf("add: task %s assignees %v, want %v", id, got, want)
		}
	}

	w = doTaskRequest(r, http.MethodPost, path, map[string]any{"task_ids": ids, "assignee_ids": []uuid.UUID{ann}})
	if w.Code != http.StatusOK {
		t.Fatalf("replace: got %d: %s", w.Code, w.Body)
	}
	for _, id := range ids {
		if got := svc.tasks[id].AssigneeIDs; !slices.Equal(got, []uuid.UUID{ann}) {
			t.Errorf("replace: task %s assignees %v, want [%s]", id, got, ann)
		}
	}
}

func TestTaskHandler_BulkUpdate_RejectsBadRequests(t *testing.T) {
	svc := newFakeTaskSvc()
	r := buildTaskHandlerRouter(svc)
	projectID := uuid.New()
	ids := seedTasks(svc, projectID, nil)
	tooMany := make([]uuid.UUID, taskdom.MaxBulkTasks+1)
	for i := range tooMany {
		tooMany[i] = uuid.New()
	}
	for name, body := range map[string]map[string]any{
		"no tasks":           {"status_id": uuid.New()},
		"too many tasks":     {"task_ids": tooMany, "status_id": uuid.New()},
		"nothing to change":  {"task_ids": ids},
		"add and replace":    {"task_ids": ids, "assignee_ids": []uuid.UUID{}, "add_assignee_ids": []uuid.UUID{uuid.New()}},
		"title is not bulk":  {"task_ids": ids, "title": "x"},
		"unknown field only": {"task_ids": ids, "nope": 1},
	} {
		w := doTaskRequest(r, http.MethodPost, "/projects/"+projectID.String()+"/tasks/bulk-update", body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400: %s", name, w.Code, w.Body)
		}
	}
}

func TestTaskHandler_BulkDelete(t *testing.T) {
	svc := newFakeTaskSvc()
	act := newFakeActivitySvc()
	r := buildTaskHandlerRouterWithActivity(svc, act)
	projectID, missing := uuid.New(), uuid.New()
	ids := seedTasks(svc, projectID, nil, nil)

	w := doTaskRequestWithActor(r, http.MethodPost, "/projects/"+projectID.String()+"/tasks/bulk-delete",
		map[string]any{"task_ids": []uuid.UUID{ids[0], missing, ids[1]}}, uuid.New())
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	var env struct {
		Data struct {
			Deleted []uuid.UUID `json:"deleted"`
			Failed  []struct {
				TaskID uuid.UUID `json:"task_id"`
			} `json:"failed"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(env.Data.Deleted, ids) {
		t.Errorf("deleted %v, want %v", env.Data.Deleted, ids)
	}
	if len(env.Data.Failed) != 1 || env.Data.Failed[0].TaskID != missing {
		t.Errorf("failed %+v, want the missing task", env.Data.Failed)
	}
	if len(svc.tasks) != 0 {
		t.Errorf("%d tasks left", len(svc.tasks))
	}
	n := 0
	for _, a := range act.activities {
		if a.ActivityType == taskdom.ActivityTypeTaskDeleted {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d task.deleted activities, want 2", n)
	}

	if w := doTaskRequest(r, http.MethodPost, "/projects/"+projectID.String()+"/tasks/bulk-delete", map[string]any{"task_ids": []uuid.UUID{}}); w.Code != http.StatusBadRequest {
		t.Errorf("no tasks: got %d, want 400", w.Code)
	}
}
