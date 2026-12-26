package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite/storage"

	"github.com/Paca-AI/api/internal/config"
	accountdom "github.com/Paca-AI/api/internal/domain/account"
	apikeydom "github.com/Paca-AI/api/internal/domain/apikey"
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

// POST /oauth/revoke exists only with OAUTH_ENABLED and is rate-limited at 3x
// the auth limit, like /oauth/token.
func TestOAuthRevokeMountedOnlyWhenEnabledAndRateLimited(t *testing.T) {
	post := func(h http.Handler) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/revoke", strings.NewReader("token=x&client_id=nobody"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "203.0.113.9:1234"
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	off := coverageDeps(newTestIAM(&iamUserStore{}))
	off.OAuthRevoke = nil
	if code := post(New(off)); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Errorf("disabled: POST /oauth/revoke = %d, want 404/405", code)
	}

	provider, err := oauthsvc.NewProvider("https://paca.example.com", config.OAuthConfig{
		Enabled: true, HMACSecret: []byte(strings.Repeat("s", 32)),
		AccessTokenTTL: time.Hour, RefreshTokenTTL: time.Hour,
	}, storage.NewMemoryStore())
	if err != nil {
		t.Fatal(err)
	}
	on := coverageDeps(newTestIAM(&iamUserStore{}))
	on.OAuthRevoke = handler.NewOAuthRevokeHandler(provider)
	on.AuthRateLimit = 1
	r := New(on)
	for i := 1; i <= 3; i++ {
		if code := post(r); code != http.StatusUnauthorized {
			t.Fatalf("enabled: POST #%d = %d, want 401 invalid_client from the handler", i, code)
		}
	}
	if code := post(r); code != http.StatusTooManyRequests {
		t.Errorf("enabled: POST #4 = %d, want 429", code)
	}
}

type stubOAuthTokens struct{ account uuid.UUID }

func (s stubOAuthTokens) AuthenticateAccessToken(context.Context, string) (uuid.UUID, accountdom.Kind, string, error) {
	return s.account, accountdom.KindUser, "grant", nil
}

type fakeConnectorStore struct{ listed, revoked int }

func (f *fakeConnectorStore) ListConnectors(context.Context, uuid.UUID) ([]oauthdom.Connector, error) {
	f.listed++
	return nil, nil
}

func (f *fakeConnectorStore) RevokeConnector(context.Context, uuid.UUID, string) ([]uuid.UUID, error) {
	f.revoked++
	return nil, nil
}

// The connector routes exist only with OAUTH_ENABLED, and only a human's web
// session reaches the handlers: an API key and an ory_at_ token get 403.
func TestOAuthConnectorRoutesAreSessionOnlyAndFlagGated(t *testing.T) {
	const path = "/api/v1/users/me/oauth-connectors"
	call := func(h http.Handler, method, p string, hdr map[string]string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), method, p, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	session := map[string]string{"Authorization": "Bearer " + issueAccessTokenForRouterTests(t)}

	off := coverageDeps(newTestIAM(&iamUserStore{}))
	off.OAuthConnectors = nil
	for _, m := range [][2]string{{http.MethodGet, path}, {http.MethodDelete, path + "/claude"}} {
		if code := call(New(off), m[0], m[1], session); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
			t.Errorf("disabled: %s %s = %d, want 404/405", m[0], m[1], code)
		}
	}

	store := &fakeConnectorStore{}
	user := uuid.New()
	on := coverageDeps(newTestIAM(&iamUserStore{}))
	on.OAuthConnectors = handler.NewOAuthConnectorHandler(store)
	on.APIKeyAuth = httpmw.WithOAuth(
		stubKeyAuth{&apikeydom.APIKey{ID: uuid.New(), AccountID: user, AccountKind: accountdom.KindUser}},
		stubOAuthTokens{user})
	r := New(on)

	for name, hdr := range map[string]map[string]string{
		"api key":     {"Authorization": "ApiKey paca_key"},
		"oauth token": {"Authorization": "Bearer ory_at_abc.def"},
	} {
		for _, m := range [][2]string{{http.MethodGet, path}, {http.MethodDelete, path + "/claude"}} {
			if code := call(r, m[0], m[1], hdr); code != http.StatusForbidden {
				t.Errorf("%s: %s %s = %d, want 403", name, m[0], m[1], code)
			}
		}
	}
	if store.listed+store.revoked != 0 {
		t.Fatalf("a non-session caller reached the store (list %d, revoke %d)", store.listed, store.revoked)
	}
	if code := call(r, http.MethodGet, path, nil); code != http.StatusUnauthorized {
		t.Errorf("anonymous GET = %d, want 401", code)
	}
	if code := call(r, http.MethodGet, path, session); code != http.StatusOK {
		t.Errorf("session GET = %d, want 200", code)
	}
	if code := call(r, http.MethodDelete, path+"/claude", session); code != http.StatusNoContent {
		t.Errorf("session DELETE = %d, want 204", code)
	}
}
