package e2e_test

// End-to-end coverage of GHSA-q6g7-6rw4-r4ff MED-02: routes that reach a task,
// document, agent, workflow or environment indirectly (configuration export,
// conversation messages and retry, activity logs) refuse what a role's Deny
// refuses on the entity itself.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

type bypassFx struct {
	t         *testing.T
	env       *e2eEnv
	owner     *http.Client
	projectID string
	base      string
}

func newBypassFx(t *testing.T, name string) *bypassFx {
	t.Helper()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	projectID := createProject(t, env, owner, name)
	return &bypassFx{t: t, env: env, owner: owner, projectID: projectID, base: "/api/v1/projects/" + projectID}
}

func (f *bypassFx) create(path string, body map[string]any) string {
	f.t.Helper()
	return createdID(f.t, mustDoJSON(f.t, f.env, f.owner, http.MethodPost, f.base+path, body, http.StatusCreated))
}

func (f *bypassFx) agent(handle string, overrides map[string]any) string {
	f.t.Helper()
	body := llmAgentBody(builtinProjectRole(f.t, f.env, f.projectID, "Editor"), handle, overrides)
	body["system_prompt"] = "prompt of " + handle
	return f.create("/agents", body)
}

// member seeds a user whose only role allows everything in the project but
// what denies refuse, and returns their login and member id.
func (f *bypassFx) member(username string, denies ...map[string]any) (*http.Client, string) {
	f.t.Helper()
	statements := append([]map[string]any{
		allow([]string{"projects:read"}, "project/"+f.projectID),
		allow([]string{"*"}, "project/"+f.projectID+"/*"),
	}, denies...)
	return f.memberWith(username, statements...)
}

// memberWith is member for a role made of exactly statements.
func (f *bypassFx) memberWith(username string, statements ...map[string]any) (*http.Client, string) {
	f.t.Helper()
	role := createRole(f.t, f.env, f.owner, f.base+"/roles", "role-"+username, policyOf(statements...))
	userID := newUser(f.t, f.env, username)
	memberID := addMember(f.t, f.env, f.owner, f.projectID, userID, role)
	return newLoggedInClient(f.t, f.env, username, rulesPassword), memberID
}

// entity is the resource name of one child of the project.
func (f *bypassFx) entity(kind, id string) string {
	return "project/" + f.projectID + "/" + kind + "/" + id
}

func (f *bypassFx) memberOf(agentID string) string {
	f.t.Helper()
	var id string
	if err := f.env.db.Get(&id, `SELECT id FROM project_members WHERE project_id = $1 AND account_id = $2`, f.projectID, agentID); err != nil {
		f.t.Fatalf("find agent member: %v", err)
	}
	return id
}

