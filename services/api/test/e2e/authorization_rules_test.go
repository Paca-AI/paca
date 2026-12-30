package e2e_test

// End-to-end coverage of the authorization rules as docs/guides/iam-authorization.md
// states them: a Deny limits only its own role, roles:assign is scoped by
// resource, and acting as an account needs control of it.

import (
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"
)

const rulesPassword = "supersecret"

func allow(actions []string, resources ...string) map[string]any {
	return map[string]any{"effect": "Allow", "actions": actions, "resources": resources}
}

func deny(actions []string, resources ...string) map[string]any {
	return map[string]any{"effect": "Deny", "actions": actions, "resources": resources}
}

func policyOf(statements ...map[string]any) map[string]any {
	return map[string]any{"version": "2026-10-01", "statements": statements}
}

// mustDoJSON is doJSON for a request that has to answer want.
func mustDoJSON(t *testing.T, env *e2eEnv, client *http.Client, method, path string, body any, want int) envelope {
	t.Helper()
	status, out := doJSON(t, env, client, method, path, body)
	if status != want {
		t.Fatalf("%s %s: want %d, got %d (%s)", method, path, want, status, out.Error)
	}
	return out
}

func expectStatus(t *testing.T, env *e2eEnv, client *http.Client, method, path string, body any, want int) {
	t.Helper()
	if status, out := doJSON(t, env, client, method, path, body); status != want {
		t.Errorf("%s %s: want %d, got %d (%s)", method, path, want, status, out.Error)
	}
}

func createdID(t *testing.T, out envelope) string {
	t.Helper()
	id, _ := assertDataMap(t, out)["id"].(string)
	if id == "" {
		t.Fatalf("no id in response: %v", out.Data)
	}
	return id
}

// newOwner seeds a SUPER_ADMIN, who sets up what a test needs through the API.
func newOwner(t *testing.T, env *e2eEnv) *http.Client {
	t.Helper()
	seedUser(t, env, "owner", rulesPassword, "Owner")
	assignPlatformRole(t, env, "owner", "SUPER_ADMIN")
	return newLoggedInClient(t, env, "owner", rulesPassword)
}

// newUser seeds a user holding exactly the platform roles roleNames (USER when
// none are given) and returns their id.
func newUser(t *testing.T, env *e2eEnv, username string, roleNames ...string) uuid.UUID {
	t.Helper()
	seedUser(t, env, username, rulesPassword, username)
	assignPlatformRole(t, env, username, roleNames...)
	u, err := env.userRepo.FindByUsername(env.ctx, username)
	if err != nil {
		t.Fatalf("find user %q: %v", username, err)
	}
	return u.ID
}

func createRole(t *testing.T, env *e2eEnv, client *http.Client, rolesPath, name string, policy map[string]any) string {
	t.Helper()
	return createdID(t, mustDoJSON(t, env, client, http.MethodPost, rolesPath,
		map[string]any{"name": name, "policy": policy}, http.StatusCreated))
}

func createProject(t *testing.T, env *e2eEnv, client *http.Client, name string) string {
	t.Helper()
	return createdID(t, mustDoJSON(t, env, client, http.MethodPost, "/api/v1/projects",
		map[string]any{"name": name}, http.StatusCreated))
}

// addMember adds userID to the project with roleIDs and returns the member id.
func addMember(t *testing.T, env *e2eEnv, owner *http.Client, projectID string, userID uuid.UUID, roleIDs ...string) string {
	t.Helper()
	mustDoJSON(t, env, owner, http.MethodPost, "/api/v1/projects/"+projectID+"/members",
		map[string]any{"user_id": userID.String(), "role_ids": roleIDs}, http.StatusCreated)
	var id string
	if err := env.db.Get(&id, `SELECT id FROM project_members WHERE project_id = $1 AND account_id = $2`, projectID, userID); err != nil {
		t.Fatalf("find member: %v", err)
	}
	return id
}

