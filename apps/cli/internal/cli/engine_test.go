package cli

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func engineSetup(t *testing.T) (*fakePaca, map[string]string) {
	t.Helper()
	t.Setenv("PACA_CONFIG_DIR", t.TempDir())
	paca := newFakePaca(t)
	paca.data("GET /api/v1/projects", map[string]any{"items": []any{
		map[string]any{"id": projectUUID, "name": "Paca", "task_id_prefix": "PACA"},
	}})
	return paca, map[string]string{"PACA_API_URL": paca.URL, "PACA_API_KEY": "key-1"}
}

func TestListResolvesTheProjectAndSendsTheKey(t *testing.T) {
	paca, env := engineSetup(t)
	tasks := "GET /api/v1/projects/" + projectUUID + "/tasks"
	paca.data(tasks, map[string]any{"items": []any{}})

	code, _, stderr := run(t, env, "task", "list", "-p", "PACA", "--json")

	require.Equal(t, exitOK, code, stderr)
	calls := paca.calls(tasks)
	require.Len(t, calls, 1)
	assert.Equal(t, "key-1", calls[0].APIKey)
	assert.Empty(t, calls[0].Authorization)
}

func TestCreateSendsFlagsAndFieldsInTheBody(t *testing.T) {
	paca, env := engineSetup(t)
	paca.data("POST /api/v1/projects", map[string]any{"id": projectUUID})

	code, _, stderr := run(t, env, "project", "create", "--name", "New", "--prefix", "NEW", "-f", `extra:={"a":1}`)

	require.Equal(t, exitOK, code, stderr)
	calls := paca.calls("POST /api/v1/projects")
	require.Len(t, calls, 1)
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(calls[0].Body), &body))
	assert.Equal(t, map[string]any{"name": "New", "task_id_prefix": "NEW", "extra": map[string]any{"a": float64(1)}}, body)

	code, _, stderr = run(t, env, "project", "create")
	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr, "--name is required")
}

func TestDeleteNeedsYesWhenThereIsNobodyToAsk(t *testing.T) {
	paca, env := engineSetup(t)
	taskPath := "/api/v1/projects/" + projectUUID + "/tasks/" + agentUUID
	paca.on("DELETE "+taskPath, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })

	code, _, stderr := run(t, env, "task", "delete", agentUUID, "-p", projectUUID)
	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr, "--yes")
	assert.Empty(t, paca.calls("DELETE "+taskPath))

	code, _, stderr = run(t, env, "task", "delete", agentUUID, "-p", projectUUID, "--yes")
	require.Equal(t, exitOK, code, stderr)
	assert.Len(t, paca.calls("DELETE "+taskPath), 1)
}

func TestExitCodes(t *testing.T) {
	paca, env := engineSetup(t)
	fail := func(status int) int {
		paca.on("GET /api/v1/projects/"+projectUUID, plainJSON(status, map[string]any{"success": false, "error": "no"}))
		code, _, _ := run(t, env, "project", "view", projectUUID)
		return code
	}

	assert.Equal(t, exitAuth, fail(http.StatusUnauthorized))
	assert.Equal(t, exitConflict, fail(http.StatusConflict))
	assert.Equal(t, exitError, fail(http.StatusForbidden))

	env["PACA_API_URL"] = "http://127.0.0.1:1"
	code, _, _ := run(t, env, "project", "view", projectUUID)
	assert.Equal(t, exitUnreachable, code)

	code, _, stderr := run(t, map[string]string{}, "project", "view", projectUUID)
	assert.Equal(t, exitAuth, code)
	assert.Contains(t, stderr, "paca auth login")
}

func TestTasksAreShownByNameAndUpdateMeansEdit(t *testing.T) {
	paca, env := engineSetup(t)
	base := "/api/v1/projects/" + projectUUID
	task := map[string]any{
		"id": agentUUID, "project_id": projectUUID, "task_number": 1, "title": "One",
		"status_id": "s-1", "task_type_id": "t-gone",
	}
	paca.data("GET "+base+"/tasks", map[string]any{"items": []any{task}})
	paca.data("PATCH "+base+"/tasks/"+agentUUID, task)
	paca.data("GET "+base+"/task-statuses", []any{map[string]any{"id": "s-1", "name": "In review"}})
	paca.on("GET "+base+"/task-types", plainJSON(http.StatusForbidden, map[string]any{"success": false}))

	code, out, stderr := run(t, env, "task", "list", "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, out, "In review")
	assert.NotContains(t, out, "s-1")

	code, out, stderr = run(t, env, "task", "update", agentUUID, "-p", projectUUID, "--title", "Two")
	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, out, "status: In review")
	assert.Contains(t, out, "type: t-gone", "an id that cannot be named stays")
	require.Len(t, paca.calls("PATCH "+base+"/tasks/"+agentUUID), 1)

	code, out, stderr = run(t, env, "task", "list", "-p", projectUUID, "--json")
	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, out, `"status_id": "s-1"`, "scripts get the answer as the API sent it")
}

