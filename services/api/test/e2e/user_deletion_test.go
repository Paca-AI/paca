package e2e_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// DELETE /admin/users deletes users only: the ids of the other account kinds are
// unknown to it, and the accounts survive.
func TestUserDeletion_OnlyDeletesUsers(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	const password = "supersecret"
	seedUser(t, env, "owner", password, "Owner")
	assignPlatformRole(t, env, "owner", "SUPER_ADMIN")
	owner := newLoggedInClient(t, env, "owner", password)

	for _, tc := range []struct {
		kind, collection string
		body             map[string]any
	}{
		{"service_account", "/api/v1/admin/service-accounts", map[string]any{"name": "svc"}},
		{"agent", "/api/v1/admin/agents", map[string]any{
			"name": "Bot", "handle": "bot-" + uuid.NewString()[:8],
			"agent_type": "acp", "acp_provider": "claude-code",
		}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			status, out := doJSON(t, env, owner, http.MethodPost, tc.collection, tc.body)
			if status != http.StatusCreated {
				t.Fatalf("create: want 201, got %d (%s)", status, out.Error)
			}
			id := assertDataMap(t, out)["id"].(string)

			status, out = doJSON(t, env, owner, http.MethodDelete, "/api/v1/admin/users/"+id, nil)
			if status != http.StatusNotFound || out.ErrorCode != "USER_NOT_FOUND" {
				t.Errorf("delete through users: want 404 USER_NOT_FOUND, got %d %s", status, out.ErrorCode)
			}
			if status, out := doJSON(t, env, owner, http.MethodGet, tc.collection+"/"+id, nil); status != http.StatusOK {
				t.Errorf("the account must survive: got %d (%s)", status, out.Error)
			}
		})
	}
}

// users:delete alone must not be enough to leave the workspace with nobody able
// to administer it, neither by someone else nor by the last admin themselves.
func TestUserDeletion_KeepsTheLastFullAccessUser(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	const password = "supersecret"
	seedUser(t, env, "owner", password, "Owner")
	assignPlatformRole(t, env, "owner", "SUPER_ADMIN")
	createPlatformRole(t, env, "DELETER", "users:read", "users:delete")
	seedUser(t, env, "deleter", password, "Deleter")
	assignPlatformRole(t, env, "deleter", "DELETER")
	owner := newLoggedInClient(t, env, "owner", password)
	deleter := newLoggedInClient(t, env, "deleter", password)

	ownerUser, err := env.userRepo.FindByUsername(env.ctx, "owner")
	if err != nil {
		t.Fatalf("find owner: %v", err)
	}
	ownerPath := "/api/v1/admin/users/" + ownerUser.ID.String()

	for name, client := range map[string]*http.Client{"deleter": deleter, "owner": owner} {
		status, out := doJSON(t, env, client, http.MethodDelete, ownerPath, nil)
		if status != http.StatusConflict || out.ErrorCode != "ROLE_LAST_FULL_ACCESS" {
			t.Errorf("%s deleting the last full-access user: want 409 ROLE_LAST_FULL_ACCESS, got %d %s", name, status, out.ErrorCode)
		}
	}
	if status, out := doJSON(t, env, owner, http.MethodGet, ownerPath, nil); status != http.StatusOK {
		t.Fatalf("the owner must survive: got %d (%s)", status, out.Error)
	}

	// With a second full-access user the first can go.
	seedUser(t, env, "successor", password, "Successor")
	assignPlatformRole(t, env, "successor", "SUPER_ADMIN")
	if status, out := doJSON(t, env, deleter, http.MethodDelete, ownerPath, nil); status != http.StatusNoContent {
		t.Fatalf("delete with a successor: want 204, got %d (%s)", status, out.Error)
	}
}