func builtinProjectRole(t *testing.T, env *e2eEnv, projectID, name string) string {
	t.Helper()
	var id string
	if err := env.db.Get(&id, `SELECT id FROM roles WHERE project_id = $1 AND name = $2`, projectID, name); err != nil {
		t.Fatalf("find project role %q: %v", name, err)
	}
	return id
}

func TestE2EAuthz_DenyLimitsOnlyItsOwnRole(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)

	const roles = "/api/v1/admin/roles"
	read := []string{"users:read"}
	createRole(t, env, owner, roles, "READS_USERS", policyOf(allow(read, "user", "user/*")))
	createRole(t, env, owner, roles, "BLOCKS_USERS", policyOf(deny(read, "user", "user/*")))
	createRole(t, env, owner, roles, "READS_BUT_DENIES", policyOf(allow(read, "user", "user/*"), deny(read, "user", "user/*")))

	for i, tc := range []struct {
		name  string
		roles []string
		want  int
	}{
		{"a deny-only role grants nothing", []string{"BLOCKS_USERS"}, http.StatusForbidden},
		{"a deny beats the allow of its own role", []string{"READS_BUT_DENIES"}, http.StatusForbidden},
		{"a deny-only role takes nothing from another", []string{"READS_USERS", "BLOCKS_USERS"}, http.StatusOK},
		{"another role allows what this one denies", []string{"READS_USERS", "READS_BUT_DENIES"}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			username := "reader-" + string(rune('a'+i))
			newUser(t, env, username, tc.roles...)
			client := newLoggedInClient(t, env, username, rulesPassword)
			expectStatus(t, env, client, http.MethodGet, "/api/v1/admin/users", nil, tc.want)
			acts := actionsFrom(t, mustDoJSON(t, env, client, http.MethodGet, "/api/v1/users/me/global-permissions", nil, http.StatusOK))
			if got, want := slices.Contains(acts, "users:read"), tc.want == http.StatusOK; got != want {
				t.Errorf("global permissions list users:read = %v, want %v (%v)", got, want, acts)
			}
		})
	}

	// The same rule applies to single entities and to what a list returns.
	t.Run("a hidden task comes back with a second role", func(t *testing.T) {
		projectID := createProject(t, env, owner, "Deny Union")
		base := "/api/v1/projects/" + projectID
		open := createdID(t, mustDoJSON(t, env, owner, http.MethodPost, base+"/tasks", map[string]any{"title": "open"}, http.StatusCreated))
		secret := createdID(t, mustDoJSON(t, env, owner, http.MethodPost, base+"/tasks", map[string]any{"title": "secret"}, http.StatusCreated))

		limited := createRole(t, env, owner, base+"/roles", "All but one task", policyOf(
			allow([]string{"projects:read", "tasks:read"}, "project/"+projectID, "project/"+projectID+"/*"),
			deny([]string{"tasks:read"}, "project/"+projectID+"/task/"+secret),
		))
		userID := newUser(t, env, "limited")
		memberID := addMember(t, env, owner, projectID, userID, limited)
		client := newLoggedInClient(t, env, "limited", rulesPassword)

		listed := func() []string {
			data := assertDataMap(t, mustDoJSON(t, env, client, http.MethodGet, base+"/tasks", nil, http.StatusOK))
			items, _ := data["items"].([]any)
			var ids []string
			for _, item := range items {
				m, _ := item.(map[string]any)
				id, _ := m["id"].(string)
				ids = append(ids, id)
			}
			slices.Sort(ids)
			return ids
		}

		expectStatus(t, env, client, http.MethodGet, base+"/tasks/"+secret, nil, http.StatusForbidden)
		if got := listed(); !slices.Equal(got, []string{open}) {
			t.Errorf("listed tasks = %v, want only %s", got, open)
		}

		mustDoJSON(t, env, owner, http.MethodPut, base+"/members/"+memberID+"/roles",
			map[string]any{"role_ids": []string{limited, builtinProjectRole(t, env, projectID, "Viewer")}}, http.StatusOK)

		expectStatus(t, env, client, http.MethodGet, base+"/tasks/"+secret, nil, http.StatusOK)
		want := []string{open, secret}
		slices.Sort(want)
		if got := listed(); !slices.Equal(got, want) {
			t.Errorf("listed tasks = %v, want %v", got, want)
		}
	})
}