func TestDocumentsTakeAPathAndShowTheirFolder(t *testing.T) {
	paca, env := engineSetup(t)
	base := "/api/v1/projects/" + projectUUID
	doc := map[string]any{"id": agentUUID, "project_id": projectUUID, "title": "Deploying", "folder_id": "f-2"}
	paca.data("GET "+base+"/docs/by-path", doc)
	paca.data("GET "+base+"/docs/"+agentUUID, doc)
	// Folders are listed a level at a time, so this one is asked for its path.
	paca.data("GET "+base+"/docs/folders/f-2/path", map[string]any{"items": []any{
		map[string]any{"id": "f-1", "name": "Guides"},
		map[string]any{"id": "f-2", "name": "Ops", "parent_id": "f-1"},
	}})

	code, out, stderr := run(t, env, "doc", "view", "Guides/Ops/Deploying", "-p", projectUUID)

	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, out, "folder: Guides/Ops\n")
	calls := paca.calls("GET " + base + "/docs/by-path")
	require.Len(t, calls, 1)
	assert.Equal(t, "path=Guides%2FOps%2FDeploying", calls[0].Query)
}

func TestDownloadSavesUnderTheFilesOwnNameAndKeepsExistingFiles(t *testing.T) {
	paca, env := engineSetup(t)
	node := "/api/v1/projects/" + projectUUID + "/files/nodes/" + agentUUID
	paca.data("GET "+node+"/download-url", map[string]any{"url": paca.URL + "/storage/x", "name": "../../notes.txt"})
	paca.on("GET /storage/x", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("hello")) })
	t.Chdir(t.TempDir())

	code, _, stderr := run(t, env, "file", "download", agentUUID, "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	got, err := os.ReadFile("notes.txt")
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got))
	assert.Empty(t, paca.calls("GET /storage/x")[0].APIKey, "storage gets no Paca credential")

	code, _, stderr = run(t, env, "file", "download", agentUUID, "-p", projectUUID)
	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr, "exists")
}

func TestAColumnCanReachIntoAnObject(t *testing.T) {
	paca, env := engineSetup(t)
	paca.data("GET /api/v1/projects/"+projectUUID+"/tasks/"+agentUUID+"/attachments", map[string]any{"items": []any{
		map[string]any{"id": "a-1", "file": map[string]any{"file_name": "table.csv", "file_size": 19}},
	}})

	code, out, stderr := run(t, env, "task", "attachment", "list", agentUUID, "-p", projectUUID)

	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, out, "table.csv")
	assert.Contains(t, out, "19")
}

func TestAListUnderItsOwnNameIsPrintedAsATable(t *testing.T) {
	paca, env := engineSetup(t)
	paca.data("GET /api/v1/plugins", map[string]any{"plugins": []any{
		map[string]any{"id": "p-1", "name": "com.paca.github", "version": "1.2.0", "enabled": true},
	}})

	code, out, stderr := run(t, env, "plugin", "list")

	require.Equal(t, exitOK, code, stderr)
	assert.Regexp(t, `^NAME +VERSION +ENABLED +ID\ncom\.paca\.github +1\.2\.0 +true +p-1\n$`, out)
}

func TestAPluginIsNamedByItsName(t *testing.T) {
	paca, env := engineSetup(t)
	paca.data("GET /api/v1/plugins", map[string]any{"plugins": []any{map[string]any{"id": agentUUID, "name": "com.paca.gitea"}}})
	paca.data("PATCH /api/v1/admin/plugins/"+agentUUID, map[string]any{"id": agentUUID})

	code, _, stderr := run(t, env, "admin", "plugin", "edit", "com.paca.gitea", "--enabled", "false")

	require.Equal(t, exitOK, code, stderr)
	require.Len(t, paca.calls("PATCH /api/v1/admin/plugins/"+agentUUID), 1)

	paca.data("PATCH /api/v1/admin/plugin-extension-settings", map[string]any{})
	code, _, stderr = run(t, env, "admin", "plugin", "extension-settings", "--plugin", "com.paca.gitea", "--point", "sidebar", "--settings", "{}")

	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, paca.calls("PATCH /api/v1/admin/plugin-extension-settings")[0].Body, `"plugin_id":"`+agentUUID+`"`)
}

func TestRolesAreNamedInTheirOwnScope(t *testing.T) {
	paca, env := engineSetup(t)
	base := "/api/v1/projects/" + projectUUID
	paca.data("GET "+base+"/roles", []any{map[string]any{"id": "project-editor", "name": "Editor"}})
	paca.data("GET /api/v1/admin/roles", []any{map[string]any{"id": "global-editor", "name": "Editor"}})
	paca.data("POST "+base+"/members", map[string]any{})
	paca.data("PUT /api/v1/admin/users/"+agentUUID+"/roles", map[string]any{})

	code, _, stderr := run(t, env, "member", "add", "-p", projectUUID, "--user", agentUUID, "--role", "editor")
	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, paca.calls("POST " + base + "/members")[0].Body, `"role_ids":["project-editor"]`)

	code, _, stderr = run(t, env, "admin", "user", "set-roles", agentUUID, "--role", "Editor")
	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, paca.calls("PUT /api/v1/admin/users/" + agentUUID + "/roles")[0].Body, `"global-editor"`)
}

