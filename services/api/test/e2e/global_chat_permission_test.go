package e2e_test

import (
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/google/uuid"
)

// TestGlobalChatPermission covers who may chat with a global agent outside any
// project: the built-in USER role allows it, a workspace role without
// conversations:read / conversations:write does not, and a role that denies one
// agent keeps the others.
func TestGlobalChatPermission(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	client := func(name string, roles ...string) *http.Client {
		t.Helper()
		seedUser(t, env, name, "supersecret", name)
		assignPlatformRole(t, env, name, roles...)
		return newLoggedInClient(t, env, name, "supersecret")
	}
	call := func(t *testing.T, c *http.Client, method, path string, body any, want int) map[string]any {
		t.Helper()
		status, out := doJSON(t, env, c, method, "/api/v1"+path, body)
		if status != want {
			t.Fatalf("%s %s: want %d, got %d (%s)", method, path, want, status, out.ErrorCode)
		}
		if status >= 300 || out.Data == nil {
			return nil
		}
		return assertDataMap(t, out)
	}
	message := map[string]any{"message": "hello"}

	admin := client("chat-admin", "SUPER_ADMIN")
	newAgent := func(name, handle string) string {
		t.Helper()
		id, _ := call(t, admin, http.MethodPost, "/admin/agents", map[string]any{
			"name": name, "handle": handle, "agent_type": "llm",
			"llm_provider": "openai", "llm_model": "gpt-4o", "llm_api_key": "sk-test",
			"parallelism_limit": 5,
		}, http.StatusCreated)["id"].(string)
		if id == "" {
			t.Fatalf("create agent %s: no id", name)
		}
		return id
	}
	// Auto mode picks the first candidate by name, so Alpha unless it is
	// not one.
	alpha, beta := newAgent("Alpha", "alpha"), newAgent("Beta", "beta")

	createPlatformRole(t, env, "EXTERNAL", "users:read")
	if _, err := env.db.ExecContext(t.Context(), `INSERT INTO roles (name, policy) VALUES ('NO_ALPHA', $1::jsonb)`,
		`{"version":"2026-10-01","statements":[
			{"effect":"Allow","actions":["conversations:*"],"resources":["agent","agent/*"]},
			{"effect":"Deny","actions":["conversations:*"],"resources":["agent/`+alpha+`"]}]}`); err != nil {
		t.Fatal(err)
	}

	// startChat starts a chat with agent and returns its session and
	// conversation ids.
	startChat := func(t *testing.T, c *http.Client, agent string) (session, conversation string) {
		t.Helper()
		data := call(t, c, http.MethodPost, "/agents/"+agent+"/chat-sessions", message, http.StatusCreated)
		s, _ := data["session"].(map[string]any)
		conv, _ := data["conversation"].(map[string]any)
		session, _ = s["id"].(string)
		conversation, _ = conv["id"].(string)
		if session == "" || conversation == "" {
			t.Fatalf("start chat returned %v", data)
		}
		return session, conversation
	}
	listed := func(t *testing.T, c *http.Client) int {
		t.Helper()
		items, _ := call(t, c, http.MethodGet, "/agents/conversations", nil, http.StatusOK)["items"].([]any)
		return len(items)
	}

	// pickable returns the names GET /agents lists, one agent per page.
	pickable := func(t *testing.T, c *http.Client, query string) []string {
		t.Helper()
		names, cursor := []string{}, ""
		for range 5 {
			data := call(t, c, http.MethodGet, "/agents?page_size=1"+query+cursor, nil, http.StatusOK)
			items, _ := data["items"].([]any)
			for _, it := range items {
				names = append(names, it.(map[string]any)["name"].(string))
			}
			next, _ := data["next_cursor"].(string)
			if next == "" {
				return names
			}
			cursor = "&cursor=" + url.QueryEscape(next)
		}
		t.Fatal("pagination did not terminate")
		return nil
	}
	wantPickable := func(t *testing.T, c *http.Client, query string, want ...string) {
		t.Helper()
		if got := pickable(t, c, query); !slices.Equal(got, want) {
			t.Errorf("GET /agents %q lists %v, want %v", query, got, want)
		}
	}

	user := client("chat-user")
	session, conversation := startChat(t, user, alpha)

	t.Run("a_USER_chats_with_a_global_agent", func(t *testing.T) {
		if n := listed(t, user); n != 1 {
			t.Errorf("lists %d conversations, want 1", n)
		}
		call(t, user, http.MethodGet, "/agents/"+alpha+"/chat-sessions", nil, http.StatusOK)
		call(t, user, http.MethodGet, "/agents/conversations/"+conversation, nil, http.StatusOK)
		call(t, user, http.MethodPatch, "/agents/conversations/"+conversation, map[string]any{"title": "Mine"}, http.StatusOK)
		if got := call(t, user, http.MethodPost, "/agents/resolve-auto", message, http.StatusOK)["agent_id"]; got != alpha {
			t.Errorf("auto mode picked %v, want %s", got, alpha)
		}
	})

	t.Run("a_user_without_the_permission_is_refused", func(t *testing.T) {
		external := client("chat-external", "EXTERNAL")
		conv := "/agents/conversations/" + conversation
		for _, rt := range []struct{ method, path string }{
			{http.MethodPost, "/agents/resolve-auto"},
			{http.MethodGet, "/agents/" + alpha + "/chat-sessions"},
			{http.MethodPost, "/agents/" + alpha + "/chat-sessions"},
			{http.MethodPost, "/agents/chat-sessions/" + session + "/messages"},
			{http.MethodGet, "/agents/conversations"},
			{http.MethodGet, conv},
			{http.MethodGet, conv + "/events"},
			{http.MethodPost, conv + "/heartbeat"},
			{http.MethodPost, conv + "/stop"},
			{http.MethodPost, conv + "/pause"},
			{http.MethodPost, conv + "/messages"},
			{http.MethodPatch, conv},
			{http.MethodDelete, conv},
		} {
			var body any
			if rt.method == http.MethodPost || rt.method == http.MethodPatch {
				body = message
			}
			call(t, external, rt.method, rt.path, body, http.StatusForbidden)
		}
		// Picking an agent to add to a project needs no permission.
		wantPickable(t, external, "", "Alpha", "Beta")
		wantPickable(t, external, "&chattable=true")
	})

	t.Run("a_users_own_chat_is_not_open_to_others_who_may_chat", func(t *testing.T) {
		other := client("chat-other")
		call(t, other, http.MethodGet, "/agents/conversations/"+conversation, nil, http.StatusNotFound)
		if n := listed(t, other); n != 0 {
			t.Errorf("lists %d conversations, want 0", n)
		}
	})

	t.Run("a_Deny_on_one_agent_applies_to_that_agent_only", func(t *testing.T) {
		limited := client("chat-limited")
		startChat(t, limited, beta)
		_, withAlpha := startChat(t, limited, alpha)
		assignPlatformRole(t, env, "chat-limited", "NO_ALPHA")

		call(t, limited, http.MethodPost, "/agents/"+alpha+"/chat-sessions", message, http.StatusForbidden)
		call(t, limited, http.MethodGet, "/agents/conversations/"+withAlpha, nil, http.StatusForbidden)
		if n := listed(t, limited); n != 1 {
			t.Errorf("lists %d conversations, want only the one with Beta", n)
		}
		if got := call(t, limited, http.MethodPost, "/agents/resolve-auto", message, http.StatusOK)["agent_id"]; got != beta {
			t.Errorf("auto mode picked %v, want %s", got, beta)
		}
		wantPickable(t, limited, "&chattable=true", "Beta")
		wantPickable(t, limited, "", "Alpha", "Beta")
	})

	t.Run("a_missing_chat_is_404_for_those_who_may_chat_and_403_for_others", func(t *testing.T) {
		stranger := client("chat-stranger", "EXTERNAL")

		// A project's session is no global chat, even for its own agent.
		projectID, projectSession := createProject(t, env, admin, "Chats"), uuid.NewString()
		if _, err := env.db.ExecContext(t.Context(),
			`INSERT INTO agent_chat_sessions (id, agent_id, project_id, member_id)
				SELECT $1, $2, project_id, id FROM project_members WHERE project_id = $3 LIMIT 1`, projectSession, alpha, projectID); err != nil {
			t.Fatal(err)
		}

		conv := "/agents/conversations/" + uuid.NewString()
		for _, rt := range []struct {
			method, path string
			body         any
		}{
			{http.MethodPost, "/agents/chat-sessions/" + uuid.NewString() + "/messages", message},
			{http.MethodPost, "/agents/chat-sessions/" + projectSession + "/messages", message},
			{http.MethodGet, conv, nil},
			{http.MethodGet, conv + "/events", nil},
			{http.MethodPost, conv + "/heartbeat", nil},
			{http.MethodPost, conv + "/stop", nil},
			{http.MethodPost, conv + "/pause", nil},
			{http.MethodPost, conv + "/messages", message},
			{http.MethodPatch, conv, map[string]any{"title": "Mine"}},
			{http.MethodDelete, conv, nil},
		} {
			call(t, user, rt.method, rt.path, rt.body, http.StatusNotFound)
			call(t, stranger, rt.method, rt.path, rt.body, http.StatusForbidden)
		}
		// Without a usable body the answer is a 400, whatever the id.
		call(t, user, http.MethodPost, conv+"/messages", nil, http.StatusBadRequest)
		call(t, user, http.MethodPost, "/agents/chat-sessions/"+uuid.NewString()+"/messages", nil, http.StatusBadRequest)

		// The agent API routes share the gate.
		for _, tc := range []struct {
			handle, role string
			want         int
		}{{"holder-bot", "", http.StatusNotFound}, {"external-bot", "EXTERNAL", http.StatusForbidden}} {
			// A new global agent starts with USER.
			id, _ := call(t, admin, http.MethodPost, "/admin/agents", map[string]any{
				"name": tc.handle, "handle": tc.handle, "agent_type": "acp", "acp_provider": "claude-code",
			}, http.StatusCreated)["id"].(string)
			if tc.role != "" {
				mustDoJSON(t, env, admin, http.MethodPut, "/api/v1/admin/agents/"+id+"/roles",
					map[string]any{"role_ids": []string{platformRoleID(t, env, tc.role).String()}}, http.StatusOK)
			}
			key, _ := call(t, admin, http.MethodPost, "/admin/agents/"+id+"/mcp-agent-key", nil, http.StatusOK)["token"].(string)
			for _, suffix := range []string{"", "/events"} {
				req := mustRequest(env.ctx, t, http.MethodGet, env.base+"/api/v1/agents/me/conversations/"+uuid.NewString()+suffix, nil)
				req.Header.Set("X-API-Key", key)
				resp := mustDo(t, &http.Client{}, req)
				_ = resp.Body.Close()
				if resp.StatusCode != tc.want {
					t.Errorf("%s reads a missing conversation%s: want %d, got %d", tc.handle, suffix, tc.want, resp.StatusCode)
				}
			}
		}
	})

	// The role's own Deny keeps it from covering USER, the default role.
	t.Run("a_user_manager_with_a_Deny_on_an_agent_needs_to_assign_USER", func(t *testing.T) {
		manager := func(name, extra string) *http.Client {
			t.Helper()
			if _, err := env.db.ExecContext(t.Context(), `INSERT INTO roles (name, policy) VALUES ($1, $2::jsonb)`, name,
				`{"version":"2026-10-01","statements":[
					{"effect":"Allow","actions":["users:*","conversations:*"],"resources":[`+platformRoots+`]},
					{"effect":"Deny","actions":["*"],"resources":["agent/`+alpha+`"]}`+extra+`]}`); err != nil {
				t.Fatal(err)
			}
			return client(name, name)
		}
		newUserBody := func(name string) map[string]any {
			return map[string]any{"username": name, "password": "supersecret", "full_name": name}
		}
		denied := manager("denied-manager", "")
		call(t, denied, http.MethodPost, "/admin/users", newUserBody("hired-one"), http.StatusForbidden)
		assigner := manager("assigning-manager",
			`,{"effect":"Allow","actions":["roles:assign"],"resources":["role/`+platformRoleID(t, env, "USER").String()+`"]}`)
		call(t, assigner, http.MethodPost, "/admin/users", newUserBody("hired-two"), http.StatusCreated)
	})
}
