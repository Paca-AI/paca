package e2e_test

import (
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

// signedIn is one device of a user: its client, and the cookies it was given at
// sign-in, so they can be replayed after the server has moved on.
type signedIn struct {
	access, refresh *http.Cookie
}

func signIn(t *testing.T, env *e2eEnv, username, password string) signedIn {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	resp := login(env.ctx, t, client, env.base, username, password)
	defer func() { _ = resp.Body.Close() }()
	s := signedIn{access: findCookie(resp, "access_token"), refresh: findCookie(resp, "refresh_token")}
	if s.access == nil || s.refresh == nil {
		t.Fatal("login set no token cookies")
	}
	return s
}

// statuses are what the device's access token and refresh token are now worth.
func (s signedIn) statuses(t *testing.T, env *e2eEnv) (access, refresh int) {
	t.Helper()
	call := func(method, path string, cookie *http.Cookie) int {
		req := mustRequest(env.ctx, t, method, env.base+path, nil)
		req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
		resp := mustDo(t, &http.Client{Timeout: 30 * time.Second}, req)
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode
	}
	// The access token first: a successful refresh rotates the other one.
	return call(http.MethodGet, "/api/v1/users/me", s.access),
		call(http.MethodPost, "/api/v1/auth/refresh", s.refresh)
}

func assertSignedOut(t *testing.T, env *e2eEnv, devices ...signedIn) {
	t.Helper()
	for i, d := range devices {
		access, refresh := d.statuses(t, env)
		if access != http.StatusUnauthorized || refresh != http.StatusUnauthorized {
			t.Errorf("device %d: access %d, refresh %d, want 401 for both", i, access, refresh)
		}
	}
}

func assertSignedIn(t *testing.T, env *e2eEnv, d signedIn) {
	t.Helper()
	access, refresh := d.statuses(t, env)
	if access != http.StatusOK || refresh != http.StatusOK {
		t.Errorf("access %d, refresh %d, want 200 for both", access, refresh)
	}
}

func TestE2ESessionRevocation(t *testing.T) {
	t.Parallel()
	const oldPassword, newPassword = "old-password-1", "new-password-2"

	setup := func(t *testing.T) (env *e2eEnv, owner *http.Client, userPath string, devices []signedIn) {
		t.Helper()
		env = newE2EEnv(t)
		seedUser(t, env, "owner", oldPassword, "Owner")
		assignPlatformRole(t, env, "owner", "SUPER_ADMIN")
		owner = newLoggedInClient(t, env, "owner", oldPassword)
		seedUser(t, env, "member", oldPassword, "Member")
		u, err := env.userRepo.FindByUsername(env.ctx, "member")
		if err != nil {
			t.Fatalf("find member: %v", err)
		}
		devices = []signedIn{signIn(t, env, "member", oldPassword), signIn(t, env, "member", oldPassword)}
		return env, owner, "/api/v1/admin/users/" + u.ID.String(), devices
	}
	adminReset := func(t *testing.T, env *e2eEnv, owner *http.Client, userPath string) {
		t.Helper()
		status, out := doJSON(t, env, owner, http.MethodPatch, userPath+"/password",
			map[string]any{"new_password": newPassword})
		if status != http.StatusNoContent {
			t.Fatalf("reset: want 204, got %d (%s)", status, out.Error)
		}
	}
	setWithToken := func(t *testing.T, env *e2eEnv, token string) int {
		t.Helper()
		status, _ := doJSON(t, env, &http.Client{Timeout: 30 * time.Second}, http.MethodPost, "/api/v1/auth/password/set",
			map[string]any{"token": token, "new_password": "chosen-password-3"})
		return status
	}
	// issueLink has the member wait for a password, as an invited account does.
	issueLink := func(t *testing.T, env *e2eEnv) string {
		t.Helper()
		u, err := env.userRepo.FindByUsername(env.ctx, "member")
		if err != nil {
			t.Fatalf("find member: %v", err)
		}
		if _, err := env.db.ExecContext(env.ctx, `UPDATE users SET must_change_password = true WHERE id = $1`, u.ID); err != nil {
			t.Fatalf("mark pending: %v", err)
		}
		token, _, err := env.userService.IssuePasswordSetToken(env.ctx, u.ID)
		if err != nil {
			t.Fatalf("issue token: %v", err)
		}
		return token
	}

	t.Run("password change signs out every device", func(t *testing.T) {
		t.Parallel()
		env, _, _, devices := setup(t)
		_, rawKey := createAPIKey(t, env, &http.Client{Timeout: 30 * time.Second}, devices[0].access.Value, "script")
		client := newLoggedInClient(t, env, "member", oldPassword)

		status, out := doJSON(t, env, client, http.MethodPatch, "/api/v1/users/me/password",
			map[string]any{"current_password": oldPassword, "new_password": newPassword})
		if status != http.StatusNoContent {
			t.Fatalf("change: want 204, got %d (%s)", status, out.Error)
		}
		assertSignedOut(t, env, devices...)
		assertSignedIn(t, env, signIn(t, env, "member", newPassword))

		// API keys are separate credentials, revoked by their owner.
		req := mustRequest(env.ctx, t, http.MethodGet, env.base+"/api/v1/users/me", nil)
		req.Header.Set("X-API-Key", rawKey)
		resp := mustDo(t, &http.Client{Timeout: 30 * time.Second}, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
	})

	t.Run("admin reset signs out every device and voids earlier links", func(t *testing.T) {
		t.Parallel()
		env, owner, userPath, devices := setup(t)
		oldLink := issueLink(t, env)

		adminReset(t, env, owner, userPath)

		assertSignedOut(t, env, devices...)
		if status := setWithToken(t, env, oldLink); status == http.StatusNoContent {
			t.Error("a link issued before the reset must not set the password")
		}
		signIn(t, env, "member", newPassword)
		// Other accounts are untouched.
		if status, out := doJSON(t, env, owner, http.MethodGet, userPath, nil); status != http.StatusOK {
			t.Errorf("admin session: want 200, got %d (%s)", status, out.Error)
		}
	})

	t.Run("self reset by link signs out every device", func(t *testing.T) {
		t.Parallel()
		env, _, _, devices := setup(t)
		first, second := issueLink(t, env), issueLink(t, env)

		if status := setWithToken(t, env, second); status != http.StatusNoContent {
			t.Fatalf("set password: want 204, got %d", status)
		}
		assertSignedOut(t, env, devices...)
		u, err := env.userRepo.FindByUsername(env.ctx, "member")
		if err != nil {
			t.Fatalf("find member: %v", err)
		}
		if _, err := env.db.ExecContext(env.ctx, `UPDATE users SET must_change_password = true WHERE id = $1`, u.ID); err != nil {
			t.Fatalf("mark pending: %v", err)
		}
		if status := setWithToken(t, env, first); status == http.StatusNoContent {
			t.Error("the other outstanding link must be void")
		}
	})

	t.Run("deletion signs out every device", func(t *testing.T) {
		t.Parallel()
		env, owner, userPath, devices := setup(t)

		if status, out := doJSON(t, env, owner, http.MethodDelete, userPath, nil); status != http.StatusNoContent {
			t.Fatalf("delete: want 204, got %d (%s)", status, out.Error)
		}
		assertSignedOut(t, env, devices...)
	})
}
