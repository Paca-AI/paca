package e2e_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"
)

// actionsFrom returns the "actions" list of a my-permissions response.
func actionsFrom(t *testing.T, out envelope) []string {
	t.Helper()
	raw, _ := assertDataMap(t, out)["actions"].([]any)
	acts := make([]string, 0, len(raw))
	for _, a := range raw {
		if s, ok := a.(string); ok {
			acts = append(acts, s)
		}
	}
	return acts
}

// TestDefaultAdminRole exercises the built-in ADMIN role exactly as the API
// seeds it: everything except managing users and workspace roles. ADMIN runs
// every project (even one it is not a member of), global agents and the rest
// of the workspace, sees users, service accounts and roles read-only, and is
// refused the root-equivalent actions (SSO, login security, service-account
// writes) that would let it get around those limits.
func TestDefaultAdminRole(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	const password = "supersecret"
	seedUser(t, env, "owner", password, "Owner")
	seedUser(t, env, "ws-admin", password, "Workspace Admin")
	seedUser(t, env, "victim", password, "Victim")
	assignPlatformRole(t, env, "owner", "SUPER_ADMIN")
	assignPlatformRole(t, env, "ws-admin", "ADMIN")

	owner := newLoggedInClient(t, env, "owner", password)
	admin := newLoggedInClient(t, env, "ws-admin", password)

	// The owner creates the projects; ADMIN is never added as a member, so
	// all its project access comes from the ADMIN role itself.
	newProject := func(name string) string {
		status, out := doJSON(t, env, owner, http.MethodPost, "/api/v1/projects", map[string]any{"name": name})
		if status != http.StatusCreated {
			t.Fatalf("create project %q: want 201, got %d (%s)", name, status, out.Error)
		}
		id, _ := assertDataMap(t, out)["id"].(string)
		return id
	}
	projectID := newProject("Admin Managed")
	projectPath := "/api/v1/projects/" + projectID

	victim, err := env.userRepo.FindByUsername(env.ctx, "victim")
	if err != nil {
		t.Fatalf("find victim: %v", err)
	}
	victimPath := "/api/v1/admin/users/" + victim.ID.String()
	adminRoleID := platformRoleID(t, env, "ADMIN")
	userRoleID := platformRoleID(t, env, "USER")

	t.Run("global_permissions", func(t *testing.T) {
		status, out := doJSON(t, env, admin, http.MethodGet, "/api/v1/users/me/global-permissions", nil)
		if status != http.StatusOK {
			t.Fatalf("global-permissions: want 200, got %d", status)
		}
		acts := actionsFrom(t, out)
		for _, a := range []string{
			"users:read", "roles:read", "service_accounts:read",
			"projects:read", "projects:create", "projects:write", "projects:delete",
			"agents:read", "agents:write", "plugins:read", "plugins:write",
			"settings:write", "git.identities:manage", "files:read", "files:write",
		} {
			if !slices.Contains(acts, a) {
				t.Errorf("ADMIN global permissions lack %q: %v", a, acts)
			}
		}
		for _, a := range []string{
			"users:write", "users:delete", "roles:write", "roles:assign",
			"service_accounts:write", "settings.sso:write", "settings.security:write",
		} {
			if slices.Contains(acts, a) {
				t.Errorf("ADMIN global permissions include withheld %q: %v", a, acts)
			}
		}
	})

	t.Run("project_permissions_without_membership", func(t *testing.T) {
		status, out := doJSON(t, env, admin, http.MethodGet, projectPath+"/members/me/permissions", nil)
		if status != http.StatusOK {
			t.Fatalf("project permissions: want 200, got %d", status)
		}
		acts := actionsFrom(t, out)
		for _, a := range []string{
			"projects:read", "projects:write", "projects:delete",
			"roles:read", "roles:write", "roles:assign", "project.members:write",
			"tasks:write", "docs:write", "environments:connect",
		} {
			if !slices.Contains(acts, a) {
				t.Errorf("ADMIN project permissions lack %q: %v", a, acts)
			}
		}
	})

	t.Run("manages_a_project_it_is_not_a_member_of", func(t *testing.T) {
		if status, out := doJSON(t, env, admin, http.MethodGet, projectPath, nil); status != http.StatusOK {
			t.Errorf("GET project: want 200, got %d (%s)", status, out.Error)
		}
		if status, out := doJSON(t, env, admin, http.MethodPatch, projectPath, map[string]any{"name": "Renamed By Admin"}); status != http.StatusOK {
			t.Errorf("PATCH project: want 200, got %d (%s)", status, out.Error)
		}
		if status, out := doJSON(t, env, owner, http.MethodGet, projectPath, nil); status != http.StatusOK {
			t.Errorf("owner GET project: want 200, got %d", status)
		} else if name, _ := assertDataMap(t, out)["name"].(string); name != "Renamed By Admin" {
			t.Errorf("project name = %q, want the admin's rename", name)
		}
		if status, out := doJSON(t, env, admin, http.MethodGet, projectPath+"/members", nil); status != http.StatusOK {
			t.Errorf("list members: want 200, got %d (%s)", status, out.Error)
		}
		if status, out := doJSON(t, env, admin, http.MethodGet, projectPath+"/roles", nil); status != http.StatusOK {
			t.Errorf("list project roles: want 200, got %d (%s)", status, out.Error)
		}
		status, out := doJSON(t, env, admin, http.MethodPost, projectPath+"/roles", map[string]any{
			"name":   "Admin Made",
			"policy": projectRolePolicy(projectID, "projects:read"),
		})
		if status != http.StatusCreated {
			t.Fatalf("create project role: want 201, got %d (%s)", status, out.Error)
		}
		roleID, _ := assertDataMap(t, out)["id"].(string)
		if status, out := doJSON(t, env, admin, http.MethodDelete, projectPath+"/roles/"+roleID, nil); status != http.StatusOK && status != http.StatusNoContent {
			t.Errorf("delete project role: want 200/204, got %d (%s)", status, out.Error)
		}
	})

	t.Run("deletes_a_project_it_is_not_a_member_of", func(t *testing.T) {
		doomed := newProject("Admin Deletes")
		if status, out := doJSON(t, env, admin, http.MethodDelete, "/api/v1/projects/"+doomed, nil); status != http.StatusOK && status != http.StatusNoContent {
			t.Fatalf("DELETE project: want 200/204, got %d (%s)", status, out.Error)
		}
		if status, _ := doJSON(t, env, owner, http.MethodGet, "/api/v1/projects/"+doomed, nil); status != http.StatusNotFound {
			t.Errorf("deleted project: want 404 for the owner, got %d", status)
		}
	})

	t.Run("creates_a_project", func(t *testing.T) {
		if status, out := doJSON(t, env, admin, http.MethodPost, "/api/v1/projects", map[string]any{"name": "Admin Created"}); status != http.StatusCreated {
			t.Errorf("POST project: want 201, got %d (%s)", status, out.Error)
		}
	})

	t.Run("manages_global_agents", func(t *testing.T) {
		newAgent := func() (int, envelope) {
			return doJSON(t, env, admin, http.MethodPost, "/api/v1/admin/agents", map[string]any{
				"name": "Admin Bot", "handle": "admin-bot-" + uuid.NewString()[:8],
				"agent_type": "acp", "acp_provider": "claude-code",
			})
		}
		// A new global agent starts with USER. ADMIN alone neither holds nor
		// may assign it, so it takes USER next to ADMIN to create one.
		if status, _ := newAgent(); status != http.StatusForbidden {
			t.Errorf("create global agent without the default role: want 403, got %d", status)
		}
		assignPlatformRole(t, env, "ws-admin", "ADMIN", "USER")
		defer assignPlatformRole(t, env, "ws-admin", "ADMIN")
		status, out := newAgent()
		if status != http.StatusCreated {
			t.Fatalf("create global agent: want 201, got %d (%s)", status, out.Error)
		}
		agentPath := "/api/v1/admin/agents/" + assertDataMap(t, out)["id"].(string)
		if status, out := doJSON(t, env, admin, http.MethodGet, "/api/v1/admin/agents", nil); status != http.StatusOK {
			t.Errorf("list global agents: want 200, got %d (%s)", status, out.Error)
		}
		if status, out := doJSON(t, env, admin, http.MethodGet, agentPath+"/roles", nil); status != http.StatusOK {
			t.Errorf("read global agent roles: want 200, got %d (%s)", status, out.Error)
		}
		// Giving the agent a role is role assignment, which ADMIN does not hold.
		if status, _ := doJSON(t, env, admin, http.MethodPut, agentPath+"/roles", map[string]any{
			"role_ids": []string{adminRoleID.String()},
		}); status != http.StatusForbidden {
			t.Errorf("assign global agent roles: want 403, got %d", status)
		}
	})

	t.Run("reads_users_roles_and_service_accounts", func(t *testing.T) {
		for _, path := range []string{
			"/api/v1/admin/users",
			victimPath,
			victimPath + "/roles",
			"/api/v1/admin/roles",
			"/api/v1/admin/roles/" + adminRoleID.String(),
			"/api/v1/admin/service-accounts",
		} {
			if status, out := doJSON(t, env, admin, http.MethodGet, path, nil); status != http.StatusOK {
				t.Errorf("GET %s: want 200, got %d (%s)", path, status, out.Error)
			}
		}
	})

	forbidden := []struct {
		name, method, path string
		body               any
	}{
		{"create_user", http.MethodPost, "/api/v1/admin/users", map[string]any{
			"username": "newbie", "password": password, "full_name": "Newbie",
		}},
		{"edit_user", http.MethodPatch, victimPath, map[string]any{"full_name": "Renamed"}},
		{"reset_password", http.MethodPatch, victimPath + "/password", map[string]any{"new_password": "anothersecret"}},
		{"delete_user", http.MethodDelete, victimPath, nil},
		{"assign_user_roles", http.MethodPut, victimPath + "/roles", map[string]any{
			"role_ids": []string{adminRoleID.String()},
		}},
		{"create_workspace_role", http.MethodPost, "/api/v1/admin/roles", map[string]any{
			"name": "SNEAKY", "policy": readOnlyPolicy(),
		}},
		{"edit_workspace_role", http.MethodPut, "/api/v1/admin/roles/" + adminRoleID.String(), map[string]any{
			"name": "ADMIN", "policy": readOnlyPolicy(),
		}},
		{"set_default_role", http.MethodPut, "/api/v1/admin/roles/" + adminRoleID.String() + "/default", nil},
		{"delete_workspace_role", http.MethodDelete, "/api/v1/admin/roles/" + userRoleID.String(), nil},
		{"create_service_account", http.MethodPost, "/api/v1/admin/service-accounts", map[string]any{"name": "svc"}},
		{"read_sso_providers", http.MethodGet, "/api/v1/admin/sso/providers", nil},
		{"read_login_security", http.MethodGet, "/api/v1/admin/auth-security", nil},
		{"reset_user_mfa", http.MethodDelete, victimPath + "/mfa", nil},
	}
	for _, tc := range forbidden {
		t.Run("forbidden_"+tc.name, func(t *testing.T) {
			if status, _ := doJSON(t, env, admin, tc.method, tc.path, tc.body); status != http.StatusForbidden {
				t.Errorf("%s %s: want 403, got %d", tc.method, tc.path, status)
			}
		})
	}

	t.Run("nothing_was_modified", func(t *testing.T) {
		if got := roleNameOf(t, env, "victim"); got != "USER" {
			t.Errorf("victim role changed to %q", got)
		}
		if platformRoleExists(t, env, "SNEAKY") {
			t.Error("SNEAKY role was created")
		}
		if _, err := env.userRepo.FindByUsername(env.ctx, "newbie"); err == nil {
			t.Error("newbie user was created")
		}
		v, err := env.userRepo.FindByUsername(env.ctx, "victim")
		if err != nil {
			t.Fatalf("victim was deleted: %v", err)
		}
		if v.FullName != "Victim" {
			t.Errorf("victim full name changed to %q", v.FullName)
		}
	})

	// ADMIN is written as Allow statements only, so it takes nothing away
	// from someone who also holds SUPER_ADMIN.
	t.Run("adds_nothing_negative_to_super_admin", func(t *testing.T) {
		seedUser(t, env, "both", password, "Both Roles")
		assignPlatformRole(t, env, "both", "SUPER_ADMIN", "ADMIN")
		both := newLoggedInClient(t, env, "both", password)
		if status, out := doJSON(t, env, both, http.MethodPost, "/api/v1/admin/users", map[string]any{
			"username": "made-by-both", "password": password, "full_name": "Made By Both",
		}); status != http.StatusCreated {
			t.Errorf("SUPER_ADMIN+ADMIN create user: want 201, got %d (%s)", status, out.Error)
		}
		if status, _ := doJSON(t, env, both, http.MethodGet, "/api/v1/admin/sso/providers", nil); status != http.StatusOK {
			t.Errorf("SUPER_ADMIN+ADMIN list SSO providers: want 200, got %d", status)
		}
	})
}