func TestE2EAuthz_TakingOverAUserNeedsControl(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)

	const roles = "/api/v1/admin/roles"
	supported := createRole(t, env, owner, roles, "SUPPORTED", policyOf(allow([]string{"plugins:read"}, "plugin/*")))
	createRole(t, env, owner, roles, "UNSUPPORTED", policyOf(allow([]string{"settings:write"}, "settings")))
	userRoleID := platformRoleID(t, env, "USER").String()

	projectID := createProject(t, env, owner, "Help Desk")
	viewerID := builtinProjectRole(t, env, projectID, "Viewer")

	// The help desk may edit users, and may hand out SUPPORTED only.
	helpdeskPolicy := func(assignable ...string) map[string]any {
		return policyOf(
			allow([]string{"users:read", "users:write", "users:delete"}, "user", "user/*"),
			allow([]string{"roles:assign"}, assignable...),
		)
	}
	helpdeskRole := createRole(t, env, owner, roles, "HELPDESK", helpdeskPolicy("role/"+supported))
	newUser(t, env, "helpdesk", "HELPDESK")
	helpdesk := newLoggedInClient(t, env, "helpdesk", rulesPassword)
	allowToAssign := func(resources ...string) {
		mustDoJSON(t, env, owner, http.MethodPut, roles+"/"+helpdeskRole,
			map[string]any{"name": "HELPDESK", "policy": helpdeskPolicy(resources...)}, http.StatusOK)
	}

	userPath := func(id uuid.UUID) string { return "/api/v1/admin/users/" + id.String() }
	reset := func(t *testing.T, id uuid.UUID, want int) {
		t.Helper()
		expectStatus(t, env, helpdesk, http.MethodPatch, userPath(id)+"/password",
			map[string]any{"new_password": "a-new-secret-1"}, want)
	}

	noRoles := newUser(t, env, "no-roles")
	attachPlatformRole(t, env, noRoles)
	assignable := newUser(t, env, "assignable", "SUPPORTED")
	mixed := newUser(t, env, "mixed", "SUPPORTED", "UNSUPPORTED")
	root := newUser(t, env, "root", "SUPER_ADMIN")
	inProject := newUser(t, env, "in-project", "SUPPORTED")
	addMember(t, env, owner, projectID, inProject, viewerID)

	t.Run("an account with no roles needs nothing extra", func(t *testing.T) {
		reset(t, noRoles, http.StatusNoContent)
	})

	t.Run("every role it holds must be assignable or held", func(t *testing.T) {
		reset(t, assignable, http.StatusNoContent)
		reset(t, mixed, http.StatusForbidden)
		reset(t, root, http.StatusForbidden)
	})

	t.Run("project roles count too", func(t *testing.T) {
		reset(t, inProject, http.StatusForbidden)
		// The platform form of the resource does not reach a project attachment.
		allowToAssign("role/"+supported, "role/"+viewerID)
		reset(t, inProject, http.StatusForbidden)
		allowToAssign("role/"+supported, "project/"+projectID+"/role/"+viewerID)
		reset(t, inProject, http.StatusNoContent)
		allowToAssign("role/" + supported)
	})

	t.Run("an email change needs control, a rename does not", func(t *testing.T) {
		expectStatus(t, env, helpdesk, http.MethodPatch, userPath(root), map[string]any{"full_name": "Renamed"}, http.StatusOK)
		expectStatus(t, env, helpdesk, http.MethodPatch, userPath(root), map[string]any{"email": "mine@example.com"}, http.StatusForbidden)
		expectStatus(t, env, helpdesk, http.MethodPatch, userPath(assignable), map[string]any{"email": "new@example.com"}, http.StatusOK)
	})

	t.Run("creating a user needs the default role", func(t *testing.T) {
		body := func(name string) map[string]any {
			return map[string]any{"username": name, "password": rulesPassword, "full_name": name}
		}
		expectStatus(t, env, helpdesk, http.MethodPost, "/api/v1/admin/users", body("too-early"), http.StatusForbidden)
		allowToAssign("role/"+supported, "role/"+userRoleID)
		expectStatus(t, env, helpdesk, http.MethodPost, "/api/v1/admin/users", body("on-time"), http.StatusCreated)

		// The requirement follows whichever role is the default.
		mustDoJSON(t, env, owner, http.MethodPut, roles+"/"+supported+"/default", nil, http.StatusOK)
		allowToAssign("role/" + userRoleID)
		expectStatus(t, env, helpdesk, http.MethodPost, "/api/v1/admin/users", body("old-default"), http.StatusForbidden)
		allowToAssign("role/" + supported)
		expectStatus(t, env, helpdesk, http.MethodPost, "/api/v1/admin/users", body("new-default"), http.StatusCreated)
	})

	t.Run("taking authority away needs no control", func(t *testing.T) {
		expectStatus(t, env, helpdesk, http.MethodDelete, userPath(mixed), nil, http.StatusNoContent)
	})
}

