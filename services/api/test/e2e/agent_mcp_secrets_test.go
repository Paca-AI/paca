package e2e_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// GHSA-7h9c-82qc-cj27 / GHSA-w72f-43h9-q483: what a Viewer reads must not carry
// MCP env or header values, whatever their names are.
func TestE2EAgentMCPServerValuesAreMasked(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	projectID := createProject(t, env, owner, "MCP secrets")
	base := "/api/v1/projects/" + projectID
	agent := base + "/agents/" + createdID(t, mustDoJSON(t, env, owner, http.MethodPost, base+"/agents",
		llmAgentBody(builtinProjectRole(t, env, projectID, "Admin"), "mcp-bot", nil), http.StatusCreated))

	serverID := createdID(t, mustDoJSON(t, env, owner, http.MethodPost, agent+"/mcp-servers", map[string]any{
		"server_name": "tools", "transport": "http", "url": "https://example.com/mcp",
		"env":     map[string]string{"DSN": "canary-env"},
		"headers": map[string]string{"Cookie": "canary-cookie", "X-Session-Id": "canary-session"},
	}, http.StatusCreated))

	addMember(t, env, owner, projectID, newUser(t, env, "reader"), builtinProjectRole(t, env, projectID, "Viewer"))
	reader := newLoggedInClient(t, env, "reader", rulesPassword)

	for _, path := range []string{agent, agent + "/mcp-servers"} {
		body, err := json.Marshal(mustDoJSON(t, env, reader, http.MethodGet, path, nil, http.StatusOK))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "canary") {
			t.Errorf("%s returned a stored value: %s", path, body)
		}
		if !strings.Contains(string(body), `"Cookie":"***"`) {
			t.Errorf("%s did not list the masked Cookie header: %s", path, body)
		}
	}

	// Sending the masked map back keeps the stored values.
	mustDoJSON(t, env, owner, http.MethodPatch, agent+"/mcp-servers/"+serverID, map[string]any{
		"headers": map[string]string{"Cookie": "***", "X-Session-Id": "replaced"},
	}, http.StatusOK)
}
