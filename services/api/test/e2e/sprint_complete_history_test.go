package e2e_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/messaging"
)

// sprintMoves lists the sprint changes published for a task, oldest first, each
// as [old sprint, new sprint, origin, actor].
func sprintMoves(t *testing.T, env *e2eEnv, taskID string) [][4]string {
	t.Helper()
	entries, err := env.redisClient.XRange(env.ctx, events.StreamActivities, "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	moves := [][4]string{}
	for _, entry := range entries {
		raw, _ := entry.Values["payload"].(string)
		var payload struct {
			TaskID  string  `json:"task_id"`
			ActorID *string `json:"actor_id"`
			Content string  `json:"content"`
		}
		var content struct {
			Changes []struct {
				Field string `json:"field"`
				Old   any    `json:"old"`
				New   any    `json:"new"`
			} `json:"changes"`
		}
		if json.Unmarshal([]byte(raw), &payload) != nil || payload.TaskID != taskID || json.Unmarshal([]byte(payload.Content), &content) != nil {
			continue
		}
		for _, c := range content.Changes {
			if c.Field != "sprint" {
				continue
			}
			from, _ := c.Old.(string)
			to, _ := c.New.(string)
			origin, _ := entry.Values["origin"].(string)
			actor := ""
			if payload.ActorID != nil {
				actor = *payload.ActorID
			}
			moves = append(moves, [4]string{from, to, origin, actor})
		}
	}
	return moves
}

// loggedTask is the task as the last change realtime clients got for it shows
// it, or nil when that change did not carry it.
func loggedTask(t *testing.T, env *e2eEnv, projectID, taskID string) map[string]any {
	t.Helper()
	_, stream := messaging.ChangeLogKeys(projectID)
	entries, err := env.redisClient.XRevRange(env.ctx, stream, "+", "-").Result()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		raw, _ := entry.Values["payload"].(string)
		var payload struct {
			TaskID string `json:"task_id"`
		}
		if json.Unmarshal([]byte(raw), &payload) != nil || payload.TaskID != taskID {
			continue
		}
		body, _ := entry.Values["entity"].(string)
		var task map[string]any
		_ = json.Unmarshal([]byte(body), &task)
		return task
	}
	return nil
}

// Completing a sprint moves its open tasks. Each of them says so in its
// history, as it does when a person moves it; the others say nothing.
func TestE2ESprintComplete_RecordsTheMoveOfEachTask(t *testing.T) {
	t.Parallel()
	f := newBulkFx(t, "sprint-complete-history")
	source := createSprintViaAPI(t, f.env, f.client, f.token, f.projID, "Source")
	next := createSprintViaAPI(t, f.env, f.client, f.token, f.projID, "Next")
	inSource := func(title string, extra map[string]any) string {
		body := map[string]any{"sprint_id": source}
		for k, v := range extra {
			body[k] = v
		}
		return f.task(title, body)
	}
	open := inSource("open", nil)
	noStatus := inSource("no status", map[string]any{"status_id": nil})
	done := inSource("done", map[string]any{"status_id": f.done})
	deleted := inSource("deleted", nil)
	backlog := f.task("backlog", nil)
	if st, e := f.call(f.client, f.token, http.MethodDelete, "/tasks/"+deleted, nil); st != http.StatusOK {
		t.Fatalf("delete task: %d %+v", st, e)
	}

	f.ok(http.MethodPost, "/sprints/"+source+"/complete", map[string]any{"move_to_sprint_id": next})
	want := [][4]string{{source, next, string(events.OriginUser), f.ownerID}}
	for name, id := range map[string]string{"open": open, "no status": noStatus} {
		task := f.get(id)
		if got := task["sprint_id"]; got != next {
			t.Errorf("%s task: sprint %v, want %s", name, got, next)
		}
		delete(task, "description") // left out of a change on purpose
		if got := loggedTask(t, f.env, f.projID, id); !reflect.DeepEqual(got, task) {
			t.Errorf("%s task: clients got %v, want %v", name, got, task)
		}
		if got := sprintMoves(t, f.env, id); !reflect.DeepEqual(got, want) {
			t.Errorf("%s task: moves %v, want %v", name, got, want)
		}
	}
	for name, id := range map[string]string{"done": done, "deleted": deleted, "backlog": backlog} {
		if got := sprintMoves(t, f.env, id); len(got) != 0 {
			t.Errorf("%s task: moves %v, want none", name, got)
		}
	}

	f.ok(http.MethodPost, "/sprints/"+next+"/complete", map[string]any{"move_to_sprint_id": nil})
	want = append(want, [4]string{next, "", string(events.OriginUser), f.ownerID})
	if got := sprintMoves(t, f.env, open); !reflect.DeepEqual(got, want) {
		t.Errorf("after the second sprint: moves %v, want %v", got, want)
	}
}