func TestE2EAuthz_AssigningIsScopedByResource(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)

	const roles = "/api/v1/admin/roles"
	granted := createRole(t, env, owner, roles, "GRANTABLE", policyOf(allow([]string{"plugins:read"}, "plugin/*")))
	other := createRole(t, env, owner, roles, "OTHER", policyOf(allow([]string{"settings:write"}, "settings")))

	t.Run("one platform role", func(t *testing.T) {
		createRole(t, env, owner, roles, "ASSIGNS_ONE", policyOf(allow([]string{"roles:assign"}, "role/"+granted)))
		newUser(t, env, "assigner", "ASSIGNS_ONE")
		client := newLoggedInClient(t, env, "assigner", rulesPassword)
		target := newUser(t, env, "target")
		attachPlatformRole(t, env, target, "OTHER")
		path := "/api/v1/admin/users/" + target.String() + "/roles"
		set := func(want int, ids ...string) {
			t.Helper()
			expectStatus(t, env, client, http.MethodPut, path, map[string]any{"role_ids": ids}, want)
		}

		// OTHER stays as it is, so only GRANTABLE needs permission.
		set(http.StatusOK, other, granted)
		set(http.StatusForbidden, granted) // removes OTHER
		set(http.StatusForbidden, granted, other, platformRoleID(t, env, "SUPER_ADMIN").String())
		set(http.StatusOK, other) // removes GRANTABLE
	})

	t.Run("one role in one project", func(t *testing.T) {
		first := createProject(t, env, owner, "Scoped One")
		second := createProject(t, env, owner, "Scoped Two")
		lead := newUser(t, env, "lead")
		teammate := newUser(t, env, "teammate")

		type team struct{ path, viewer, admin, teammate string }
		setUp := func(projectID string) team {
			viewer := builtinProjectRole(t, env, projectID, "Viewer")
			leadRole := createRole(t, env, owner, "/api/v1/projects/"+projectID+"/roles", "Lead", policyOf(
				allow([]string{"projects:read", "project.members:read"}, "project/"+projectID, "project/"+projectID+"/*"),
			))
			addMember(t, env, owner, projectID, lead, leadRole)
			return team{
				path:     "/api/v1/projects/" + projectID,
				viewer:   viewer,
				admin:    builtinProjectRole(t, env, projectID, "Admin"),
				teammate: addMember(t, env, owner, projectID, teammate, builtinProjectRole(t, env, projectID, "Editor")),
			}
		}
		one, two := setUp(first), setUp(second)

		createRole(t, env, owner, roles, "ASSIGNS_VIEWER_IN_ONE",
			policyOf(allow([]string{"roles:assign"}, "project/"+first+"/role/"+one.viewer)))
		attachPlatformRole(t, env, lead, "ASSIGNS_VIEWER_IN_ONE")
		client := newLoggedInClient(t, env, "lead", rulesPassword)

		editor := builtinProjectRole(t, env, first, "Editor")
		rolesOf := func(tm team) string { return tm.path + "/members/" + tm.teammate + "/roles" }
		expectStatus(t, env, client, http.MethodPut, rolesOf(one), map[string]any{"role_ids": []string{editor, one.viewer}}, http.StatusOK)
		expectStatus(t, env, client, http.MethodPut, rolesOf(one), map[string]any{"role_ids": []string{editor, one.admin}}, http.StatusForbidden)
		expectStatus(t, env, client, http.MethodPut, rolesOf(two),
			map[string]any{"role_ids": []string{builtinProjectRole(t, env, second, "Editor"), two.viewer}}, http.StatusForbidden)
	})
}

