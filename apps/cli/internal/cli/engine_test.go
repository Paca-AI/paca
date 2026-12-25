package cli

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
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
	paca.data("GET "+base+"/docs/folders", []any{
		map[string]any{"id": "f-2", "name": "Ops", "parent_id": "f-1"},
		map[string]any{"id": "f-1", "name": "Guides"},
	})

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
