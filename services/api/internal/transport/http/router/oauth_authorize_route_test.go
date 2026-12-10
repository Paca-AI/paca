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
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// GET /oauth/authorize exists only with OAUTH_ENABLED (a non-nil handler)
// and shares the auth rate limit, because it is public.
func TestOAuthAuthorizeMountedOnlyWhenEnabledAndRateLimited(t *testing.T) {
	get := func(h http.Handler) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/oauth/authorize?client_id=nobody", nil)
		req.RemoteAddr = "203.0.113.9:1234"
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	off := coverageDeps(newTestIAM(&iamUserStore{}))
	off.OAuthAuthorize = nil
	if code := get(New(off)); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Errorf("disabled: GET /oauth/authorize = %d, want 404/405", code)
	}

	provider, err := oauthsvc.NewProvider("https://paca.example.com", config.OAuthConfig{
		Enabled: true, HMACSecret: []byte(strings.Repeat("s", 32)),
		AccessTokenTTL: time.Hour, RefreshTokenTTL: time.Hour,
	}, storage.NewMemoryStore())
	if err != nil {
		t.Fatal(err)
	}
	on := coverageDeps(newTestIAM(&iamUserStore{}))
	on.OAuthAuthorize = handler.NewOAuthAuthorizeHandler(provider, "https://paca.example.com")
	on.AuthRateLimit = 1
	r := New(on)
	if first := get(r); first != http.StatusUnauthorized { // unknown client: reached the handler
		t.Errorf("enabled: first GET /oauth/authorize = %d, want 401 from the handler", first)
	}
	if second := get(r); second != http.StatusTooManyRequests {
		t.Errorf("enabled: second GET /oauth/authorize = %d, want 429", second)
	}
}

// The consent API exists only with OAUTH_ENABLED, needs a signed-in session
// (401 without), and a session reaches the handler (400 for the empty query).
func TestOAuthConsentMountedOnlyWhenEnabledAndSessionOnly(t *testing.T) {
	provider, err := oauthsvc.NewProvider("https://paca.example.com", config.OAuthConfig{
		Enabled: true, HMACSecret: []byte(strings.Repeat("s", 32)),
		AccessTokenTTL: time.Hour, RefreshTokenTTL: time.Hour,
	}, storage.NewMemoryStore())
	if err != nil {
		t.Fatal(err)
	}
	call := func(deps Deps, method, token string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/v1/oauth/consent", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		New(deps).ServeHTTP(rec, req)
		return rec.Code
	}
	off := coverageDeps(newTestIAM(&iamUserStore{}))
	off.OAuthConsent = nil
	if code := call(off, http.MethodGet, issueAccessTokenForRouterTests(t)); code != http.StatusNotFound {
		t.Errorf("disabled: GET = %d, want 404", code)
	}
	on := coverageDeps(newTestIAM(&iamUserStore{}))
	on.OAuthConsent = handler.NewOAuthConsentHandler(provider, nil, "https://paca.example.com")
	for _, m := range []string{http.MethodGet, http.MethodPost} {
		if code := call(on, m, ""); code != http.StatusUnauthorized {
			t.Errorf("enabled, no session: %s = %d, want 401", m, code)
		}
		if code := call(on, m, issueAccessTokenForRouterTests(t)); code != http.StatusBadRequest {
			t.Errorf("enabled, session: %s = %d, want 400 from the handler", m, code)
		}
	}
}

type stubKeyAuth struct{ key *apikeydom.APIKey }

func (s stubKeyAuth) Authenticate(context.Context, string) (*apikeydom.APIKey, error) {
	return s.key, nil
}

// An API key, even a user's own, must not be able to authorize a connector.
func TestOAuthConsentRefusesAPIKeyCallers(t *testing.T) {
	deps := coverageDeps(newTestIAM(&iamUserStore{}))
	deps.OAuthConsent = handler.NewOAuthConsentHandler(nil, nil, "https://paca.example.com")
	deps.APIKeyAuth = stubKeyAuth{&apikeydom.APIKey{ID: uuid.New(), AccountID: uuid.New(), AccountKind: accountdom.KindUser}}
	r := New(deps)
	for _, m := range []string{http.MethodGet, http.MethodPost} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(m, "/api/v1/oauth/consent", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "ApiKey paca_key")
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s with an API key = %d, want 403", m, rec.Code)
		}
	}
}