func TestE2EAuthz_ServiceAccountKeyNeedsControl(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)

	const (
		roles    = "/api/v1/admin/roles"
		accounts = "/api/v1/admin/service-accounts"
	)
	createRole(t, env, owner, roles, "SA_MANAGER", policyOf(allow(
		[]string{"service_accounts:read", "service_accounts:write"}, "service_account/*")))
	powerful := createRole(t, env, owner, roles, "POWERFUL", policyOf(allow([]string{"users:read"}, "user", "user/*")))
	newUser(t, env, "manager", "SA_MANAGER")
	manager := newLoggedInClient(t, env, "manager", rulesPassword)

	account := accounts + "/" + createdID(t, mustDoJSON(t, env, manager, http.MethodPost, accounts,
		map[string]any{"name": "ci"}, http.StatusCreated))
	mint := func(want int) envelope {
		t.Helper()
		return mustDoJSON(t, env, manager, http.MethodPost, account+"/api-keys", map[string]any{"name": "k"}, want)
	}

	// No roles yet, so there is nothing to borrow.
	mint(http.StatusCreated)

	mustDoJSON(t, env, owner, http.MethodPut, account+"/roles", map[string]any{"role_ids": []string{powerful}}, http.StatusOK)
	mint(http.StatusForbidden)

	ownerKey := createdID(t, mustDoJSON(t, env, owner, http.MethodPost, account+"/api-keys",
		map[string]any{"name": "owner-key"}, http.StatusCreated))
	expectStatus(t, env, manager, http.MethodDelete, account+"/api-keys/"+ownerKey, nil, http.StatusNoContent)

	// Holding the role is enough, and the key then carries exactly that role.
	assignPlatformRole(t, env, "manager", "SA_MANAGER", "POWERFUL")
	key, _ := assertDataMap(t, mint(http.StatusCreated))["key"].(string)
	req := mustRequest(env.ctx, t, http.MethodGet, env.base+"/api/v1/admin/users", nil)
	req.Header.Set("X-API-Key", key)
	resp := mustDo(t, &http.Client{}, req)
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)

	assignPlatformRole(t, env, "manager", "SA_MANAGER")
	mint(http.StatusForbidden)
	expectStatus(t, env, manager, http.MethodDelete, account, nil, http.StatusNoContent)
}