// Deleting a sprint takes all its tasks out of it, and each says so. The entry
// holds the sprint's name, which cannot be looked up any more.
func TestE2ESprintDelete_RecordsItInEachTask(t *testing.T) {
	t.Parallel()
	f := newBulkFx(t, "sprint-delete-history")
	sprint := createSprintViaAPI(t, f.env, f.client, f.token, f.projID, "Sprint 7")
	open := f.task("open", map[string]any{"sprint_id": sprint})
	done := f.task("done", map[string]any{"sprint_id": sprint, "status_id": f.done})
	backlog := f.task("backlog", nil)

	f.ok(http.MethodDelete, "/sprints/"+sprint, nil)
	want := [][4]string{{sprint, "", string(events.OriginUser), f.ownerID}}
	for name, id := range map[string]string{"open": open, "done": done} {
		task := f.get(id)
		if task["sprint_id"] != nil {
			t.Errorf("%s task: sprint %v, want none", name, task["sprint_id"])
		}
		delete(task, "description") // left out of a change on purpose
		if got := loggedTask(t, f.env, f.projID, id); !reflect.DeepEqual(got, task) {
			t.Errorf("%s task: clients got %v, want %v", name, got, task)
		}
		if got := sprintMoves(t, f.env, id); !reflect.DeepEqual(got, want) {
			t.Errorf("%s task: moves %v, want %v", name, got, want)
		}
	}
	if got := sprintMoves(t, f.env, backlog); len(got) != 0 {
		t.Errorf("backlog task: moves %v, want none", got)
	}
}

func TestE2EAutomationNew_CompletingASprintStartsSprintChangedAutomations(t *testing.T) {
	t.Parallel()
	p := nnNewProject(t, "nn-sprint-complete")
	byHand := createSprintViaAPI(t, p.env, p.client, p.token, p.id, "Completed by hand")
	byAutomation := createSprintViaAPI(t, p.env, p.client, p.token, p.id, "Completed by an automation")
	moved := p.task(t, map[string]any{"title": "Moved by hand", "sprint_id": byHand})
	last := p.task(t, map[string]any{"title": "Last one", "sprint_id": byAutomation, "status_id": p.status("Todo")})
	other := p.task(t, map[string]any{"title": "Moved by the automation", "sprint_id": byAutomation, "status_id": p.status("Todo")})

	p.build(t, "Tag tasks whose sprint changed",
		[]nnNode{
			{"t", "trigger", "field_changed", map[string]any{"field": "sprint"}},
			{"a", "action", "update_task", nnAddTag("sprint-moved")},
		},
		[]nnEdge{{"t", "a", ""}})
	p.build(t, "Complete the sprint",
		[]nnNode{
			{"t", "trigger", "status_changed", map[string]any{"status_id": p.status("Done")}},
			{"a", "action", "complete_sprint", nil},
		},
		[]nnEdge{{"t", "a", ""}})

	body := jsonBody(t, map[string]any{"move_to_sprint_id": nil})
	req := mustRequest(p.env.ctx, t, http.MethodPost, p.env.base+"/api/v1/projects/"+p.id+"/sprints/"+byHand+"/complete", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.token)
	resp := mustDo(t, p.client, req)
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)
	p.wait(t, moved, func(d map[string]any) bool { return nnSameSet(nnTags(d), []string{"sprint-moved"}) })

	// An automation never starts another one, so what it moves is recorded as
	// its own and gets no tag.
	p.setStatus(t, last, "Done")
	p.wait(t, other, func(d map[string]any) bool { return d["sprint_id"] == nil })
	want := [][4]string{{byAutomation, "", string(events.OriginAutomation), ""}}
	waitFor(t, 10*time.Second, "the history entry", func() bool { return len(sprintMoves(t, p.env, other)) == 1 })
	if got := sprintMoves(t, p.env, other); !reflect.DeepEqual(got, want) {
		t.Errorf("moves %v, want %v", got, want)
	}
	p.stays(t, other, 2*time.Second, func(d map[string]any) bool { return len(nnTags(d)) == 0 },
		"a sprint completed by an automation must not start another automation")
}