func TestArgumentsTakeNames(t *testing.T) {
	paca, env := engineSetup(t)
	base := "/api/v1/projects/" + projectUUID
	paca.data("GET "+base+"/agents", []any{map[string]any{"id": agentUUID, "name": "Builder", "handle": "builder"}})
	paca.data("GET "+base+"/agents/"+agentUUID, map[string]any{"id": agentUUID})

	code, _, stderr := run(t, env, "agent", "view", "@builder", "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	require.Len(t, paca.calls("GET "+base+"/agents/"+agentUUID), 1)

	code, _, stderr = run(t, env, "agent", "view", "nobody", "-p", projectUUID)
	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr, `no agent called "nobody"`)
}

func TestRepositoriesAreNamedByTheirPath(t *testing.T) {
	paca, env := engineSetup(t)
	base := "/api/v1/projects/" + projectUUID
	paca.data("GET "+base+"/git/repositories", []any{map[string]any{"id": agentUUID, "full_path": "acme/widgets"}})
	paca.data("GET "+base+"/git/repositories/"+agentUUID+"/issues", map[string]any{"items": []any{}})
	paca.data("POST "+base+"/tasks/"+projectUUID+"/git/branches", map[string]any{})

	code, stdout, stderr := run(t, env, "repo", "list", "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, stdout, "acme/widgets")

	code, _, stderr = run(t, env, "issue", "list", "acme/widgets", "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	require.Len(t, paca.calls("GET "+base+"/git/repositories/"+agentUUID+"/issues"), 1)

	code, _, stderr = run(t, env, "task", "git", "link-branch", projectUUID, "--repository", "acme/widgets", "--branch", "main", "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	calls := paca.calls("POST " + base + "/tasks/" + projectUUID + "/git/branches")
	require.Len(t, calls, 1)
	assert.Contains(t, calls[0].Body, agentUUID)
}

func TestAFileOrDiffIsPrintedAsItIs(t *testing.T) {
	paca, env := engineSetup(t)
	repo := "/api/v1/projects/" + projectUUID + "/git/repositories/" + agentUUID
	paca.data("GET "+repo+"/files", map[string]any{"path": "a.txt", "content": []byte("line one\nline two\n")})
	paca.data("GET "+repo+"/change-requests/7/diff", map[string]any{"text": "--- a\n+++ b\n"})

	code, stdout, stderr := run(t, env, "repo", "file", agentUUID, "--path", "a.txt", "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	assert.Equal(t, "line one\nline two\n", stdout)

	code, stdout, stderr = run(t, env, "pr", "diff", agentUUID, "7", "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	assert.Equal(t, "--- a\n+++ b\n", stdout)

	code, stdout, stderr = run(t, env, "pr", "diff", agentUUID, "7", "--json", "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	assert.JSONEq(t, `{"text":"--- a\n+++ b\n"}`, stdout)
}

// The approvals route refuses a request with no body at all.
func TestAWriteWithNothingToSetStillSendsAnObject(t *testing.T) {
	paca, env := engineSetup(t)
	approvals := "/api/v1/projects/" + projectUUID + "/git/repositories/" + agentUUID + "/change-requests/7/approvals"
	paca.data("POST "+approvals, map[string]any{})

	code, _, stderr := run(t, env, "pr", "approve", agentUUID, "7", "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	calls := paca.calls("POST " + approvals)
	require.Len(t, calls, 1)
	assert.JSONEq(t, `{}`, calls[0].Body)
}

// A spec written in the wrong order would put its markers in the flag's name.
func TestEveryFlagSpecParsesToAPlainName(t *testing.T) {
	plain := regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	for _, o := range ops {
		for _, f := range parseFlags(o.flags) {
			assert.Regexp(t, plain, f.name, "%s: %q", o.cmd, o.flags)
			assert.Contains(t, flagKinds, f.kind, "%s: %q", o.cmd, o.flags)
		}
	}
}

// The hint to read on names the flag the command has, and survives the ids
// being named.
func TestListsSayHowToReadOn(t *testing.T) {
	paca, env := engineSetup(t)
	base := "/api/v1/projects/" + projectUUID
	paca.data("GET "+base+"/tasks", map[string]any{
		"items":       []any{map[string]any{"id": agentUUID, "project_id": projectUUID, "task_number": 1}},
		"next_cursor": "abc",
	})

	code, _, stderr := run(t, env, "task", "list", "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, stderr, "More: --cursor abc (or --all)")

	paca.data("GET "+base+"/conversations/"+agentUUID+"/events", map[string]any{
		"items": []any{map[string]any{
			"event_type": "agent_message_chunk", "event_source": "agent",
			"payload": map[string]any{"content": map[string]any{"type": "text", "text": "Hello there"}},
		}},
		"next_cursor": "n", "prev_cursor": "p", "total": 9,
	})
	code, events, stderr := run(t, env, "conversation", "events", agentUUID, "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	assert.Regexp(t, `agent_message_chunk\s+agent\s+Hello there`, events)
	assert.Contains(t, stderr, "Showing 1 of 9. Older: --before p")
	assert.NotContains(t, stderr, "--cursor")

	paca.on("GET "+base+"/files/nodes", func(w http.ResponseWriter, req *http.Request) {
		offset, _ := strconv.Atoi(req.URL.Query().Get("offset"))
		plainJSON(http.StatusOK, map[string]any{"success": true, "data": map[string]any{
			"items":  []any{map[string]any{"name": "f" + strconv.Itoa(offset)}},
			"offset": offset, "has_more": offset < 2,
		}})(w, req)
	})
	code, _, stderr = run(t, env, "file", "list", "-p", projectUUID)
	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, stderr, "More: --offset 1 (or --all)")
	code, out, stderr := run(t, env, "file", "list", "-p", projectUUID, "--all")
	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, out, "f2")

	// With --all the answer is still the one a single page has.
	code, out, stderr = run(t, env, "file", "list", "-p", projectUUID, "--all", "--json")
	require.Equal(t, exitOK, code, stderr)
	assert.JSONEq(t, `{"items":[{"name":"f0"},{"name":"f1"},{"name":"f2"}]}`, out)
}

func TestJSONFiltersAndBooleansArriveAsWritten(t *testing.T) {
	paca, env := engineSetup(t)
	base := "/api/v1/projects/" + projectUUID
	paca.data("GET "+base+"/tasks", map[string]any{"items": []any{}})
	paca.data("PATCH "+base+"/agents/"+agentUUID, map[string]any{})

	code, _, stderr := run(t, env, "task", "list", "-p", projectUUID, "--importance", `[{"min":5,"max":5}]`)
	require.Equal(t, exitOK, code, stderr)
	query, err := url.ParseQuery(paca.calls("GET " + base + "/tasks")[0].Query)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"min":5,"max":5}]`, query.Get("importance_ranges"))

	for _, args := range [][]string{{"--docker", "false"}, {"--docker=false"}} {
		code, _, stderr = run(t, env, append([]string{"agent", "edit", agentUUID, "-p", projectUUID}, args...)...)
		require.Equal(t, exitOK, code, stderr)
	}
	for _, call := range paca.calls("PATCH " + base + "/agents/" + agentUUID) {
		assert.JSONEq(t, `{"docker_enabled":false}`, call.Body)
	}
}

// Left out of the query, "none" would list everything, as if it were the answer.
func TestNoneInAFilterAsksForWhatHasNoSuchThing(t *testing.T) {
	paca, env := engineSetup(t)
	base := "/api/v1/projects/" + projectUUID
	for _, route := range []string{"/tasks", "/tasks/count", "/views", "/conversations", "/annotations"} {
		paca.data("GET "+base+route, map[string]any{"items": []any{}})
	}

	for _, c := range []struct{ args, route, query string }{
		{"task list --assignee none", "/tasks", "assignee_id=null"},
		{"task list --assignees none", "/tasks", "assignee_id=null"},
		{"task list --assignees none," + agentUUID, "/tasks", "assignee_id=null&assignee_ids=" + agentUUID},
		{"task list --sprint none", "/tasks", "sprint_id=null"},
		{"task list --assignee none --assignees " + agentUUID, "/tasks", "assignee_id=null&assignee_ids=" + agentUUID},
		{"task list --assignee " + agentUUID + " --assignees none", "/tasks", "assignee_id=null&assignee_ids=" + agentUUID},
		{"task list --assignee " + agentUUID + " --assignees none," + projectUUID, "/tasks", "assignee_id=null&assignee_ids=" + agentUUID + "%2C" + projectUUID},
		{"task list --sprints none", "/tasks", "sprint_id=null"},
		{"task list --sprint none --sprints none", "/tasks", "sprint_id=null"},
		{"task list --type none", "/tasks", "task_type_id=null"},
		{"task list --epic none", "/tasks", "epic_id=null"},
		{"task count --assignee none", "/tasks/count", "assignee_id=null"},
		{"task list --tags none --search none", "/tasks", "search=none&tags=none"},
		{"task list --assignee=", "/tasks", ""},
		{"view list --sprint none", "/views", "context=backlog"},
	} {
		code, _, stderr := run(t, env, append(strings.Fields(c.args), "-p", projectUUID)...)
		require.Equal(t, exitOK, code, "%s: %s", c.args, stderr)
		calls := paca.calls("GET " + base + c.route)
		assert.Equal(t, c.query, calls[len(calls)-1].Query, c.args)
	}

	// The server can't answer these, so the command must not pretend to.
	for _, c := range []struct{ args, route string }{
		{"task list --parent none", "/tasks"},
		{"task list --status none", "/tasks"},
		{"task list --reporters none", "/tasks"},
		{"task list --type none," + agentUUID, "/tasks"},
		{"task list --sprints none," + agentUUID, "/tasks"},
		{"task list --sprint none --sprints " + agentUUID, "/tasks"},
		{"task list --sprint " + agentUUID + " --sprints none", "/tasks"},
		{"conversation list --agent none", "/conversations"},
		{"annotation list --environment none", "/annotations"},
	} {
		before := len(paca.calls("GET " + base + c.route))
		code, _, stderr := run(t, env, append(strings.Fields(c.args), "-p", projectUUID)...)
		assert.NotEqual(t, exitOK, code, c.args)
		assert.Contains(t, stderr, `"none"`, c.args)
		assert.Len(t, paca.calls("GET "+base+c.route), before, c.args)
	}
}

func TestNotificationSettingsShowWhatIsOn(t *testing.T) {
	paca, env := engineSetup(t)
	paca.data("GET /api/v1/users/me/push", map[string]any{
		"preferences": []any{map[string]any{"type": "mentioned", "enabled": false}},
	})

	code, out, stderr := run(t, env, "notification", "settings")
	require.Equal(t, exitOK, code, stderr)
	assert.Regexp(t, `mentioned\s+false`, out)
}

func TestParseField(t *testing.T) {
	k, v, err := parseField("title=a=b")
	require.NoError(t, err)
	assert.Equal(t, "title", k)
	assert.Equal(t, "a=b", v)

	k, v, err = parseField("n:=3")
	require.NoError(t, err)
	assert.Equal(t, "n", k)
	assert.Equal(t, json.RawMessage("3"), v)

	for _, bad := range []string{"", "novalue", "=x", ":=1", "n:=nope"} {
		_, _, err = parseField(bad)
		assert.Error(t, err, bad)
	}
}

// The routes below replace the whole object, so what a command does not set
// has to be read and sent back, or it is reset.
func TestEditsOfReplacedObjectsKeepWhatTheyDoNotSet(t *testing.T) {
	project := "/api/v1/projects/" + projectUUID
	// The last request's body, as sent.
	sent := func(paca *fakePaca, key string) string {
		t.Helper()
		calls := paca.calls(key)
		require.NotEmpty(t, calls, key)
		return calls[len(calls)-1].Body
	}

	t.Run("git settings", func(t *testing.T) {
		paca, env := engineSetup(t)
		path := project + "/git/settings"
		paca.data("GET "+path, map[string]any{"default_responder_agent_id": agentUUID, "paused": false, "min_actor_permission": "admin"})
		paca.data("PUT "+path, map[string]any{})

		code, _, stderr := run(t, env, "git", "settings", "set", "-p", "PACA", "--paused")
		require.Equal(t, exitOK, code, stderr)
		assert.JSONEq(t, `{"default_responder_agent_id":"`+agentUUID+`","paused":true,"min_actor_permission":"admin"}`, sent(paca, "PUT "+path))

		code, _, stderr = run(t, env, "git", "settings", "set", "-p", "PACA", "--responder", "none")
		require.Equal(t, exitOK, code, stderr)
		assert.JSONEq(t, `{"default_responder_agent_id":null,"paused":false,"min_actor_permission":"admin"}`, sent(paca, "PUT "+path))
	})

	t.Run("git trigger filters", func(t *testing.T) {
		paca, env := engineSetup(t)
		agent := project + "/agents/" + agentUUID
		paca.data("GET "+agent+"/git/triggers", []any{
			map[string]any{"kind": "review_requested", "enabled": true, "config": map[string]any{}},
			map[string]any{"kind": "auto_review", "enabled": true, "config": map[string]any{"branches": []string{"main"}}},
		})
		for _, kind := range []string{"review_requested", "auto_review"} {
			paca.data("PUT "+agent+"/git/triggers/"+kind, []any{})
			code, _, stderr := run(t, env, "agent", "git", "trigger", "set", agentUUID, kind, "-p", "PACA", "--enabled=false")
			require.Equal(t, exitOK, code, stderr)
		}
		assert.JSONEq(t, `{"enabled":false}`, sent(paca, "PUT "+agent+"/git/triggers/review_requested"))
		assert.JSONEq(t, `{"enabled":false,"config":{"branches":["main"]}}`, sent(paca, "PUT "+agent+"/git/triggers/auto_review"))
	})

	t.Run("sso provider", func(t *testing.T) {
		paca, env := engineSetup(t)
		stored := map[string]any{
			"id": agentUUID, "slug": "okta", "display_name": "Okta", "issuer_url": "https://id.example.com", "client_id": "c",
			"has_client_secret": true, "scopes": []string{"openid"}, "enabled": true, "auto_provision": true, "link_by_email": false,
			"allowed_domains": []string{"example.com"}, "group_policy_enabled": true, "group_claim": "groups", "allowed_groups": []string{"staff"},
		}
		paca.data("GET /api/v1/admin/sso/providers", []any{stored})
		path := "PUT /api/v1/admin/sso/providers/" + agentUUID
		paca.data(path, stored)

		code, _, stderr := run(t, env, "admin", "sso", "edit", agentUUID, "--display-name", "Company sign-in")
		require.Equal(t, exitOK, code, stderr)
		assert.JSONEq(t, `{"slug":"okta","display_name":"Company sign-in","issuer_url":"https://id.example.com","client_id":"c",
			"scopes":["openid"],"enabled":true,"auto_provision":true,"link_by_email":false,"allowed_domains":["example.com"],
			"group_policy_enabled":true,"group_claim":"groups","allowed_groups":["staff"]}`, sent(paca, path))

		code, _, stderr = run(t, env, "admin", "sso", "edit", projectUUID, "--enabled=false")
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr, "there is nothing here with id")
	})

	t.Run("role", func(t *testing.T) {
		paca, env := engineSetup(t)
		path := "/api/v1/admin/roles/" + agentUUID
		policy := map[string]any{"Statement": []any{}}
		paca.data("GET "+path, map[string]any{"id": agentUUID, "name": "Editor", "description": "Edits", "policy": policy})
		paca.data("PUT "+path, map[string]any{})

		code, _, stderr := run(t, env, "admin", "role", "edit", agentUUID, "--name", "Writer")
		require.Equal(t, exitOK, code, stderr)
		assert.JSONEq(t, `{"name":"Writer","description":"Edits","policy":{"Statement":[]}}`, sent(paca, "PUT "+path))
	})

	t.Run("sign-in policy", func(t *testing.T) {
		paca, env := engineSetup(t)
		path := "/api/v1/admin/auth-security"
		paca.data("GET "+path, map[string]any{"privileged_roles": []string{"r"}, "require_mfa": false, "ip_allow_list": []string{"10.0.0.0/8"}, "sso_only": true})
		paca.data("PUT "+path, map[string]any{})

		code, _, stderr := run(t, env, "admin", "security", "set", "-f", "require_mfa:=true")
		require.Equal(t, exitOK, code, stderr)
		assert.JSONEq(t, `{"privileged_roles":["r"],"require_mfa":true,"ip_allow_list":["10.0.0.0/8"],"sso_only":true}`, sent(paca, "PUT "+path))
	})

	t.Run("nothing is sent when the current object cannot be read", func(t *testing.T) {
		paca, env := engineSetup(t)
		path := project + "/git/settings"
		paca.data("PUT "+path, map[string]any{})

		code, _, _ := run(t, env, "git", "settings", "set", "-p", "PACA", "--paused")
		assert.NotEqual(t, exitOK, code)
		assert.Empty(t, paca.calls("PUT "+path))
	})
}

func TestViewsAreTheBacklogsUnlessASprintOrContextSaysOtherwise(t *testing.T) {
	paca, env := engineSetup(t)
	views := "/api/v1/projects/" + projectUUID + "/views"
	paca.data("GET "+views, []any{})
	paca.data("POST "+views, map[string]any{})
	paca.data("PUT "+views+"/positions", nil)
	paca.data("GET /api/v1/projects/"+projectUUID+"/sprints", map[string]any{"items": []any{}})

	for _, c := range []struct {
		args  []string
		route string
		query string
	}{
		{[]string{"view", "list"}, "GET " + views, "context=backlog"},
		{[]string{"view", "create", "--name", "A", "--type", "board"}, "POST " + views, "context=backlog"},
		{[]string{"view", "create", "--name", "A", "--type", "board", "--context", "timeline"}, "POST " + views, "context=timeline"},
		{[]string{"view", "create", "--name", "A", "--type", "board", "--sprint", agentUUID}, "POST " + views, "context=sprint&sprint_id=" + agentUUID},
		{[]string{"view", "reorder", "--view", agentUUID}, "PUT " + views + "/positions", "context=backlog"},
	} {
		code, _, stderr := run(t, env, append(c.args, "-p", "PACA")...)
		require.Equal(t, exitOK, code, stderr)
		calls := paca.calls(c.route)
		assert.Equal(t, c.query, calls[len(calls)-1].Query, strings.Join(c.args, " "))
	}
}

func TestReadingEveryPageCanStartAtALaterOne(t *testing.T) {
	paca, env := engineSetup(t)
	exports := "GET /api/v1/projects/" + projectUUID + "/exports"
	paca.on(exports, func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		items := []any{}
		if page <= 3 {
			items = append(items, map[string]any{"id": "export-" + strconv.Itoa(page)})
		}
		plainJSON(http.StatusOK, map[string]any{"success": true, "data": map[string]any{
			"items": items, "page": page, "page_size": 1, "total_count": 3,
		}})(w, r)
	})

	code, out, stderr := run(t, env, "export", "list", "-p", projectUUID, "--page", "2", "--all")

	require.Equal(t, exitOK, code, stderr)
	assert.Equal(t, 1, strings.Count(out, "export-2"), out)
	assert.Equal(t, 1, strings.Count(out, "export-3"), out)
	assert.Len(t, paca.calls(exports), 2, "no request for a page after the last")
}

func TestReadingEveryPageStopsAtTheTotalCount(t *testing.T) {
	paca, env := engineSetup(t)
	exports := "GET /api/v1/projects/" + projectUUID + "/exports"
	paca.on(exports, func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		page = max(page, 1)
		items := []any{}
		if page <= 2 {
			items = append(items, map[string]any{"id": "export-" + strconv.Itoa(page)})
		}
		plainJSON(http.StatusOK, map[string]any{"success": true, "data": map[string]any{
			"items": items, "page": page, "page_size": 1, "total_count": 2,
		}})(w, r)
	})

	code, out, stderr := run(t, env, "export", "list", "-p", projectUUID, "--all")

	require.Equal(t, exitOK, code, stderr)
	assert.Contains(t, out, "export-1")
	assert.Contains(t, out, "export-2")
	assert.Len(t, paca.calls(exports), 2, "no request for a page after the last")
}

// The board ignores group_by and group_key, so it has no flags for them.
func TestBoardGroupsByColumnsAndSwimlanes(t *testing.T) {
	paca, env := engineSetup(t)
	board := "GET /api/v1/projects/" + projectUUID + "/tasks/view"
	paca.data(board, map[string]any{})

	code, _, stderr := run(t, env, "task", "board", "-p", "PACA", "--column-by", "status", "--swimlane-by", "assignee", "--column-keys", `["a"]`)
	require.Equal(t, exitOK, code, stderr)
	calls := paca.calls(board)
	require.Len(t, calls, 1)
	query, err := url.ParseQuery(calls[0].Query)
	require.NoError(t, err)
	assert.Equal(t, url.Values{"column_by": {"status"}, "swimlane_by": {"assignee"}, "column_keys": {`["a"]`}}, query)

	code, _, _ = run(t, env, "task", "board", "-p", "PACA", "--group-by", "status")
	assert.NotEqual(t, exitOK, code)
}

// Each of these is refused by the server without the flag, so the command says
// so itself and sends nothing.
func TestInputsTheServerAlwaysNeedsAreRequired(t *testing.T) {
	paca, env := engineSetup(t)
	for flag, args := range map[string][]string{
		"--role":        {"member", "add", "-p", "PACA", "--user", agentUUID},
		"--description": {"member", "edit", agentUUID, "-p", "PACA"},
		"--handle":      {"agent", "create", "-p", "PACA", "--name", "A"},
		"--provider":    {"environment", "cli-login", "verify", agentUUID, "-p", "PACA"},
		"--password":    {"admin", "user", "create", "--username", "u", "--name", "U"},
		"--selector":    {"annotation", "port", "create", agentUUID, agentUUID, "-p", "PACA", "--page-path", "/", "--body", "b"},
	} {
		code, _, stderr := run(t, env, args...)
		assert.Equal(t, exitError, code, strings.Join(args, " "))
		assert.Contains(t, stderr, flag+" is required", strings.Join(args, " "))
	}
	code, _, stderr := run(t, env, "agent", "git", "identity", "delete", agentUUID, "-p", "PACA", "--yes")
	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr, "--provider is required")
	for _, r := range paca.requests {
		assert.Equal(t, http.MethodGet, r.Method, r.Path)
	}
}

func TestProjectMoveTakesAGroupByNameAndNoneTakesItOut(t *testing.T) {
	paca, env := engineSetup(t)
	paca.data("GET /api/v1/project-groups", map[string]any{"items": []any{
		map[string]any{"id": agentUUID, "name": "Mobile"},
	}})
	move := "PUT /api/v1/projects/" + projectUUID + "/group"
	paca.data(move, map[string]any{"id": projectUUID})

	code, _, stderr := run(t, env, "project", "move", "PACA", "--group", "Mobile")
	require.Equal(t, exitOK, code, stderr)
	code, _, stderr = run(t, env, "project", "move", "PACA", "--group", "none")
	require.Equal(t, exitOK, code, stderr)

	calls := paca.calls(move)
	require.Len(t, calls, 2)
	assert.JSONEq(t, `{"project_group_id":"`+agentUUID+`"}`, calls[0].Body)
	assert.JSONEq(t, `{"project_group_id":null}`, calls[1].Body)
}

func TestGroupMembersAreNamedAndNoneTakesThemOut(t *testing.T) {
	paca, env := engineSetup(t)
	group := "/api/v1/project-groups/" + agentUUID
	paca.data("GET /api/v1/project-groups", map[string]any{"items": []any{
		map[string]any{"id": agentUUID, "name": "Mobile"},
	}})
	paca.data("GET "+group+"/members", map[string]any{"items": []any{}, "next_cursor": nil})
	paca.data("GET /api/v1/admin/users", map[string]any{"items": []any{
		map[string]any{"id": projectUUID, "username": "sam"},
	}})
	paca.data("GET /api/v1/admin/roles", map[string]any{"items": []any{
		map[string]any{"id": agentUUID, "name": "Editor"},
	}})
	set := "PUT " + group + "/members/" + projectUUID
	paca.data(set, nil)

	code, _, stderr := run(t, env, "project", "group", "member", "set", "Mobile", "@sam", "--role", "Editor")
	require.Equal(t, exitOK, code, stderr)
	code, _, stderr = run(t, env, "project", "group", "member", "set", "Mobile", "sam", "--role", "none")
	require.Equal(t, exitOK, code, stderr)

	calls := paca.calls(set)
	require.Len(t, calls, 2)
	assert.JSONEq(t, `{"role_ids":["`+agentUUID+`"]}`, calls[0].Body)
	assert.JSONEq(t, `{"role_ids":[]}`, calls[1].Body)
}

// Every list here is paged by the API, so none may stop silently at its first
// page: each says how to read on, and reads everything with --all.
func TestAListTheAPIPagesIsReadToItsEnd(t *testing.T) {
	const (
		byCursor = "cursor"
		byPage   = "page"
		byOffset = "offset"
	)
	project := "/api/v1/projects/" + projectUUID
	task := project + "/tasks/" + agentUUID
	environment := project + "/environments/" + agentUUID
	for _, tc := range []struct {
		cmd, path, paging string
		args              []string
	}{
		{cmd: "task attachment list", args: []string{agentUUID}, path: task + "/attachments", paging: byCursor},
		{cmd: "task link list", args: []string{agentUUID}, path: task + "/links", paging: byCursor},
		{cmd: "task link all", args: []string{"--type", "blocks"}, path: project + "/task-links", paging: byCursor},
		{cmd: "doc history list", args: []string{agentUUID}, path: project + "/docs/" + agentUUID + "/snapshots", paging: byCursor},
		{cmd: "role list", path: project + "/roles", paging: byCursor},
		{cmd: "agent list", path: project + "/agents", paging: byCursor},
		{cmd: "global-chat agents", path: "/api/v1/agents", paging: byCursor},
		{cmd: "environment list", path: project + "/environments", paging: byCursor},
		{cmd: "environment folder list", args: []string{agentUUID}, path: environment + "/folders", paging: byCursor},
		{cmd: "environment ssh-key list", args: []string{agentUUID}, path: environment + "/ssh-keys", paging: byCursor},
		{cmd: "environment port list", args: []string{agentUUID}, path: environment + "/port-forwards", paging: byCursor},
		{cmd: "admin role list", path: "/api/v1/admin/roles", paging: byCursor},
		{cmd: "admin service-account list", path: "/api/v1/admin/service-accounts", paging: byCursor},
		{cmd: "admin agent list", path: "/api/v1/admin/agents", paging: byCursor},
		{cmd: "export list", path: project + "/exports", paging: byPage},
		{cmd: "file trashed", path: project + "/files/trash", paging: byOffset},
		{cmd: "file starred", path: project + "/files/starred", paging: byOffset},
		{cmd: "workspace-file trashed", path: "/api/v1/files/trash", paging: byOffset},
		{cmd: "workspace-file starred", path: "/api/v1/files/starred", paging: byOffset},
	} {
		t.Run(tc.cmd, func(t *testing.T) {
			paca, env := engineSetup(t)
			// Two items, a page each, answered as the API's handlers answer.
			paca.on("GET "+tc.path, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				items := []any{map[string]any{"id": "item-one"}}
				answer := map[string]any{"page_size": 1}
				switch tc.paging {
				case byCursor:
					if q.Get("cursor") == "c2" {
						items = []any{map[string]any{"id": "item-two"}}
						answer["next_cursor"] = nil
					} else {
						answer["next_cursor"] = "c2"
					}
				case byPage:
					page, _ := strconv.Atoi(q.Get("page"))
					page = max(page, 1)
					switch page {
					case 2:
						items = []any{map[string]any{"id": "item-two"}}
					case 3:
						items = []any{}
					}
					answer["page"], answer["total_count"] = page, 2
				case byOffset:
					offset, _ := strconv.Atoi(q.Get("offset"))
					if offset == 1 {
						items = []any{map[string]any{"id": "item-two"}}
					}
					answer["offset"], answer["has_more"], answer["total_count"] = offset, offset == 0, 2
				}
				answer["items"] = items
				plainJSON(http.StatusOK, map[string]any{"success": true, "data": answer})(w, r)
			})
			args := append(strings.Fields(tc.cmd), tc.args...)
			if !strings.HasPrefix(tc.cmd, "admin ") && !strings.HasPrefix(tc.cmd, "workspace-file ") && !strings.HasPrefix(tc.cmd, "global-chat ") {
				args = append(args, "-p", projectUUID)
			}

			code, out, stderr := run(t, env, args...)
			require.Equal(t, exitOK, code, stderr)
			assert.Contains(t, out, "item-one")
			switch tc.paging {
			case byCursor:
				assert.Contains(t, stderr, "More: --cursor c2 (or --all)")
			case byPage:
				assert.Contains(t, stderr, "More: --page 2 (or --all)")
			case byOffset:
				assert.Contains(t, stderr, "More: --offset 1 (or --all)")
			}

			code, out, stderr = run(t, env, append(args, "--all")...)
			require.Equal(t, exitOK, code, stderr)
			assert.Contains(t, out, "item-one")
			assert.Contains(t, out, "item-two")
		})
	}
}
