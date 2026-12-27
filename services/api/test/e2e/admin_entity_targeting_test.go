package e2e_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	jwttoken "github.com/Paca-AI/api/internal/platform/token"
)

// TestAdminRoutesHonourPerEntityStatements: an admin route that names one user
// or global agent is authorized on that entity (GHSA-q6g7-6rw4-r4ff, LOW-02),
// so a Deny on it, and a role limited to it, apply.
func TestAdminRoutesHonourPerEntityStatements(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	client := func(name string, roles ...string) *http.Client {
		t.Helper()
		seedUser(t, env, name, "supersecret", name)
		assignPlatformRole(t, env, name, roles...)
		return newLoggedInClient(t, env, name, "supersecret")
	}
	userID := func(name string) string {
		t.Helper()
		u, err := env.userRepo.FindByUsername(env.ctx, name)
		if err != nil {
			t.Fatalf("find %s: %v", name, err)
		}
		return u.ID.String()
	}
	call := func(t *testing.T, c *http.Client, method, path string, body any, want int) {
		t.Helper()
		status, out := doJSON(t, env, c, method, "/api/v1"+path, body)
		if status != want {
			t.Errorf("%s %s: want %d, got %d (%s)", method, path, want, status, out.ErrorCode)
		}
	}
	role := func(name, statements string) {
		t.Helper()
		if _, err := env.db.ExecContext(t.Context(), `INSERT INTO roles (name, policy) VALUES ($1, $2::jsonb)`,
			name, `{"version":"2026-10-01","statements":[`+statements+`]}`); err != nil {
			t.Fatalf("create role %s: %v", name, err)
		}
	}

	admin := client("entity-admin", "SUPER_ADMIN")
	newAgent := func(name, handle string) string {
		t.Helper()
		status, out := doJSON(t, env, admin, http.MethodPost, "/api/v1/admin/agents", map[string]any{
			"name": name, "handle": handle, "agent_type": "llm",
			"llm_provider": "openai", "llm_model": "gpt-4o", "llm_api_key": "sk-test",
			"parallelism_limit": 5,
		})
		if status != http.StatusCreated {
			t.Fatalf("create agent %s: %d (%s)", name, status, out.ErrorCode)
		}
		id, _ := assertDataMap(t, out)["id"].(string)
		return id
	}
	alpha, beta := newAgent("Alpha", "alpha"), newAgent("Beta", "beta")
	client("entity-victim")
	client("entity-other")
	victim, other := userID("entity-victim"), userID("entity-other")

	// Everything on users and agents, except one of each. roles:assign lets
	// the holder pass the control gate, so a 403 below is the Deny's.
	role("ALL_BUT_ONE", `
		{"effect":"Allow","actions":["users:*","agents:*","roles:assign"],"resources":["*"]},
		{"effect":"Deny","actions":["users:*"],"resources":["user/`+victim+`"]},
		{"effect":"Deny","actions":["agents:*"],"resources":["agent/`+alpha+`"]}`)
	role("ONE_ONLY", `
		{"effect":"Allow","actions":["users:read"],"resources":["user/`+other+`"]},
		{"effect":"Allow","actions":["agents:read"],"resources":["agent/`+beta+`"]}`)

	t.Run("a_Deny_on_one_user_closes_every_route_naming_it", func(t *testing.T) {
		limited := client("entity-limited", "ALL_BUT_ONE")
		path := "/admin/users/" + victim
		call(t, limited, http.MethodGet, path, nil, http.StatusForbidden)
		call(t, limited, http.MethodPatch, path, map[string]any{"full_name": "Renamed"}, http.StatusForbidden)
		call(t, limited, http.MethodPatch, path+"/password", map[string]any{"new_password": "newpassword1"}, http.StatusForbidden)
		call(t, limited, http.MethodDelete, path, nil, http.StatusForbidden)

		call(t, limited, http.MethodGet, "/admin/users/"+other, nil, http.StatusOK)
		call(t, limited, http.MethodPatch, "/admin/users/"+other, map[string]any{"full_name": "Renamed"}, http.StatusOK)
	})

	t.Run("a_Deny_on_one_agent_closes_every_route_naming_it", func(t *testing.T) {
		limited := client("entity-limited-agents", "ALL_BUT_ONE")
		path := "/admin/agents/" + alpha
		for _, rt := range []struct {
			method, path string
			body         any
		}{
			{http.MethodGet, path, nil},
			{http.MethodPatch, path, map[string]any{"name": "Renamed"}},
			{http.MethodDelete, path, nil},
			{http.MethodGet, path + "/mcp-servers", nil},
			{http.MethodPost, path + "/mcp-servers", map[string]any{}},
			{http.MethodGet, path + "/skills", nil},
			{http.MethodPost, path + "/skills", map[string]any{}},
			{http.MethodGet, path + "/env-vars", nil},
			{http.MethodPost, path + "/env-vars", map[string]any{"key": "A", "value": "b"}},
			{http.MethodPost, path + "/avatar/initiate-upload", map[string]any{}},
			{http.MethodDelete, path + "/avatar", nil},
			{http.MethodPost, path + "/mcp-agent-key", nil},
			{http.MethodPost, path + "/acp-bridge-token", nil},
		} {
			call(t, limited, rt.method, rt.path, rt.body, http.StatusForbidden)
		}
		call(t, limited, http.MethodGet, "/admin/agents/"+beta, nil, http.StatusOK)
		call(t, limited, http.MethodGet, "/admin/agents/"+beta+"/env-vars", nil, http.StatusOK)
		call(t, limited, http.MethodPatch, "/admin/agents/"+beta, map[string]any{"name": "Beta 2"}, http.StatusOK)
	})

	t.Run("a_role_limited_to_one_entity_reaches_it", func(t *testing.T) {
		scoped := client("entity-scoped", "ONE_ONLY")
		call(t, scoped, http.MethodGet, "/admin/users/"+other, nil, http.StatusOK)
		call(t, scoped, http.MethodGet, "/admin/users/"+victim, nil, http.StatusForbidden)
		call(t, scoped, http.MethodGet, "/admin/agents/"+beta, nil, http.StatusOK)
		call(t, scoped, http.MethodGet, "/admin/agents/"+alpha, nil, http.StatusForbidden)
		// The lists are about the whole collection.
		call(t, scoped, http.MethodGet, "/admin/users", nil, http.StatusForbidden)
		call(t, scoped, http.MethodGet, "/admin/agents", nil, http.StatusForbidden)
	})
}

