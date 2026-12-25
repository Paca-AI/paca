package handler_test

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ory/fosite"
	"github.com/ory/fosite/storage"

	"github.com/Paca-AI/api/internal/config"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

const (
	authzPublicURL = "https://paca.example.com"
	authzResource  = authzPublicURL + "/mcp"
	authzVerifier  = "a-long-enough-code-verifier-0123456789-abcdefghijklmnop"
)

func newAuthorizeHandler(t *testing.T) *handler.OAuthAuthorizeHandler {
	t.Helper()
	h, _ := newTestOAuthProvider(t)
	return h
}

// newTestOAuthProvider returns the authorize handler and its fosite provider
// over a MemoryStore holding one public client, "claude".
func newTestOAuthProvider(t *testing.T) (*handler.OAuthAuthorizeHandler, fosite.OAuth2Provider) {
	t.Helper()
	store := storage.NewMemoryStore()
	store.Clients["claude"] = &fosite.DefaultOpenIDConnectClient{
		DefaultClient: &fosite.DefaultClient{
			ID: "claude", RedirectURIs: []string{claudeCallback},
			GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
			Scopes: []string{"mcp", "offline_access"}, Audience: []string{authzResource}, Public: true,
		},
		TokenEndpointAuthMethod: "none",
	}
	store.Clients["local"] = &fosite.DefaultOpenIDConnectClient{
		DefaultClient: &fosite.DefaultClient{
			ID: "local", RedirectURIs: []string{"http://127.0.0.1/cb"},
			GrantTypes: []string{"authorization_code"}, ResponseTypes: []string{"code"},
			Scopes: []string{"mcp"}, Audience: []string{authzResource}, Public: true,
		},
		TokenEndpointAuthMethod: "none",
	}
	store.Clients["cli"] = &fosite.DefaultOpenIDConnectClient{
		DefaultClient: &fosite.DefaultClient{
			ID: "cli", RedirectURIs: []string{"http://127.0.0.1/cb"},
			GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
			Scopes: []string{"agent", "mcp", "offline_access"}, Audience: []string{authzResource}, Public: true,
		},
		TokenEndpointAuthMethod: "none",
	}
	p, err := oauthsvc.NewProvider(authzPublicURL, config.OAuthConfig{
		Enabled: true, HMACSecret: []byte(strings.Repeat("s", 32)),
		AccessTokenTTL: time.Hour, RefreshTokenTTL: time.Hour,
	}, store)
	if err != nil {
		t.Fatal(err)
	}
	return handler.NewOAuthAuthorizeHandler(p, authzPublicURL), p
}

func authzQuery(mutate func(url.Values)) url.Values {
	sum := sha256.Sum256([]byte(authzVerifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {"claude"},
		"redirect_uri":          {claudeCallback},
		"scope":                 {"mcp offline_access"},
		"state":                 {"state-0123456789"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"resource":              {authzResource},
	}
	if mutate != nil {
		mutate(q)
	}
	return q
}

func getAuthorize(t *testing.T, rawQuery string) *httptest.ResponseRecorder {
	t.Helper()
	h := newAuthorizeHandler(t)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/oauth/authorize?"+rawQuery, nil)
	rec := httptest.NewRecorder()
	h.Authorize(rec, req)
	return rec
}

func TestOAuthAuthorize_ValidRequestRedirectsToConsentWithSameQuery(t *testing.T) {
	raw := authzQuery(nil).Encode()
	rec := getAuthorize(t, raw)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if got, want := rec.Header().Get("Location"), authzPublicURL+"/oauth/consent?"+raw; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
}

// Whatever the client sends, the consent redirect stays on PUBLIC_URL.
func TestOAuthAuthorize_ConsentRedirectCannotLeavePublicURL(t *testing.T) {
	raw := authzQuery(func(q url.Values) { q.Set("state", "//evil.example.com/x?y=1&state-0123456789") }).Encode()
	rec := getAuthorize(t, raw)
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || loc.Scheme != "https" || loc.Host != "paca.example.com" || loc.Path != "/oauth/consent" {
		t.Errorf("Location = %q (err %v)", rec.Header().Get("Location"), err)
	}
}

// A request that cannot be issued is refused before the user sees consent, by
// an error redirect to the registered URI that carries state.
func TestOAuthAuthorize_RejectsBeforeConsent(t *testing.T) {
	cases := map[string]struct {
		mutate func(url.Values)
		code   string
	}{
		"no code_challenge":   {func(q url.Values) { q.Del("code_challenge") }, "invalid_request"},
		"plain method":        {func(q url.Values) { q.Set("code_challenge_method", "plain") }, "invalid_request"},
		"no method":           {func(q url.Values) { q.Del("code_challenge_method") }, "invalid_request"},
		"no resource":         {func(q url.Values) { q.Del("resource") }, "invalid_target"},
		"wrong resource":      {func(q url.Values) { q.Set("resource", "https://evil.example.com/mcp") }, "invalid_target"},
		"unknown scope":       {func(q url.Values) { q.Set("scope", "mcp admin") }, "invalid_scope"},
		"implicit grant type": {func(q url.Values) { q.Set("response_type", "token") }, "unsupported_response_type"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rec := getAuthorize(t, authzQuery(tc.mutate).Encode())
			loc, err := url.Parse(rec.Header().Get("Location"))
			if err != nil || rec.Code < 300 || rec.Code > 399 || !strings.HasPrefix(loc.String(), claudeCallback+"?") {
				t.Fatalf("want an error redirect to the registered callback, got %d Location %q body %s", rec.Code, rec.Header().Get("Location"), rec.Body)
			}
			if loc.Query().Get("error") != tc.code {
				t.Errorf("error = %q, want %q", loc.Query().Get("error"), tc.code)
			}
			if loc.Query().Get("state") != "state-0123456789" {
				t.Errorf("state not echoed: %q", loc.Query().Get("state"))
			}
			if strings.Contains(loc.Path, "consent") {
				t.Errorf("redirected to consent: %s", loc)
			}
		})
	}
}

// An unknown client or an unregistered redirect URI is never redirected to
// (RFC 6749 4.1.2.1): an error on this page instead (fosite answers 401
// invalid_client for an unknown client and 400 for a bad redirect URI).
func TestOAuthAuthorize_BadClientOrRedirectIsNotRedirected(t *testing.T) {
	cases := map[string]func(url.Values){
		"unknown client":             func(q url.Values) { q.Set("client_id", "nobody") },
		"unregistered redirect":      func(q url.Values) { q.Set("redirect_uri", "https://evil.example.com/cb") },
		"redirect with extra suffix": func(q url.Values) { q.Set("redirect_uri", claudeCallback+"/x") },
		"redirect with query":        func(q url.Values) { q.Set("redirect_uri", claudeCallback+"?a=b") },
		"http downgrade":             func(q url.Values) { q.Set("redirect_uri", "http://claude.ai/api/mcp/auth_callback") },
		"unknown client and no pkce": func(q url.Values) { q.Set("client_id", "nobody"); q.Del("code_challenge") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			rec := getAuthorize(t, authzQuery(mutate).Encode())
			if rec.Code != http.StatusBadRequest && rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 400 or 401; body %s", rec.Code, rec.Body)
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Errorf("redirected to %q", loc)
			}
		})
	}
}