func rawData(t *testing.T, out envelope) string {
	t.Helper()
	raw, err := json.Marshal(out.Data)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestE2ESecondaryIAM_ConfigBundleExport(t *testing.T) {
	t.Parallel()
	f := newBypassFx(t, "bundle bypass")

	open := f.agent("open-agent", nil)
	secret := f.agent("secret-agent", nil)

	automation := func(name, targetAgent string) string {
		id := f.create("/automations", map[string]any{"name": name})
		f.create("/automations/"+id+"/nodes", map[string]any{
			"kind": "action", "type": "trigger_ai_agent", "pos_x": 0, "pos_y": 0,
			"config": map[string]any{"member_id": f.memberOf(targetAgent), "message": "message of " + name},
		})
		return id
	}
	hidden := automation("hidden-flow", open)
	toSecret := automation("secret-flow", secret)

	client, _ := f.member("exporter",
		deny([]string{"agents:read"}, f.entity("agent", secret)),
		deny([]string{"workflows:read"}, f.entity("workflow", hidden)),
	)
	export := f.base + "/config-bundles/export"

	t.Run("a denied agent named directly is refused", func(t *testing.T) {
		expectStatus(t, f.env, client, http.MethodPost, export, map[string]any{"agent_ids": []string{secret}}, http.StatusForbidden)
	})

	t.Run("a denied automation named directly is refused", func(t *testing.T) {
		expectStatus(t, f.env, client, http.MethodPost, export, map[string]any{"automation_ids": []string{hidden}}, http.StatusForbidden)
	})

	t.Run("a denied automation does not travel with its agent", func(t *testing.T) {
		out := mustDoJSON(t, f.env, client, http.MethodPost, export, map[string]any{"agent_ids": []string{open}}, http.StatusOK)
		if raw := rawData(t, out); strings.Contains(raw, "hidden-flow") {
			t.Errorf("bundle carries the denied automation: %s", raw)
		}
	})

	t.Run("an automation cannot pull in a denied agent", func(t *testing.T) {
		status, out := doJSON(t, f.env, client, http.MethodPost, export, map[string]any{"automation_ids": []string{toSecret}})
		if raw := rawData(t, out); strings.Contains(raw, "prompt of secret-agent") {
			t.Errorf("status %d: bundle carries the denied agent: %s", status, raw)
		}
		if status == http.StatusOK {
			t.Errorf("export that needs a denied agent answered 200")
		}
	})

	t.Run("the owner still exports everything", func(t *testing.T) {
		out := mustDoJSON(t, f.env, f.owner, http.MethodPost, export,
			map[string]any{"automation_ids": []string{hidden, toSecret}}, http.StatusOK)
		for _, want := range []string{"hidden-flow", "secret-flow", "prompt of open-agent", "prompt of secret-agent"} {
			if !strings.Contains(rawData(t, out), want) {
				t.Errorf("owner's bundle lacks %q", want)
			}
		}
	})
}

func TestE2ESecondaryIAM_ConversationRoutes(t *testing.T) {
	t.Parallel()
	f := newBypassFx(t, "conversation bypass")

	open := f.agent("open-agent", nil)
	secret := f.agent("secret-agent", nil)
	envID := f.create("/environments", map[string]any{"name": "locked-env"})

	client, memberID := f.member("chatter",
		deny([]string{"conversations:read", "conversations:write"}, f.entity("agent", secret)),
		deny([]string{"environments:read"}, f.entity("environment", envID)),
	)
	taskID := f.create("/tasks", map[string]any{"title": "work"})

	conversation := func(agentID, trigger, status string, environment *string) string {
		member := uuid.MustParse(memberID)
		c := &agentdom.AgentConversation{
			ID: uuid.New(), AgentID: uuid.MustParse(agentID), ProjectID: uuid.MustParse(f.projectID),
			TriggerType: trigger, TriggeredByMemberID: &member, Status: status,
			CreatedAt: time.Now(), UpdatedAt: time.Now(),
		}
		if trigger == "task_assigned" {
			task := uuid.MustParse(taskID)
			c.TaskID = &task
		}
		if environment != nil {
			e := uuid.MustParse(*environment)
			c.EnvironmentID = &e
		}
		if err := f.env.agentRepo.CreateConversation(f.env.ctx, c); err != nil {
			t.Fatalf("create conversation: %v", err)
		}
		return f.base + "/conversations/" + c.ID.String()
	}
	message := map[string]any{"message": "do it"}

	t.Run("an allowed agent still answers", func(t *testing.T) {
		chat := conversation(open, "chat_message", "running", nil)
		expectStatus(t, f.env, client, http.MethodGet, chat, nil, http.StatusOK)
		expectStatus(t, f.env, client, http.MethodGet, chat+"/events", nil, http.StatusOK)
		expectStatus(t, f.env, client, http.MethodPost, chat+"/messages", message, http.StatusOK)
		expectStatus(t, f.env, client, http.MethodPost,
			conversation(open, "task_assigned", "failed", nil)+"/retry", nil, http.StatusCreated)
	})

	t.Run("a denied agent is refused on every conversation route", func(t *testing.T) {
		chat := conversation(secret, "chat_message", "running", nil)
		expectStatus(t, f.env, client, http.MethodGet, chat, nil, http.StatusForbidden)
		expectStatus(t, f.env, client, http.MethodGet, chat+"/events", nil, http.StatusForbidden)
		expectStatus(t, f.env, client, http.MethodPost, chat+"/messages", message, http.StatusForbidden)
		expectStatus(t, f.env, client, http.MethodPost, chat+"/stop", nil, http.StatusForbidden)
		expectStatus(t, f.env, client, http.MethodDelete, chat, nil, http.StatusForbidden)
		expectStatus(t, f.env, client, http.MethodPost,
			conversation(secret, "task_assigned", "failed", nil)+"/retry", nil, http.StatusForbidden)

		data := assertDataMap(t, mustDoJSON(t, f.env, client, http.MethodGet, f.base+"/conversations", nil, http.StatusOK))
		listed, _ := data["items"].([]any)
		for _, item := range listed {
			if m, _ := item.(map[string]any); m["agent_id"] == secret {
				t.Errorf("the list shows a conversation of the denied agent: %v", m["id"])
			}
		}
		if len(listed) == 0 {
			t.Errorf("the list is empty, want the allowed agent's conversations")
		}
	})

	t.Run("the permission probe realtime asks refuses the denied agent's conversations", func(t *testing.T) {
		resource := func(url string) string {
			return "project/" + f.projectID + "/conversation/" + url[strings.LastIndex(url, "/")+1:]
		}
		body := map[string]any{"checks": []map[string]any{
			{"action": "conversations:read", "resource": resource(conversation(open, "task_assigned", "failed", nil))},
			{"action": "conversations:read", "resource": resource(conversation(secret, "task_assigned", "failed", nil))},
		}}
		data := assertDataMap(t, mustDoJSON(t, f.env, client, http.MethodPost, f.base+"/members/me/permissions/check", body, http.StatusOK))
		if got := fmt.Sprint(data["allowed"]); got != "[true false]" {
			t.Errorf("allowed = %s, want [true false]", got)
		}
	})

	t.Run("a role limited by conversation.agent_id reads that agent's conversations", func(t *testing.T) {
		own := allow([]string{"conversations:read"}, "project/"+f.projectID+"/*")
		own["conditions"] = map[string]any{"StringEquals": map[string]any{"conversation.agent_id": open}}
		// The list route's gate is on the project itself, which has no agent
		// for the condition to match, so it takes a grant of its own.
		reader, _ := f.memberWith("own-agent-reader",
			allow([]string{"projects:read", "conversations:read"}, "project/"+f.projectID), own)

		chat := conversation(open, "task_assigned", "failed", nil)
		expectStatus(t, f.env, reader, http.MethodGet, chat, nil, http.StatusOK)
		expectStatus(t, f.env, reader, http.MethodGet, conversation(secret, "task_assigned", "failed", nil), nil, http.StatusForbidden)

		data := assertDataMap(t, mustDoJSON(t, f.env, reader, http.MethodGet, f.base+"/conversations", nil, http.StatusOK))
		listed, _ := data["items"].([]any)
		if len(listed) == 0 {
			t.Errorf("the list is empty, want open-agent's conversations")
		}
		for _, item := range listed {
			if m, _ := item.(map[string]any); m["agent_id"] != open {
				t.Errorf("the list shows another agent's conversation: %v", m["id"])
			}
		}
	})

	t.Run("a denied environment cannot be driven through a conversation", func(t *testing.T) {
		// Its own agent: the running chat above fills open-agent's one slot.
		idle := f.agent("idle-agent", nil)
		chat := conversation(idle, "chat_message", "finished", &envID)
		expectStatus(t, f.env, client, http.MethodPost, chat+"/messages", message, http.StatusForbidden)
	})

	t.Run("a retry is judged on the environment it will run in", func(t *testing.T) {
		pinned := f.agent("pinned-agent", nil)
		if _, err := f.env.db.ExecContext(f.env.ctx, `UPDATE agents SET default_environment_id = $1 WHERE id = $2`, envID, pinned); err != nil {
			t.Fatalf("set default environment: %v", err)
		}
		expectStatus(t, f.env, client, http.MethodPost,
			conversation(pinned, "task_assigned", "failed", nil)+"/retry", nil, http.StatusForbidden)
	})
}

func TestE2ESecondaryIAM_ActivityLogs(t *testing.T) {
	t.Parallel()
	f := newBypassFx(t, "activity bypass")

	agentID := f.agent("busy-agent", nil)
	agentMember := f.memberOf(agentID)
	openTask := f.create("/tasks", map[string]any{"title": "open task"})
	secretTask := f.create("/tasks", map[string]any{"title": "secret task"})
	openDoc := f.create("/docs", map[string]any{"title": "open doc"})
	secretDoc := f.create("/docs", map[string]any{"title": "secret doc"})

	// The log is written by a worker the e2e server does not run, so the
	// entries are seeded, all by the agent so both logs show them.
	for entity, ids := range map[string][]string{"task": {openTask, secretTask}, "doc": {openDoc, secretDoc}} {
		for _, id := range ids {
			if _, err := f.env.db.ExecContext(f.env.ctx, `
				INSERT INTO activities (id, project_id, entity_type, entity_id, actor_id, activity_type, content, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, 'comment', '{"text":"a comment"}', now(), now())`,
				uuid.New(), f.projectID, entity, id, agentMember); err != nil {
				t.Fatalf("seed activity: %v", err)
			}
		}
	}

	client, _ := f.member("watcher",
		deny([]string{"tasks:read"}, f.entity("task", secretTask)),
		deny([]string{"docs:read"}, f.entity("doc", secretDoc)),
	)

	seen := func(t *testing.T, who *http.Client, path string) []string {
		t.Helper()
		data := assertDataMap(t, mustDoJSON(t, f.env, who, http.MethodGet, path, nil, http.StatusOK))
		items, _ := data["items"].([]any)
		var ids []string
		for _, item := range items {
			m, _ := item.(map[string]any)
			id, _ := m["entity_id"].(string)
			if id == "" { // the agent log names it source_id
				id, _ = m["source_id"].(string)
			}
			if slices.Contains([]string{openTask, secretTask, openDoc, secretDoc}, id) && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		return ids
	}
	sorted := func(ids ...string) []string { slices.Sort(ids); return ids }

	// Denies on attributes are answered from the entity's row, for every kind.
	folder := f.create("/docs/folders", map[string]any{"name": "private"})
	mustDoJSON(t, f.env, f.owner, http.MethodPatch, f.base+"/docs/"+secretDoc, map[string]any{"folder_id": folder}, http.StatusOK)
	var statusID string
	if err := f.env.db.Get(&statusID, `SELECT id FROM task_statuses WHERE project_id = $1 AND category = 'done' LIMIT 1`, f.projectID); err != nil {
		t.Fatalf("find status: %v", err)
	}
	mustDoJSON(t, f.env, f.owner, http.MethodPatch, f.base+"/tasks/"+secretTask, map[string]any{"status_id": statusID}, http.StatusOK)
	when := func(action, kind string, condition map[string]any) map[string]any {
		d := deny([]string{action}, f.entity(kind, "*"))
		d["conditions"] = condition
		return d
	}
	byAttribute, _ := f.member("by-attribute",
		when("tasks:read", "task", map[string]any{"In": map[string]any{"task.status_category": []string{"done"}}}),
		when("docs:read", "doc", map[string]any{"In": map[string]any{"doc.ancestor_folder_ids": []string{folder}}}),
		when("views:read", "view", map[string]any{"In": map[string]any{"view.sprint_id": []string{uuid.NewString()}}}),
		when("environments:read", "environment", map[string]any{"In": map[string]any{"environment.type": []string{"kubernetes"}}}),
		when("agents:read", "agent", map[string]any{"In": map[string]any{"agent.environment_id": []string{uuid.NewString()}}}),
		deny([]string{"sprints:read"}, f.entity("sprint", "*")),
		deny([]string{"workflows:read"}, f.entity("workflow", uuid.NewString())),
	)
	t.Run("denies by attribute", func(t *testing.T) {
		got := seen(t, byAttribute, f.base+"/activities?page_size=200")
		if want := sorted(openTask, openDoc); !slices.Equal(got, want) {
			t.Errorf("entities shown = %v, want %v", got, want)
		}
	})

	for name, path := range map[string]string{
		"project log": f.base + "/activities?page_size=200",
		"agent log":   f.base + "/agents/" + agentID + "/activities?page_size=200",
	} {
		t.Run(name, func(t *testing.T) {
			if got, want := seen(t, client, path), sorted(openTask, openDoc); !slices.Equal(got, want) {
				t.Errorf("entities shown = %v, want %v", got, want)
			}
			if got, want := seen(t, f.owner, path), sorted(openTask, secretTask, openDoc, secretDoc); !slices.Equal(got, want) {
				t.Errorf("owner sees %v, want %v", got, want)
			}
		})
	}
}