// TestAdminPluginRoutesHonourPerPluginDeny is the same for plugins, including
// the extension-settings route, which names its plugin in the body.
func TestAdminPluginRoutesHonourPerPluginDeny(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	seedUser(t, p.env, "plugin-limited", "User1234!", "Plugin Limited")
	blocked, open := uuid.NewString(), uuid.NewString()
	if _, err := p.env.db.ExecContext(t.Context(), `INSERT INTO roles (name, policy) VALUES ('ALL_BUT_ONE_PLUGIN', $1::jsonb)`,
		`{"version":"2026-10-01","statements":[
			{"effect":"Allow","actions":["plugins:*"],"resources":["plugin/*"]},
			{"effect":"Deny","actions":["plugins:*"],"resources":["plugin/`+blocked+`"]}]}`); err != nil {
		t.Fatal(err)
	}
	assignPlatformRole(t, p.env, "plugin-limited", "ALL_BUT_ONE_PLUGIN")
	u, err := p.env.userRepo.FindByUsername(p.env.ctx, "plugin-limited")
	if err != nil {
		t.Fatalf("find user: %v", err)
	}
	token, err := jwttoken.New(e2eJWTSecret, e2eAccessTTL, e2eRefreshTTL).
		IssueAccess(u.ID.String(), u.Username, "USER", "fam-plugin-limited", false)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	status := func(method, path string, body any) int {
		t.Helper()
		resp := p.doPlugin(t, method, path, token, body)
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode
	}
	settings := func(id string) map[string]any {
		return map[string]any{"plugin_id": id, "extension_point": "task.detail", "settings": map[string]any{}}
	}
	for _, rt := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPatch, "/api/v1/admin/plugins/" + blocked, map[string]any{"enabled": false}},
		{http.MethodPost, "/api/v1/admin/plugins/" + blocked + "/upgrade", map[string]any{}},
		{http.MethodDelete, "/api/v1/admin/plugins/" + blocked, nil},
		{http.MethodPatch, "/api/v1/admin/plugin-extension-settings", settings(blocked)},
	} {
		if got := status(rt.method, rt.path, rt.body); got != http.StatusForbidden {
			t.Errorf("%s %s: want 403, got %d", rt.method, rt.path, got)
		}
	}
	// Another plugin passes the gate; none is installed under that id.
	if got := status(http.MethodDelete, "/api/v1/admin/plugins/"+open, nil); got != http.StatusNotFound {
		t.Errorf("DELETE another plugin: want 404, got %d", got)
	}
	if got := status(http.MethodPatch, "/api/v1/admin/plugin-extension-settings", settings(open)); got == http.StatusForbidden {
		t.Error("extension settings of another plugin were refused")
	}
}
