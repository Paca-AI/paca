package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ory/fosite/storage"

	"github.com/Paca-AI/api/internal/config"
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
