package e2e_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/events"
	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
	"github.com/Paca-AI/api/internal/platform/plugin/plugintest"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

// A plugin serving a request in one project must not be able to announce an
// event of another project, forge a core event, or record a core activity.
func TestE2EPluginRuntime_EventsAndActivities_StayThePluginsOwn(t *testing.T) {
	t.Parallel()
	p := newPluginRuntimeE2EEnv(t, pluginrt.DefaultResourceLimits())
	token := p.issueAdminToken(t)

	seedTaskMemberUser(t, p.env, "hostscope-user", "hostscope1")
	client, memberToken := taskMemberLogin(t, p.env, "hostscope-user", "hostscope1")
	mine := createProjectForTasksViaAPI(t, p.env, client, memberToken)
	other := createProjectForTasksViaAPI(t, p.env, client, memberToken)
	taskID := createTaskViaAPI(t, p.env, client, memberToken, mine, "Host scope")

	name := "com.paca.rt-scope" + strings.ReplaceAll(uuid.NewString(), "-", "")
	namespace := plugindom.KeyNamespace(name)
	p.installAndLoadWASM(t, token, name, buildHostArgsPluginFixture(t),
		[]map[string]any{{
			"method": http.MethodGet, "path": "/projects/:projectId/call",
			// The project gate is what gives the request its project.
			"middlewares": []map[string]any{
				{"name": "authn"},
				{"name": "requireActions", "scope": "project", "actions": []string{"tasks:read"}},
			},
		}}, true)

	sub := p.env.redisClient.Subscribe(p.env.ctx, events.ChannelRealtime)
	t.Cleanup(func() { _ = sub.Close() })
	if _, err := sub.Receive(p.env.ctx); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	call := func(query url.Values) bool {
		t.Helper()
		resp := p.doPlugin(t, http.MethodGet,
			"/api/v1/plugins/"+name+"/projects/"+mine+"/call?"+query.Encode(), memberToken, nil)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			OK uint32 `json:"ok"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode %q: %v", raw, err)
		}
		return out.OK == 1
	}
	emit := func(topic, projectID string) bool {
		t.Helper()
		return call(url.Values{"fn": {"event_emit"}, "topic": {topic}, "payload": {`{"project_id":"` + projectID + `"}`}})
	}
	record := func(activityType string) bool {
		t.Helper()
		return call(url.Values{"fn": {"activity_record"}, "payload": {
			`{"task_id":"` + taskID + `","activity_type":"` + activityType + `"}`,
		}})
	}

	for _, refused := range []struct{ topic, project string }{
		{"iam.changed", mine},
		{"task.updated", mine},
		{"time_logging.entry_created", mine}, // another plugin's
		{namespace + ".done", other},
	} {
		if emit(refused.topic, refused.project) {
			t.Errorf("event_emit(%s, project %s) was accepted", refused.topic, refused.project)
		}
	}
	if !emit(namespace+".done", mine) {
		t.Fatal("event_emit of the plugin's own event was refused")
	}

	// The accepted event is the first from this plugin on the channel, so
	// none of the refused ones was published.
	deadline := time.After(10 * time.Second)
	for received := false; !received; {
		select {
		case msg := <-sub.Channel():
			var got struct{ Type, Source string }
			if err := json.Unmarshal([]byte(msg.Payload), &got); err != nil || got.Source != name {
				continue
			}
			if got.Type != namespace+".done" {
				t.Fatalf("a refused event was published: %s", msg.Payload)
			}
			received = true
		case <-deadline:
			t.Fatal("the plugin's own event was not published")
		}
	}

	for _, forged := range []string{"task.created", "task.updated", "comment"} {
		if record(forged) {
			t.Errorf("activity_record(%s) was accepted", forged)
		}
	}
	if !record("task.checklist.created") {
		t.Fatal("activity_record of a plugin activity was refused")
	}
}

// The core read functions, called while serving a request in one project,
// return nothing of another.
func TestE2EPluginRuntime_CoreReads_StayInTheRequestsProject(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	seedTaskMemberUser(t, env, "corereads-user", "corereads1")
	client, token := taskMemberLogin(t, env, "corereads-user", "corereads1")
	mine := createProjectForTasksViaAPI(t, env, client, token)
	other := createProjectForTasksViaAPI(t, env, client, token)
	myTask := createTaskViaAPI(t, env, client, token, mine, "Mine")
	otherTask := createTaskViaAPI(t, env, client, token, other, "Theirs")
	if _, err := env.db.ExecContext(t.Context(), `
		WITH g AS (INSERT INTO project_groups (name) VALUES ('g') RETURNING id),
		r AS (INSERT INTO roles (name, policy) VALUES ('Group reader', '{"version":"2026-10-01","statements":[]}') RETURNING id),
		p AS (UPDATE projects SET project_group_id = (SELECT id FROM g) WHERE id = $1)
		INSERT INTO project_group_members (group_id, account_id, role_id)
		SELECT g.id, u.id, r.id FROM g, r, users u WHERE u.username = 'corereads-user'`, mine); err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	wasmDir := t.TempDir()
	store, err := pluginrt.NewStore(env.ctx, pluginrt.StoreConfig{Store: "local", WASMDir: wasmDir})
	if err != nil {
		t.Fatal(err)
	}
	rt := pluginrt.NewRuntime(store, pluginrt.HostServices{DB: env.db.DB, Log: log}, pluginrt.DefaultResourceLimits(), log)

	for fn, args := range map[string]struct{ own, foreign string }{
		"tasks_list":   {mine, other},
		"project_get":  {mine, other},
		"members_list": {mine, other},
		"task_get":     {myTask, otherTask},
	} {
		t.Run(fn, func(t *testing.T) {
			name := "com.paca.reads-" + strings.ReplaceAll(fn, "_", "-")
			if err := os.MkdirAll(filepath.Join(wasmDir, name), 0o750); err != nil {
				t.Fatal(err)
			}
			strArg := []byte{plugintest.I64, plugintest.I64}
			if err := os.WriteFile(filepath.Join(wasmDir, name, "backend.wasm"),
				plugintest.ForwardingGuest(fn, strArg, strArg), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := rt.Load(env.ctx, plugindom.Plugin{
				ID: uuid.New(), Name: name, Enabled: true,
				Manifest: plugindom.PluginManifest{Backend: &plugindom.BackendManifest{}},
			}); err != nil {
				t.Fatalf("load: %v", err)
			}
			t.Cleanup(func() { rt.Unload(env.ctx, name) })

			ctx := pluginrt.WithPluginRequest(env.ctx, &pluginrt.HTTPRequest{ProjectID: mine})
			refused := func(raw []byte) bool { return strings.HasPrefix(string(raw), `{"error":`) }

			own, err := rt.HandleRequest(ctx, name, []byte(args.own))
			if err != nil || refused(own) {
				t.Fatalf("own project: %s %v", own, err)
			}
			if fn == "members_list" && !strings.Contains(string(own), `"role_name":"Admin, Group reader"`) {
				t.Errorf("members without the role held through the project's group: %s", own)
			}
			foreign, err := rt.HandleRequest(ctx, name, []byte(args.foreign))
			if err != nil || !refused(foreign) {
				t.Fatalf("another project's data was returned: %s %v", foreign, err)
			}
			// Outside a request the plugin is trusted across projects.
			unscoped, err := rt.HandleRequest(env.ctx, name, []byte(args.foreign))
			if err != nil || refused(unscoped) {
				t.Fatalf("without a request: %s %v", unscoped, err)
			}
		})
	}
}
