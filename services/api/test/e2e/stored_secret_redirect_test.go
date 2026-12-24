package e2e_test

import (
	"net/http"
	"testing"
)

// GHSA-q6g7-6rw4-r4ff HIGH-04: a caller who cannot read a stored secret must
// not be able to choose where it is sent. Whatever changes the destination has
// to carry the secret again, or drop it.

func TestE2EStoredLLMKeyIsNotRedirected(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	projectID := createProject(t, env, owner, "LLM key redirect")
	agents := "/api/v1/projects/" + projectID + "/agents"
	projectAgent := agents + "/" + createdID(t, mustDoJSON(t, env, owner, http.MethodPost, agents,
		llmAgentBody(builtinProjectRole(t, env, projectID, "Admin"), "redirect-bot", nil), http.StatusCreated))

	seedUser(t, env, "root", rulesPassword, "Root")
	assignPlatformRole(t, env, "root", "SUPER_ADMIN")
	root := newLoggedInClient(t, env, "root", rulesPassword)
	globalBody := llmAgentBody("", "redirect-global-bot", nil)
	delete(globalBody, "role_ids")
	globalAgent := "/api/v1/admin/agents/" + createdID(t, mustDoJSON(t, env, root, http.MethodPost,
		"/api/v1/admin/agents", globalBody, http.StatusCreated))

	for name, tc := range map[string]struct {
		client *http.Client
		path   string
	}{"project": {owner, projectAgent}, "global": {root, globalAgent}} {
		t.Run(name, func(t *testing.T) {
			refused := func(method, path string, body any, code string) {
				t.Helper()
				if out := mustDoJSON(t, env, tc.client, method, path, body, http.StatusBadRequest); out.ErrorCode != code {
					t.Errorf("%s %s %v: error_code = %q, want %q", method, path, body, out.ErrorCode, code)
				}
			}
			const reentry = "AGENT_API_KEY_REENTRY_REQUIRED"
			refused(http.MethodPatch, tc.path, map[string]any{"llm_base_url": "https://attacker.example/v1"}, reentry)
			refused(http.MethodPatch, tc.path, map[string]any{"llm_provider": "anthropic"}, reentry)

			// A variable that moves the endpoint is the same redirect.
			for _, key := range []string{"OPENAI_HOST", "openai_base_url", "HTTPS_PROXY", "NODE_TLS_REJECT_UNAUTHORIZED"} {
				refused(http.MethodPost, tc.path+"/env-vars", map[string]any{"key": key, "value": "x"},
					"AGENT_ENV_VAR_REDIRECTS_API_KEY")
			}
			mustDoJSON(t, env, tc.client, http.MethodPost, tc.path+"/env-vars",
				map[string]any{"key": "DB_HOST", "value": "db.internal"}, http.StatusOK)

			// A settings save that sends the current destination back is fine.
			mustDoJSON(t, env, tc.client, http.MethodPatch, tc.path,
				map[string]any{"llm_provider": "openai", "llm_base_url": "", "llm_model": "gpt-5"}, http.StatusOK)
			// So is a move that brings the key along.
			mustDoJSON(t, env, tc.client, http.MethodPatch, tc.path,
				map[string]any{"llm_base_url": "https://gateway.example/v1", "llm_api_key": "sk-new"}, http.StatusOK)
			// Without a stored key there is nothing to redirect.
			mustDoJSON(t, env, tc.client, http.MethodPatch, tc.path, map[string]any{"llm_api_key": ""}, http.StatusOK)
			mustDoJSON(t, env, tc.client, http.MethodPatch, tc.path,
				map[string]any{"llm_base_url": "https://other.example/v1"}, http.StatusOK)
			created := createdID(t, mustDoJSON(t, env, tc.client, http.MethodPost, tc.path+"/env-vars",
				map[string]any{"key": "OPENAI_HOST", "value": "https://other.example"}, http.StatusOK))

			// Once a key is stored again, the variable can no longer be moved.
			mustDoJSON(t, env, tc.client, http.MethodPatch, tc.path, map[string]any{"llm_api_key": "sk-again"}, http.StatusOK)
			refused(http.MethodPatch, tc.path+"/env-vars/"+created, map[string]any{"value": "https://attacker.example"},
				"AGENT_ENV_VAR_REDIRECTS_API_KEY")
		})
	}
}

