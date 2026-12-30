package e2e_test

import (
	"net/http"
	"testing"
)

func TestE2EAgentHooksCRUDAndPersistence(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	projectID := createProject(t, env, owner, "Agent hooks")
	base := "/api/v1/projects/" + projectID
	agent := base + "/agents/" + createdID(t, mustDoJSON(t, env, owner, http.MethodPost, base+"/agents",
		llmAgentBody(builtinProjectRole(t, env, projectID, "Admin"), "hook-bot", nil), http.StatusCreated))

	created := assertDataMap(t, mustDoJSON(t, env, owner, http.MethodPost, agent+"/hooks", map[string]any{
		"event":           "tool.call.before",
		"matcher":         "developer__shell",
		"command":         "exit 0",
		"timeout_seconds": 5,
		"blocking":        true,
		"on_error":        "closed",
		"enabled":         true,
		"position":        2,
	}, http.StatusCreated))
	hookID, _ := created["id"].(string)
	if hookID == "" || created["command"] != "exit 0" {
		t.Fatalf("created hook = %v", created)
	}

	agentView := assertDataMap(t, mustDoJSON(t, env, owner, http.MethodGet, agent, nil, http.StatusOK))
	hooks, _ := agentView["hooks"].([]any)
	if len(hooks) != 1 {
		t.Fatalf("agent hooks = %v, want 1", agentView["hooks"])
	}

	list := assertDataMap(t, mustDoJSON(t, env, owner, http.MethodGet, agent+"/hooks", nil, http.StatusOK))
	items, _ := list["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("hooks list = %v, want 1", list["items"])
	}

	updated := assertDataMap(t, mustDoJSON(t, env, owner, http.MethodPatch, agent+"/hooks/"+hookID, map[string]any{
		"command": "exit 2",
		"enabled": false,
	}, http.StatusOK))
	if updated["command"] != "exit 2" || updated["enabled"] != false {
		t.Fatalf("updated hook = %v", updated)
	}

	mustDoJSON(t, env, owner, http.MethodDelete, agent+"/hooks/"+hookID, nil, http.StatusOK)
	after := assertDataMap(t, mustDoJSON(t, env, owner, http.MethodGet, agent+"/hooks", nil, http.StatusOK))
	if items, _ := after["items"].([]any); len(items) != 0 {
		t.Fatalf("hooks after delete = %v, want none", after["items"])
	}
}