func TestE2EAuthz_ConfiguringAnAgentNeedsControl(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	owner := newOwner(t, env)

	// configure lists every way of changing what an agent runs.
	configure := []struct {
		name, method, suffix string
		body                 map[string]any
		ok                   int
		acp                  bool
	}{
		{"env var", http.MethodPost, "/env-vars", map[string]any{"key": "TOKEN", "value": "x"}, http.StatusOK, false},
		{"mcp server", http.MethodPost, "/mcp-servers", map[string]any{"server_name": "tools", "transport": "http", "url": "https://example.com/mcp"}, http.StatusCreated, false},
		{"skill", http.MethodPost, "/skills", map[string]any{"skill_name": "review", "skill_source": "inline", "skill_content": "# Review"}, http.StatusCreated, false},
		{"hook", http.MethodPost, "/hooks", map[string]any{"event": "tool.call.before", "matcher": "developer__shell", "command": "exit 0"}, http.StatusCreated, false},
		{"settings", http.MethodPatch, "", map[string]any{"system_prompt": "do something else"}, http.StatusOK, false},
		{"api key", http.MethodPost, "/mcp-agent-key", nil, http.StatusOK, true},
	}

	t.Run("project agent", func(t *testing.T) {
		projectID := createProject(t, env, owner, "Agents")
		base := "/api/v1/projects/" + projectID
		editor := builtinProjectRole(t, env, projectID, "Editor")
		admin := builtinProjectRole(t, env, projectID, "Admin")
		newAgent := func(body map[string]any) string {
			return base + "/agents/" + createdID(t, mustDoJSON(t, env, owner, http.MethodPost, base+"/agents", body, http.StatusCreated))
		}
		peer, boss := newAgent(llmAgentBody(editor, "peer-bot", nil)), newAgent(llmAgentBody(admin, "boss-bot", nil))
		peerACP, bossACP := newAgent(acpAgentBody(editor, "peer-acp", nil)), newAgent(acpAgentBody(admin, "boss-acp", nil))

		userID := newUser(t, env, "dev")
		memberID := addMember(t, env, owner, projectID, userID, editor)
		dev := newLoggedInClient(t, env, "dev", rulesPassword)

		for _, c := range configure {
			t.Run(c.name, func(t *testing.T) {
				own, other := peer, boss
				if c.acp {
					own, other = peerACP, bossACP
				}
				expectStatus(t, env, dev, c.method, own+c.suffix, c.body, c.ok)
				expectStatus(t, env, dev, c.method, other+c.suffix, c.body, http.StatusForbidden)
			})
		}
		expectStatus(t, env, dev, http.MethodGet, boss, nil, http.StatusOK)
		expectStatus(t, env, dev, http.MethodGet, boss+"/env-vars", nil, http.StatusOK)

		mustDoJSON(t, env, owner, http.MethodPut, base+"/members/"+memberID+"/roles",
			map[string]any{"role_ids": []string{admin}}, http.StatusOK)
		expectStatus(t, env, dev, http.MethodPost, boss+"/env-vars", map[string]any{"key": "NOW", "value": "x"}, http.StatusOK)
	})

	t.Run("global agent", func(t *testing.T) {
		createRole(t, env, owner, "/api/v1/admin/roles", "AGENT_KEEPER", policyOf(allow(
			[]string{"agents:read", "agents:write"}, "agent", "agent/*")))
		strong := createRole(t, env, owner, "/api/v1/admin/roles", "STRONG", policyOf(allow([]string{"settings:write"}, "settings")))
		newUser(t, env, "keeper", "AGENT_KEEPER", "USER")
		keeper := newLoggedInClient(t, env, "keeper", rulesPassword)

		newAgent := func(body map[string]any) string {
			return "/api/v1/admin/agents/" + createdID(t, mustDoJSON(t, env, keeper, http.MethodPost, "/api/v1/admin/agents", body, http.StatusCreated))
		}
		llm := newAgent(map[string]any{"name": "Global", "handle": "global-bot", "llm_provider": "openai", "llm_model": "gpt-4", "llm_api_key": "sk-test"})
		acp := newAgent(map[string]any{"name": "Global ACP", "handle": "global-acp", "agent_type": "acp", "acp_provider": "claude-code"})
		agentFor := func(isACP bool) string {
			if isACP {
				return acp
			}
			return llm
		}
		for _, c := range configure {
			expectStatus(t, env, keeper, c.method, agentFor(c.acp)+c.suffix, c.body, c.ok)
		}

		for _, path := range []string{llm, acp} {
			mustDoJSON(t, env, owner, http.MethodPut, path+"/roles", map[string]any{"role_ids": []string{strong}}, http.StatusOK)
		}
		for _, c := range configure {
			t.Run(c.name+" once it holds more", func(t *testing.T) {
				expectStatus(t, env, keeper, c.method, agentFor(c.acp)+c.suffix, c.body, http.StatusForbidden)
			})
		}
	})
}