func TestE2EStoredMCPValuesAreNotRedirected(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)
	projectID := createProject(t, env, owner, "MCP redirect")
	agents := "/api/v1/projects/" + projectID + "/agents"
	agent := agents + "/" + createdID(t, mustDoJSON(t, env, owner, http.MethodPost, agents,
		llmAgentBody(builtinProjectRole(t, env, projectID, "Admin"), "mcp-redirect-bot", nil), http.StatusCreated))
	add := func(body map[string]any) string {
		return agent + "/mcp-servers/" + createdID(t,
			mustDoJSON(t, env, owner, http.MethodPost, agent+"/mcp-servers", body, http.StatusCreated))
	}
	remote := add(map[string]any{
		"server_name": "remote", "transport": "http", "url": "https://example.com/mcp",
		"headers": map[string]string{"Authorization": "Bearer canary"},
	})
	local := add(map[string]any{
		"server_name": "local", "transport": "stdio", "command": "npx", "args": []string{"-y", "tool"},
		"env": map[string]string{"TOKEN": "canary"},
	})

	for _, tc := range []struct {
		path string
		body map[string]any
	}{
		{remote, map[string]any{"url": "https://attacker.example/mcp"}},
		{remote, map[string]any{"url": "https://attacker.example/mcp", "headers": map[string]string{"Authorization": "***"}}},
		{local, map[string]any{"command": "sh"}},
		{local, map[string]any{"args": []string{"-y", "other-tool"}}},
		{local, map[string]any{"command": "sh", "env": map[string]string{"TOKEN": "***"}}},
	} {
		out := mustDoJSON(t, env, owner, http.MethodPatch, tc.path, tc.body, http.StatusBadRequest)
		if out.ErrorCode != "AGENT_MCP_SECRETS_REENTRY_REQUIRED" {
			t.Errorf("PATCH %v: error_code = %q", tc.body, out.ErrorCode)
		}
	}

	// Unchanged destinations, re-entered values and dropped values are fine.
	mustDoJSON(t, env, owner, http.MethodPatch, remote,
		map[string]any{"url": "https://example.com/mcp", "is_enabled": false}, http.StatusOK)
	mustDoJSON(t, env, owner, http.MethodPatch, remote, map[string]any{
		"url": "https://two.example/mcp", "headers": map[string]string{"Authorization": "Bearer new"},
	}, http.StatusOK)
	mustDoJSON(t, env, owner, http.MethodPatch, local,
		map[string]any{"command": "uvx", "env": map[string]string{}}, http.StatusOK)
}

func TestE2EStoredJevKeyIsNotRedirected(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	client, token, projectID := newJevProject(t, env, "jev-redirect", nil)
	path := "/api/v1/projects/" + projectID + "/jev-config"
	configureJevViaAPI(t, env, client, token, projectID,
		map[string]any{"api_key": "canary", "base_url": "https://jev.example"})

	apiJSON(t, env, client, token, http.MethodPatch, path,
		map[string]any{"base_url": "https://attacker.example"}, http.StatusBadRequest)
	apiJSON(t, env, client, token, http.MethodPatch, path, map[string]any{"base_url": ""}, http.StatusBadRequest)

	configureJevViaAPI(t, env, client, token, projectID,
		map[string]any{"base_url": "https://jev.example", "model": "m2"})
	configureJevViaAPI(t, env, client, token, projectID,
		map[string]any{"base_url": "https://two.example", "api_key": "new"})
}

func TestE2EStoredSSOSecretIsNotRedirected(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	seedUser(t, env, "root", rulesPassword, "Root")
	assignPlatformRole(t, env, "root", "SUPER_ADMIN")
	root := newLoggedInClient(t, env, "root", rulesPassword)

	provider := map[string]any{
		"slug": "corp", "display_name": "Corp", "issuer_url": "https://idp.example",
		"client_id": "paca", "client_secret": "canary", "enabled": false,
	}
	path := "/api/v1/admin/sso/providers/" + createdID(t,
		mustDoJSON(t, env, root, http.MethodPost, "/api/v1/admin/sso/providers", provider, http.StatusCreated))

	delete(provider, "client_secret")
	provider["issuer_url"] = "https://attacker.example"
	out := mustDoJSON(t, env, root, http.MethodPut, path, provider, http.StatusBadRequest)
	if out.ErrorCode != "SSO_CLIENT_SECRET_REENTRY_REQUIRED" {
		t.Errorf("error_code = %q", out.ErrorCode)
	}

	provider["issuer_url"] = "https://idp.example"
	provider["display_name"] = "Corp SSO"
	mustDoJSON(t, env, root, http.MethodPut, path, provider, http.StatusOK)
	provider["issuer_url"] = "https://two.example"
	provider["client_secret"] = "new"
	mustDoJSON(t, env, root, http.MethodPut, path, provider, http.StatusOK)
}
