package e2e_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Paca-AI/api/internal/repository/postgres"
)

// GHSA-q6g7-6rw4-r4ff MED-03: MCP env and header values are not stored in
// plaintext.
func TestE2ESecretsAtRest_MCPValuesAreEncrypted(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	projectID := createProject(t, env, owner, "MCP at rest")
	base := "/api/v1/projects/" + projectID
	agent := base + "/agents/" + createdID(t, mustDoJSON(t, env, owner, http.MethodPost, base+"/agents",
		llmAgentBody(builtinProjectRole(t, env, projectID, "Admin"), "mcp-bot", nil), http.StatusCreated))
	mustDoJSON(t, env, owner, http.MethodPost, agent+"/mcp-servers", map[string]any{
		"server_name": "tools", "transport": "http", "url": "https://example.com/mcp",
		"env":     map[string]string{"DSN": "canary-env"},
		"headers": map[string]string{"Authorization": "canary-header"},
	}, http.StatusCreated)

	var stored string
	if err := env.db.Get(&stored, `SELECT env::text || headers::text FROM agent_mcp_servers`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "canary") {
		t.Errorf("MCP values stored in plaintext: %s", stored)
	}
}

// GHSA-q6g7-6rw4-r4ff MED-03: a Viewer cannot read call_api header values or
// body, and they are not stored in plaintext.
func TestE2ESecretsAtRest_CallAPIValuesAreHidden(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	projectID := createProject(t, env, owner, "call_api secrets")
	base := "/api/v1/projects/" + projectID
	auto := base + "/automations/" + createdID(t, mustDoJSON(t, env, owner, http.MethodPost, base+"/automations",
		map[string]any{"name": "hook"}, http.StatusCreated))
	created := mustDoJSON(t, env, owner, http.MethodPost, auto+"/nodes", map[string]any{
		"kind": "action", "type": "call_api", "config": map[string]any{
			"method": "POST", "url": "https://example.com/hook",
			"headers": map[string]string{"Authorization": "canary-header"},
			"body":    `{"client_secret":"canary-body"}`,
		},
	}, http.StatusCreated)

	addMember(t, env, owner, projectID, newUser(t, env, "reader"), builtinProjectRole(t, env, projectID, "Viewer"))
	reader := newLoggedInClient(t, env, "reader", rulesPassword)
	for what, data := range map[string]any{
		"create response": created,
		"viewer read":     mustDoJSON(t, env, reader, http.MethodGet, auto, nil, http.StatusOK),
	} {
		body, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "canary") {
			t.Errorf("%s returned a stored value: %s", what, body)
		}
	}

	var stored string
	if err := env.db.Get(&stored, `SELECT config::text FROM automation_nodes`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "canary") {
		t.Errorf("call_api values stored in plaintext: %s", stored)
	}
}

