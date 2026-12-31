package e2e_test

// The endpoints that load and write many rows at once: bulk task update and
// delete, task positions, the automation dependency map and configuration
// bundles. Each is driven through HTTP, the permission gates included.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
	"github.com/Paca-AI/api/internal/events"
)

type bulkFx struct {
	t                    *testing.T
	env                  *e2eEnv
	client               *http.Client
	token                string
	projID               string
	todo, progress, done string
	ownerMember, ownerID string
}

func newBulkFx(t *testing.T, name string) *bulkFx {
	t.Helper()
	env := newE2EEnv(t)
	seedTaskMemberUser(t, env, name, "bulkfxpass1")
	client, token := taskMemberLogin(t, env, name, "bulkfxpass1")
	f := &bulkFx{t: t, env: env, client: client, token: token, projID: createProjectForTasksViaAPI(t, env, client, token)}
	owner, err := env.userRepo.FindByUsername(env.ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	f.ownerID = owner.ID.String()
	f.ownerMember = memberIDForUser(listProjectMembersViaAPI(t, env, client, token, f.projID), f.ownerID)
	statuses := listTaskStatusesViaAPI(t, env, client, token, f.projID)
	f.todo, f.progress, f.done = statusIDByName(statuses, "Todo"), statusIDByName(statuses, "In Progress"), statusIDByName(statuses, "Done")
	return f
}

// call sends one request on the project and returns the status and envelope.
func (f *bulkFx) call(client *http.Client, token, method, path string, body any) (int, envelope) {
	f.t.Helper()
	var req *http.Request
	url := fmt.Sprintf("%s/api/v1/projects/%s%s", f.env.base, f.projID, path)
	if body == nil {
		req = mustRequest(f.env.ctx, f.t, method, url, nil)
	} else {
		req = mustRequest(f.env.ctx, f.t, method, url, jsonBody(f.t, body))
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp := mustDo(f.t, client, req)
	defer func() { _ = resp.Body.Close() }()
	var e envelope
	if resp.StatusCode != http.StatusNoContent {
		decodeJSON(f.t, resp, &e)
	}
	return resp.StatusCode, e
}

// ok is call as the owner, expecting 200, returning the data object.
func (f *bulkFx) ok(method, path string, body any) map[string]any {
	f.t.Helper()
	st, e := f.call(f.client, f.token, method, path, body)
	if st != http.StatusOK {
		f.t.Fatalf("%s %s: status %d: %+v", method, path, st, e)
	}
	return assertDataMap(f.t, e)
}

func (f *bulkFx) task(title string, extra map[string]any) string {
	f.t.Helper()
	body := map[string]any{"title": title, "status_id": f.todo}
	for k, v := range extra {
		body[k] = v
	}
	id, _ := createTaskViaAPIWithBody(f.t, f.env, f.client, f.token, f.projID, body)["id"].(string)
	return id
}

func (f *bulkFx) get(id string) map[string]any {
	f.t.Helper()
	return getTaskViaAPI(f.t, f.env, f.client, f.token, f.projID, id)
}

// member adds a user whose role allows working on tasks and views, except for
// the given deny statement, and returns their login.
func (f *bulkFx) member(deny map[string]any) (*http.Client, string, string) {
	f.t.Helper()
	name := "m-" + uuid.NewString()[:12]
	seedUser(f.t, f.env, name, "memberpass1", "Member")
	user, err := f.env.userRepo.FindByUsername(f.env.ctx, name)
	if err != nil {
		f.t.Fatal(err)
	}
	statements := []any{map[string]any{
		"effect":    "Allow",
		"actions":   []string{"projects:read", "tasks:read", "tasks:write", "tasks:delete", "views:read", "views:write"},
		"resources": []string{"project/" + f.projID, "project/" + f.projID + "/*"},
	}}
	if deny != nil {
		statements = append(statements, map[string]any{
			"effect": "Deny", "actions": []string{"tasks:write", "tasks:delete"},
			"resources":  []string{"project/" + f.projID + "/task/*"},
			"conditions": map[string]any{"In": deny},
		})
	}
	st, e := f.call(f.client, f.token, http.MethodPost, "/roles", map[string]any{
		"name": "r-" + name, "policy": map[string]any{"version": "2026-10-01", "statements": statements},
	})
	if st != http.StatusCreated {
		f.t.Fatalf("create role: %d %+v", st, e)
	}
	roleID, _ := assertDataMap(f.t, e)["id"].(string)
	addMemberViaAPI(f.t, f.env, f.client, f.token, f.projID, user.ID.String(), roleID)
	client, token := taskMemberLogin(f.t, f.env, name, "memberpass1")
	return client, token, user.ID.String()
}

// otherProjectTask creates a task in a second project of the owner's.
func (f *bulkFx) otherProjectTask() (projectID, taskID string) {
	f.t.Helper()
	projectID = createProjectViaAPI(f.t, f.env, f.client, f.token, "other "+uuid.NewString()[:8], "")
	return projectID, createTaskViaAPI(f.t, f.env, f.client, f.token, projectID, "elsewhere")
}

// activities counts the activity events of one type published per task.
func (f *bulkFx) activities(activityType string) map[string]int {
	f.t.Helper()
	entries, err := f.env.redisClient.XRange(f.env.ctx, events.StreamActivities, "-", "+").Result()
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]int{}
	for _, entry := range entries {
		raw := fmt.Sprint(entry.Values)
		if !strings.Contains(raw, f.projID) || !strings.Contains(raw, activityType) {
			continue
		}
		for _, v := range entry.Values {
			var payload struct {
				TaskID string `json:"task_id"`
			}
			if json.Unmarshal([]byte(fmt.Sprint(v)), &payload) == nil && payload.TaskID != "" {
				out[payload.TaskID]++
				break
			}
		}
	}
	return out
}

func ids(list any, key string) []string {
	raw, _ := list.([]any)
	out := []string{}
	for _, v := range raw {
		if key == "" {
			out = append(out, fmt.Sprint(v))
		} else if m, ok := v.(map[string]any); ok {
			out = append(out, fmt.Sprint(m[key]))
		}
	}
	slices.Sort(out)
	return out
}

func sorted(s ...string) []string {
	slices.Sort(s)
	return s
}

// A conditional Deny applies to each task of a bulk request, and one refused
// task refuses the whole request.
func TestE2EBulkEndpoints_Permissions(t *testing.T) {
	t.Parallel()
	f := newBulkFx(t, "bulk-perms")
	free := f.task("free", nil)
	locked := f.task("locked", map[string]any{"status_id": f.progress})
	view := createBacklogViewViaAPI(t, f.env, f.client, f.token, f.projID, "perm positions", "table")
	positions := "/views/" + view + "/task-positions"
	items := func(taskIDs ...string) map[string]any {
		out := []any{}
		for i, id := range taskIDs {
			out = append(out, map[string]any{"task_id": id, "position": i + 1})
		}
		return map[string]any{"items": out}
	}

	t.Run("denied by the task's current state", func(t *testing.T) {
		client, token, _ := f.member(map[string]any{"task.status_id": []string{f.progress}})
		for name, req := range map[string]struct {
			method, path string
			body         any
		}{
			"bulk-update": {http.MethodPost, "/tasks/bulk-update", map[string]any{"task_ids": []string{free, locked}, "importance": 5}},
			"bulk-delete": {http.MethodPost, "/tasks/bulk-delete", map[string]any{"task_ids": []string{free, locked}}},
			"positions":   {http.MethodPut, positions, items(free, locked)},
		} {
			if st, e := f.call(client, token, req.method, req.path, req.body); st != http.StatusForbidden {
				t.Errorf("%s: status %d %+v, want 403", name, st, e)
			}
		}
		if got := f.get(free)["importance"]; got == float64(5) {
			t.Error("a refused bulk update changed the allowed task")
		}
		f.get(free) // a refused bulk delete removed nothing
		st, e := f.call(client, token, http.MethodPost, "/tasks/bulk-update", map[string]any{"task_ids": []string{free}, "importance": 2})
		if st != http.StatusOK {
			t.Errorf("allowed task alone: %d %+v", st, e)
		}
		if st, e := f.call(client, token, http.MethodPut, positions, items(free)); st >= 300 {
			t.Errorf("allowed task position: %d %+v", st, e)
		}
	})

	t.Run("denied by the state after the change", func(t *testing.T) {
		client, token, _ := f.member(map[string]any{"task.status_category": []string{"done"}})
		body := map[string]any{"task_ids": []string{free, locked}, "status_id": f.done}
		if st, e := f.call(client, token, http.MethodPost, "/tasks/bulk-update", body); st != http.StatusForbidden {
			t.Fatalf("status %d %+v, want 403", st, e)
		}
		if f.get(free)["status_id"] != f.todo || f.get(locked)["status_id"] != f.progress {
			t.Error("a refused bulk update changed a status")
		}
		body["status_id"] = f.todo
		if st, e := f.call(client, token, http.MethodPost, "/tasks/bulk-update", body); st != http.StatusOK {
			t.Errorf("to an allowed status: %d %+v", st, e)
		}
	})

	t.Run("denied by an added assignee", func(t *testing.T) {
		_, _, blockedUser := f.member(nil)
		blockedMember := memberIDForUser(listProjectMembersViaAPI(t, f.env, f.client, f.token, f.projID), blockedUser)
		client, token, _ := f.member(map[string]any{"task.assignee_id": []string{blockedUser}})
		a, b := f.task("add a", nil), f.task("add b", nil)
		st, e := f.call(client, token, http.MethodPost, "/tasks/bulk-update",
			map[string]any{"task_ids": []string{a, b}, "add_assignee_ids": []string{blockedMember}})
		if st != http.StatusForbidden {
			t.Fatalf("status %d %+v, want 403", st, e)
		}
		if got := taskAssignees(f.get(a)); len(got) != 0 {
			t.Errorf("assignees = %v", got)
		}
		st, e = f.call(client, token, http.MethodPost, "/tasks/bulk-update",
			map[string]any{"task_ids": []string{a, b}, "add_assignee_ids": []string{f.ownerMember}})
		if st != http.StatusOK {
			t.Errorf("an allowed assignee: %d %+v", st, e)
		}
	})

	t.Run("a task that already has the denied assignee", func(t *testing.T) {
		client, token, _ := f.member(map[string]any{"task.assignee_id": []string{f.ownerID}})
		mine := f.task("mine", map[string]any{"assignee_ids": []string{f.ownerMember}})
		other := f.task("not mine", nil)
		st, e := f.call(client, token, http.MethodPost, "/tasks/bulk-delete", map[string]any{"task_ids": []string{other, mine}})
		if st != http.StatusForbidden {
			t.Fatalf("status %d %+v, want 403", st, e)
		}
		f.get(other)
	})

	t.Run("another project's task is refused under a conditional role", func(t *testing.T) {
		client, token, _ := f.member(map[string]any{"task.status_id": []string{f.progress}})
		_, foreign := f.otherProjectTask()
		st, e := f.call(client, token, http.MethodPost, "/tasks/bulk-delete", map[string]any{"task_ids": []string{free, foreign}})
		if st != http.StatusForbidden {
			t.Errorf("status %d %+v, want 403", st, e)
		}
		f.get(free)
	})
}

func TestE2EBulkEndpoints_UpdateAndDelete(t *testing.T) {
	t.Parallel()
	f := newBulkFx(t, "bulk-update")
	update := func(body map[string]any) map[string]any {
		t.Helper()
		return f.ok(http.MethodPost, "/tasks/bulk-update", body)
	}

	t.Run("duplicate, unknown and foreign ids", func(t *testing.T) {
		a := f.task("dup", nil)
		otherProject, foreign := f.otherProjectTask()
		unknown := uuid.NewString()
		data := update(map[string]any{"task_ids": []string{a, a, unknown, foreign}, "importance": 4})
		if got := ids(data["updated"], "id"); !slices.Equal(got, []string{a}) {
			t.Errorf("updated = %v", got)
		}
		if got := ids(data["failed"], "task_id"); !slices.Equal(got, sorted(unknown, foreign)) {
			t.Errorf("failed = %v", got)
		}
		if got := getTaskViaAPI(t, f.env, f.client, f.token, otherProject, foreign)["importance"]; got == float64(4) {
			t.Error("another project's task changed")
		}
	})

	t.Run("references outside the project change nothing", func(t *testing.T) {
		a, b := f.task("ref a", nil), f.task("ref b", nil)
		otherProject, _ := f.otherProjectTask()
		statuses := listTaskStatusesViaAPI(t, f.env, f.client, f.token, otherProject)
		// A sprint or type outside the project fails task by task.
		for name, change := range map[string]map[string]any{
			"sprint": {"sprint_id": uuid.NewString()},
			"type":   {"task_type_id": uuid.NewString()},
		} {
			change["task_ids"] = []string{a, b}
			data := update(change)
			if len(ids(data["failed"], "task_id")) != 2 || len(ids(data["updated"], "id")) != 0 {
				t.Errorf("%s: %v", name, data)
			}
		}
		// The gate reads a status and assignees itself, so these refuse the
		// whole request.
		for name, c := range map[string]struct {
			change map[string]any
			want   int
		}{
			"status":   {map[string]any{"status_id": statusIDByName(statuses, "Done")}, http.StatusBadRequest},
			"assignee": {map[string]any{"assignee_ids": []string{uuid.NewString()}}, http.StatusBadRequest},
		} {
			c.change["task_ids"] = []string{a, b}
			if st, e := f.call(f.client, f.token, http.MethodPost, "/tasks/bulk-update", c.change); st != c.want {
				t.Errorf("%s: status %d %+v, want %d", name, st, e, c.want)
			}
		}
		if f.get(a)["status_id"] != f.todo {
			t.Error("a failed update changed the task")
		}
	})

	t.Run("sprint, back to the backlog, and version", func(t *testing.T) {
		a, b := f.task("sp a", nil), f.task("sp b", nil)
		sprint := createSprintViaAPI(t, f.env, f.client, f.token, f.projID, "bulk sprint")
		before := f.get(a)["version"].(float64)
		update(map[string]any{"task_ids": []string{a, b}, "sprint_id": sprint})
		for _, id := range []string{a, b} {
			if got := f.get(id)["sprint_id"]; got != sprint {
				t.Errorf("sprint = %v", got)
			}
		}
		if got := f.get(a)["version"].(float64); got != before+1 {
			t.Errorf("version = %v, want %v", got, before+1)
		}
		update(map[string]any{"task_ids": []string{a, b}, "sprint_id": nil})
		if got := f.get(b)["sprint_id"]; got != nil {
			t.Errorf("sprint after clearing = %v", got)
		}
	})

	t.Run("an epic cannot take a parent, the others do", func(t *testing.T) {
		var epicType string
		for _, tt := range listTaskTypesViaAPI(t, f.env, f.client, f.token, f.projID) {
			if tt["name"] == "Epic" {
				epicType, _ = tt["id"].(string)
			}
		}
		parent := f.task("parent", nil)
		epic := f.task("epic", map[string]any{"task_type_id": epicType})
		plain := f.task("plain", nil)
		data := update(map[string]any{"task_ids": []string{epic, plain}, "parent_task_id": parent})
		if !slices.Equal(ids(data["failed"], "task_id"), []string{epic}) || !slices.Equal(ids(data["updated"], "id"), []string{plain}) {
			t.Errorf("result = %v", data)
		}
		// The parent in turn cannot move under its own child.
		data = update(map[string]any{"task_ids": []string{parent}, "parent_task_id": plain})
		if len(ids(data["failed"], "task_id")) != 1 {
			t.Errorf("cycle accepted: %v", data)
		}
		data = update(map[string]any{"task_ids": []string{plain}, "task_type_id": epicType})
		if len(ids(data["failed"], "task_id")) != 1 {
			t.Errorf("a child became an epic: %v", data)
		}
	})

	t.Run("one activity per changed task, none for the unchanged", func(t *testing.T) {
		a, b := f.task("act a", nil), f.task("act b", map[string]any{"importance": 8})
		update(map[string]any{"task_ids": []string{a, b}, "importance": 8})
		got := f.activities("task.updated")
		if got[a] != 1 || got[b] != 0 {
			t.Errorf("updated activities a=%d b=%d, want 1 and 0", got[a], got[b])
		}
		f.ok(http.MethodPost, "/tasks/bulk-delete", map[string]any{"task_ids": []string{a, b}})
		got = f.activities("task.deleted")
		if got[a] != 1 || got[b] != 1 {
			t.Errorf("deleted activities a=%d b=%d", got[a], got[b])
		}
	})

	t.Run("delete reports what it could not", func(t *testing.T) {
		a, gone := f.task("del a", nil), f.task("del gone", nil)
		otherProject, foreign := f.otherProjectTask()
		f.ok(http.MethodPost, "/tasks/bulk-delete", map[string]any{"task_ids": []string{gone}})
		data := f.ok(http.MethodPost, "/tasks/bulk-delete", map[string]any{"task_ids": []string{a, a, gone, foreign}})
		if got := ids(data["deleted"], ""); !slices.Equal(got, []string{a}) {
			t.Errorf("deleted = %v", got)
		}
		if got := ids(data["failed"], "task_id"); !slices.Equal(got, sorted(gone, foreign)) {
			t.Errorf("failed = %v", got)
		}
		getTaskViaAPI(t, f.env, f.client, f.token, otherProject, foreign)
	})

	t.Run("task positions", func(t *testing.T) {
		a, b := f.task("pos a", nil), f.task("pos b", nil)
		view := createBacklogViewViaAPI(t, f.env, f.client, f.token, f.projID, "positions", "table")
		path := "/views/" + view + "/task-positions"
		put := func(items ...map[string]any) (int, envelope) {
			return f.call(f.client, f.token, http.MethodPut, path, map[string]any{"items": items})
		}
		stored := func() map[string]float64 {
			var rows []struct {
				Task     string  `db:"task_id"`
				Position float64 `db:"position"`
			}
			if err := f.env.db.SelectContext(f.env.ctx, &rows, `SELECT task_id, position FROM view_task_positions WHERE view_id = $1`, view); err != nil {
				t.Fatal(err)
			}
			out := map[string]float64{}
			for _, r := range rows {
				out[r.Task] = r.Position
			}
			return out
		}
		if st, e := put(map[string]any{"task_id": a, "position": 1}, map[string]any{"task_id": b, "position": 2}); st >= 300 {
			t.Fatalf("put: %d %+v", st, e)
		}
		_, foreign := f.otherProjectTask()
		for name, bad := range map[string]string{"foreign": foreign, "unknown": uuid.NewString()} {
			if st, _ := put(map[string]any{"task_id": a, "position": 50}, map[string]any{"task_id": bad, "position": 51}); st < 400 {
				t.Errorf("%s task: status %d, want a refusal", name, st)
			}
		}
		if got := stored(); got[a] != 1 || got[b] != 2 || len(got) != 2 {
			t.Errorf("positions after refusals = %v", got)
		}
		if st, e := put(map[string]any{"task_id": b, "position": 7}, map[string]any{"task_id": b, "position": 3}); st >= 300 {
			t.Fatalf("duplicate items: %d %+v", st, e)
		}
		if got := stored(); got[a] != 1 || got[b] != 3 {
			t.Errorf("positions = %v", got)
		}
		if st, e := put(); st >= 500 {
			t.Errorf("no items: %d %+v", st, e)
		}
	})
}

func TestE2EBulkEndpoints_DependencyMap(t *testing.T) {
	t.Parallel()
	f := newBulkFx(t, "bulk-depmap")
	entries := func() []any {
		t.Helper()
		st, e := f.call(f.client, f.token, http.MethodGet, "/automation-dependency-map", nil)
		if st != http.StatusOK {
			t.Fatalf("status %d %+v", st, e)
		}
		if list, ok := e.Data.([]any); ok {
			return list
		}
		data, _ := e.Data.(map[string]any)
		for _, v := range data {
			list, _ := v.([]any)
			return list
		}
		return nil
	}
	if got := entries(); len(got) != 0 {
		t.Fatalf("empty project: %v", got)
	}

	// build makes an automation with one predecessor_done trigger per target.
	build := func(name string, activate bool, targets ...string) {
		t.Helper()
		id := createAutomationViaAPI(t, f.env, f.client, f.token, f.projID, name)
		action := addAutomationNodeViaAPI(t, f.env, f.client, f.token, f.projID, id, "action", "update_task",
			map[string]any{"update": map[string]any{"status_id": f.done}})
		for _, target := range targets {
			trigger := addAutomationNodeViaAPI(t, f.env, f.client, f.token, f.projID, id, "trigger", "predecessor_done",
				map[string]any{"watched_task_ids": []string{f.task("watched by "+name, nil)}, "target_task_id": target})
			addAutomationEdgeViaAPI(t, f.env, f.client, f.token, f.projID, id, trigger["id"].(string), action["id"].(string))
		}
		if activate {
			activateAutomationViaAPI(t, f.env, f.client, f.token, f.projID, id)
		}
	}
	t1, t2, t3, draft := f.task("t1", nil), f.task("t2", nil), f.task("t3", nil), f.task("draft target", nil)
	build("two triggers", true, t1, t2)
	build("one trigger", true, t3)
	build("never activated", false, draft)

	raw, err := json.Marshal(entries())
	if err != nil {
		t.Fatal(err)
	}
	if got := len(entries()); got != 3 {
		t.Errorf("entries = %d, want 3: %s", got, raw)
	}
	for _, target := range []string{t1, t2, t3} {
		if !strings.Contains(string(raw), target) {
			t.Errorf("target %s missing: %s", target, raw)
		}
	}
	if strings.Contains(string(raw), draft) {
		t.Errorf("a draft automation is listed: %s", raw)
	}
}

func TestE2EBulkEndpoints_ConfigBundles(t *testing.T) {
	t.Parallel()
	f := newBulkFx(t, "bulk-bundles")
	role := projectRoleIDByName(t, f.env, f.client, f.token, f.projID, "Editor")
	suffix := uuid.NewString()[:8]

	bundle := func(names ...string) string {
		b := bundledom.Bundle{Schema: bundledom.SchemaV1}
		for _, n := range names {
			handle := n + "-" + suffix
			key := bundledom.CanonicalKey(bundledom.KindAgent, handle)
			b.Resources = append(b.Resources, bundledom.Resource{Key: key, Kind: bundledom.KindAgent, Spec: bundledom.ResourceSpec{AgentSpec: bundledom.AgentSpec{
				Name: n, Handle: handle, AgentType: "llm", LLMProvider: "openai", LLMModel: "gpt-4",
				Skills:  []bundledom.Skill{{Name: "s-" + n, Content: "content " + n}},
				EnvVars: []bundledom.EnvVar{{Key: "KEY", Required: true}},
			}}})
			b.SecretsRequired = append(b.SecretsRequired, bundledom.SecretTarget{Key: key, Var: "KEY"}.String())
		}
		slices.Sort(b.SecretsRequired)
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	agentCount := func() int {
		var n int
		if err := f.env.db.GetContext(f.env.ctx, &n, `SELECT count(*) FROM agents WHERE project_id = $1`, f.projID); err != nil {
			t.Fatal(err)
		}
		return n
	}
	post := func(op string, body map[string]any) (int, envelope) {
		return f.call(f.client, f.token, http.MethodPost, "/config-bundles/"+op, body)
	}
	before := agentCount()

	t.Run("a role that cannot be attached writes nothing", func(t *testing.T) {
		st, e := post("apply", map[string]any{"bundle": bundle("a", "b"), "role_ids": []string{uuid.NewString()}})
		if st < 400 {
			t.Fatalf("status %d %+v", st, e)
		}
		if got := agentCount(); got != before {
			t.Errorf("agents = %d, want %d", got, before)
		}
	})

	var agentIDs []string
	t.Run("apply creates every agent", func(t *testing.T) {
		st, e := post("apply", map[string]any{"bundle": bundle("a", "b", "c"), "role_ids": []string{role}})
		if st != http.StatusOK {
			t.Fatalf("status %d %+v", st, e)
		}
		agentIDs = ids(assertDataMap(t, e)["agents"], "id")
		if len(agentIDs) != 3 || agentCount() != before+3 {
			t.Fatalf("agents = %v", agentIDs)
		}
	})

	t.Run("export returns each agent's own parts", func(t *testing.T) {
		st, e := post("export", map[string]any{"agent_ids": agentIDs})
		if st != http.StatusOK {
			t.Fatalf("status %d %+v", st, e)
		}
		raw, _ := json.Marshal(e.Data)
		var out bundledom.Bundle
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Resources) != 3 {
			t.Fatalf("resources = %d", len(out.Resources))
		}
		for _, r := range out.Resources {
			if len(r.Spec.Skills) != 1 || r.Spec.Skills[0].Name != "s-"+r.Spec.Name || len(r.Spec.EnvVars) != 1 {
				t.Errorf("%s = %+v", r.Spec.Name, r.Spec)
			}
		}
	})

	t.Run("export refuses an agent that is not in the project", func(t *testing.T) {
		if st, e := post("export", map[string]any{"agent_ids": []string{agentIDs[0], uuid.NewString()}}); st != http.StatusNotFound {
			t.Errorf("status %d %+v, want 404", st, e)
		}
		_, foreignTask := f.otherProjectTask()
		if st, e := post("export", map[string]any{"agent_ids": []string{foreignTask}}); st != http.StatusNotFound {
			t.Errorf("status %d %+v, want 404", st, e)
		}
	})

	t.Run("one taken handle blocks the whole bundle", func(t *testing.T) {
		body := map[string]any{"bundle": bundle("a", "d"), "role_ids": []string{role}}
		st, e := post("preview", body)
		if st != http.StatusOK {
			t.Fatalf("preview: %d %+v", st, e)
		}
		preview := assertDataMap(t, e)
		resources, _ := preview["resources"].([]any)
		if preview["can_apply"] != false || len(resources) != 2 {
			t.Fatalf("preview = %v", preview)
		}
		first, _ := resources[0].(map[string]any)
		second, _ := resources[1].(map[string]any)
		if first["handle_conflict"] != true || second["handle_conflict"] != false {
			t.Errorf("conflicts = %v %v", first, second)
		}
		if st, e := post("apply", body); st != http.StatusBadRequest {
			t.Errorf("apply: %d %+v", st, e)
		}
		if got := agentCount(); got != before+3 {
			t.Errorf("agents = %d, want %d", got, before+3)
		}
	})

	t.Run("renaming the taken handle applies", func(t *testing.T) {
		st, e := post("apply", map[string]any{
			"bundle": bundle("a", "d"), "role_ids": []string{role},
			"handle_overrides": map[string]string{"a-" + suffix: "a2-" + suffix},
		})
		if st != http.StatusOK || agentCount() != before+5 {
			t.Errorf("status %d %+v", st, e)
		}
	})

	t.Run("export includes dependent automation and import creates it inactive", func(t *testing.T) {
		var sourceMemberID string
		if err := f.env.db.GetContext(f.env.ctx, &sourceMemberID,
			`SELECT id FROM project_members WHERE project_id = $1 AND account_id = $2`,
			f.projID, agentIDs[0]); err != nil {
			t.Fatal(err)
		}
		autoID := createAutomationViaAPI(t, f.env, f.client, f.token, f.projID, "Bundle Notify "+suffix)
		action := addAutomationNodeViaAPI(t, f.env, f.client, f.token, f.projID, autoID, "action", "trigger_ai_agent",
			map[string]any{"member_id": sourceMemberID, "message": "hello"})
		if action["id"] == nil {
			t.Fatalf("node = %v", action)
		}
		st, e := post("export", map[string]any{"agent_ids": []string{agentIDs[0]}})
		if st != http.StatusOK {
			t.Fatalf("export: %d %+v", st, e)
		}
		raw, _ := json.Marshal(e.Data)
		var out bundledom.Bundle
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Resources) != 2 || out.Resources[1].Kind != bundledom.KindAutomation {
			t.Fatalf("resources = %+v", out.Resources)
		}
		if len(out.References) != 1 || strings.Contains(string(raw), sourceMemberID) {
			t.Fatalf("references = %+v, raw = %s", out.References, raw)
		}
		st, e = post("preview", map[string]any{
			"bundle": string(raw), "role_ids": []string{role},
			"handle_overrides": map[string]string{out.Resources[0].Spec.Handle: out.Resources[0].Spec.Handle + "-copy"},
		})
		if st != http.StatusOK || assertDataMap(t, e)["can_apply"] != true {
			t.Fatalf("preview: %d %+v", st, e)
		}
		st, e = post("apply", map[string]any{
			"bundle": string(raw), "role_ids": []string{role},
			"handle_overrides": map[string]string{out.Resources[0].Spec.Handle: out.Resources[0].Spec.Handle + "-copy"},
		})
		if st != http.StatusOK {
			t.Fatalf("apply: %d %+v", st, e)
		}
		res := assertDataMap(t, e)
		createdAutomations, _ := res["automations"].([]any)
		if len(createdAutomations) != 1 {
			t.Fatalf("created automations = %v", res["automations"])
		}
		newAutoID, _ := createdAutomations[0].(map[string]any)["id"].(string)
		var status string
		if err := f.env.db.GetContext(f.env.ctx, &status, `SELECT status FROM automations WHERE id = $1`, newAutoID); err != nil {
			t.Fatal(err)
		}
		if status != "inactive" {
			t.Errorf("imported automation status = %q, want inactive", status)
		}
		newAgents, _ := res["agents"].([]any)
		if len(newAgents) != 1 {
			t.Fatalf("created agents = %v", res["agents"])
		}
		newAgentID, _ := newAgents[0].(map[string]any)["id"].(string)
		var newMemberID string
		if err := f.env.db.GetContext(f.env.ctx, &newMemberID,
			`SELECT id FROM project_members WHERE project_id = $1 AND account_id = $2`,
			f.projID, newAgentID); err != nil {
			t.Fatal(err)
		}
		var nodeConfig []byte
		if err := f.env.db.GetContext(f.env.ctx, &nodeConfig,
			`SELECT config FROM automation_nodes WHERE automation_id = $1`, newAutoID); err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(nodeConfig, &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg["member_id"] != newMemberID {
			t.Errorf("imported member_id = %v, want %s", cfg["member_id"], newMemberID)
		}
	})
}