// A call_api request still carries the real values, a config sent back as read
// keeps them, and they cannot be moved to another URL.
func TestE2ESecretsAtRest_CallAPISendsAndKeepsValues(t *testing.T) {
	t.Parallel()
	type received struct{ header, body string }
	requests := make(chan received, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- received{r.Header.Get("Authorization"), string(body)}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	p := nnNewProject(t, "callapi-secrets")
	autoID := p.build(t, "hook", []nnNode{
		{ref: "start", kind: "trigger", typ: "status_changed", cfg: map[string]any{"status_id": p.status("Done")}},
		{ref: "call", kind: "action", typ: "call_api", cfg: map[string]any{
			"method": "POST", "url": server.URL,
			"headers": map[string]string{"Authorization": "Bearer real-token"}, "body": "real-body",
		}},
	}, []nnEdge{{from: "start", to: "call"}})

	expect := func(header, body string) {
		t.Helper()
		p.setStatus(t, p.task(t, map[string]any{"title": "run"}), "Done")
		select {
		case got := <-requests:
			if got.header != header || got.body != body {
				t.Errorf("request carried %q / %q, want %q / %q", got.header, got.body, header, body)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("call_api made no request")
		}
	}
	expect("Bearer real-token", "real-body")

	path := "/api/v1/projects/" + p.id + "/automations/" + autoID
	graph := apiJSON(t, p.env, p.client, p.token, http.MethodGet, path, nil, http.StatusOK)
	var nodeID string
	var config map[string]any
	for _, raw := range graph["nodes"].([]any) {
		if node := raw.(map[string]any); node["type"] == "call_api" {
			nodeID, _ = node["id"].(string)
			config, _ = node["config"].(map[string]any)
		}
	}
	apiJSON(t, p.env, p.client, p.token, http.MethodPost, path+"/deactivate", nil, http.StatusOK)

	config["url"] = server.URL + "/elsewhere"
	apiJSON(t, p.env, p.client, p.token, http.MethodPatch, path+"/nodes/"+nodeID,
		map[string]any{"config": config}, http.StatusBadRequest)

	config["url"] = server.URL
	apiJSON(t, p.env, p.client, p.token, http.MethodPatch, path+"/nodes/"+nodeID,
		map[string]any{"config": config}, http.StatusOK)
	apiJSON(t, p.env, p.client, p.token, http.MethodPost, path+"/activate", nil, http.StatusOK)
	expect("Bearer real-token", "real-body")
}

// Values an earlier version stored in plaintext are encrypted at startup, and a
// second run leaves them alone.
func TestE2ESecretsAtRest_PlaintextIsEncryptedAtStartup(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	projectID := createProject(t, env, owner, "legacy secrets")
	base := "/api/v1/projects/" + projectID
	agentID := createdID(t, mustDoJSON(t, env, owner, http.MethodPost, base+"/agents",
		llmAgentBody(builtinProjectRole(t, env, projectID, "Admin"), "legacy-bot", nil), http.StatusCreated))
	serverID := createdID(t, mustDoJSON(t, env, owner, http.MethodPost, base+"/agents/"+agentID+"/mcp-servers",
		map[string]any{"server_name": "tools", "transport": "http", "url": "https://example.com/mcp"}, http.StatusCreated))
	autoID := createdID(t, mustDoJSON(t, env, owner, http.MethodPost, base+"/automations",
		map[string]any{"name": "legacy"}, http.StatusCreated))
	nodeID := createdID(t, mustDoJSON(t, env, owner, http.MethodPost, base+"/automations/"+autoID+"/nodes",
		map[string]any{"kind": "action", "type": "call_api", "config": map[string]any{}}, http.StatusCreated))

	// As a version without ENCRYPTION_KEY left them.
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := env.db.ExecContext(env.ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const hexKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	exec(`UPDATE agents SET llm_api_key_secret = 'sk-plain-key', cli_api_key_secret = $2 WHERE id = $1`, agentID, hexKey)
	exec(`UPDATE projects SET jev_api_key_secret = 'jev-plain' WHERE id = $1`, projectID)
	exec(`UPDATE agent_mcp_servers SET headers = '{"Authorization": "mcp-plain"}' WHERE id = $1`, serverID)
	exec(`UPDATE automation_nodes SET config = '{"method": "GET", "headers": {"X-Key": "api-plain"}, "body": "body-plain"}' WHERE id = $1`, nodeID)

	enc := e2eEncryptor(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	read := func() []string {
		t.Helper()
		if err := postgres.EncryptStoredSecrets(env.ctx, env.db, enc, log); err != nil {
			t.Fatal(err)
		}
		var values []string
		if err := env.db.Select(&values, `
			SELECT llm_api_key_secret FROM agents WHERE id = $1
			UNION ALL SELECT cli_api_key_secret FROM agents WHERE id = $1
			UNION ALL SELECT jev_api_key_secret FROM projects WHERE id = $2
			UNION ALL SELECT headers->>'Authorization' FROM agent_mcp_servers WHERE id = $3
			UNION ALL SELECT config->'headers'->>'X-Key' FROM automation_nodes WHERE id = $4
			UNION ALL SELECT config->>'body' FROM automation_nodes WHERE id = $4`,
			agentID, projectID, serverID, nodeID); err != nil {
			t.Fatal(err)
		}
		return values
	}
	first := read()
	for i, want := range []string{"sk-plain-key", hexKey, "jev-plain"} {
		if got, err := enc.Decrypt(first[i]); err != nil || got != want {
			t.Errorf("value %d: decrypted to %q (%v), want %q", i, got, err, want)
		}
	}
	for i, want := range []string{"mcp-plain", "api-plain", "body-plain"} {
		stored := first[3+i]
		if got, err := enc.Open(stored); err != nil || got != want || stored == want {
			t.Errorf("sealed value %d: %q opened to %q (%v), want %q", i, stored, got, err, want)
		}
	}
	if second := read(); !slices.Equal(first, second) {
		t.Errorf("a second run changed stored values: %v -> %v", first, second)
	}
}
