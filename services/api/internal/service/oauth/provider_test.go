package oauthsvc

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"
	"github.com/ory/fosite/storage"
	"golang.org/x/crypto/bcrypt"

	"github.com/Paca-AI/api/internal/config"
)

// These tests drive the composed fosite provider the way S4–S6's handlers
// will, against fosite's own MemoryStore. The Postgres store runs the same
// flow in repository/postgres (oauth_flow_pg_test.go).

const (
	testPublicURL = "https://paca.example.com"
	testResource  = testPublicURL + "/mcp"
	testRedirect  = "https://claude.ai/api/mcp/auth_callback"
	testVerifier  = "a-long-enough-code-verifier-0123456789-abcdefghijklmnop"
)

func testConfig() config.OAuthConfig {
	return config.OAuthConfig{
		Enabled:         true,
		HMACSecret:      []byte(strings.Repeat("s", 32)),
		AccessTokenTTL:  time.Hour,
		RefreshTokenTTL: 720 * time.Hour,
	}
}

// newTestProvider returns a provider over a MemoryStore holding one public
// client registered like a Claude connector.
func newTestProvider(t *testing.T, cfg config.OAuthConfig) (fosite.OAuth2Provider, *storage.MemoryStore) {
	t.Helper()
	store := storage.NewMemoryStore()
	store.Clients["claude"] = &fosite.DefaultOpenIDConnectClient{
		DefaultClient: &fosite.DefaultClient{
			ID:            "claude",
			RedirectURIs:  []string{testRedirect},
			GrantTypes:    []string{"authorization_code", "refresh_token"},
			ResponseTypes: []string{"code"},
			Scopes:        []string{"mcp", "offline_access"},
			Audience:      []string{testResource},
			Public:        true,
		},
		TokenEndpointAuthMethod: "none",
	}
	p, err := NewProvider(testPublicURL, cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	return p, store
}

func s256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func authorizeQuery(mutate func(url.Values)) url.Values {
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {"claude"},
		"redirect_uri":          {testRedirect},
		"scope":                 {"mcp offline_access"},
		"state":                 {"state-0123456789"},
		"code_challenge":        {s256(testVerifier)},
		"code_challenge_method": {"S256"},
	}
	if mutate != nil {
		mutate(q)
	}
	return q
}

// authorize runs /authorize plus an approved consent and returns the code,
// or the fosite error. Note: fosite checks PKCE and the response type in
// NewAuthorizeResponse (the handler stage), not in NewAuthorizeRequest.
func authorize(t *testing.T, p fosite.OAuth2Provider, q url.Values) (string, *fosite.DefaultSession, error) {
	t.Helper()
	ctx := context.Background()
	ar, err := p.NewAuthorizeRequest(ctx, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
	if err != nil {
		return "", nil, err
	}
	for _, s := range ar.GetRequestedScopes() {
		ar.GrantScope(s)
	}
	ar.GrantAudience(testResource)
	sess := &fosite.DefaultSession{Subject: uuid.NewString()}
	resp, err := p.NewAuthorizeResponse(ctx, ar, sess)
	if err != nil {
		return "", nil, err
	}
	return resp.GetCode(), sess, nil
}

// token posts form to /token and returns the access response.
func token(p fosite.OAuth2Provider, form url.Values) (fosite.AccessResponder, error) {
	ctx := context.Background()
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ar, err := p.NewAccessRequest(ctx, r, &fosite.DefaultSession{})
	if err != nil {
		return nil, err
	}
	return p.NewAccessResponse(ctx, ar)
}

func exchange(p fosite.OAuth2Provider, code, verifier string) (fosite.AccessResponder, error) {
	return token(p, url.Values{
		"grant_type": {"authorization_code"}, "client_id": {"claude"}, "code": {code},
		"redirect_uri": {testRedirect}, "code_verifier": {verifier},
	})
}

func refresh(p fosite.OAuth2Provider, rt string) (fosite.AccessResponder, error) {
	return token(p, url.Values{"grant_type": {"refresh_token"}, "client_id": {"claude"}, "refresh_token": {rt}})
}

// introspect reports whether at is a live access token for the MCP resource.
func introspect(p fosite.OAuth2Provider, at string) error {
	_, ar, err := p.IntrospectToken(context.Background(), at, fosite.AccessToken, &fosite.DefaultSession{})
	if err != nil {
		return err
	}
	if !ar.GetGrantedAudience().Has(testResource) {
		return errors.New("audience missing")
	}
	return nil
}

func wantRFC6749(t *testing.T, err error, code string) {
	t.Helper()
	var e *fosite.RFC6749Error
	if !errors.As(err, &e) || e.ErrorField != code {
		t.Fatalf("err = %v, want %s", err, code)
	}
}

func TestNewProvider_RefusesShortSecrets(t *testing.T) {
	// Config already refuses these at startup; the provider refuses them too,
	// so it can never be built with a weak key by another caller.
	short := testConfig()
	short.HMACSecret = []byte(strings.Repeat("s", 31))
	if _, err := NewProvider(testPublicURL, short, storage.NewMemoryStore()); err == nil {
		t.Error("31-byte secret: want an error")
	}
	prev := testConfig()
	prev.HMACSecretPrevious = [][]byte{[]byte(strings.Repeat("p", 31))}
	if _, err := NewProvider(testPublicURL, prev, storage.NewMemoryStore()); err == nil {
		t.Error("31-byte previous secret: want an error")
	}
}

func TestProvider_CodeFlowWithPKCEIssuesOpaqueTokensForTheResource(t *testing.T) {
	p, _ := newTestProvider(t, testConfig())
	code, _, err := authorize(t, p, authorizeQuery(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(code, "ory_ac_") {
		t.Fatalf("code = %q, want an ory_ac_ HMAC code", code)
	}
	resp, err := exchange(p, code, testVerifier)
	if err != nil {
		t.Fatal(err)
	}
	at, rt := resp.GetAccessToken(), resp.GetExtra("refresh_token")
	if !strings.HasPrefix(at, "ory_at_") {
		t.Fatalf("access token = %q", at)
	}
	if s, _ := rt.(string); !strings.HasPrefix(s, "ory_rt_") {
		t.Fatalf("refresh token = %v, want one for offline_access", rt)
	}
	if exp := resp.GetExtra("expires_in"); exp != int64(3600) && exp != int64(3599) {
		t.Fatalf("expires_in = %v, want 1h", exp)
	}
	if err := introspect(p, at); err != nil {
		t.Fatalf("introspect: %v", err)
	}
}

func TestProvider_NoRefreshTokenWithoutOfflineAccess(t *testing.T) {
	p, _ := newTestProvider(t, testConfig())
	code, _, err := authorize(t, p, authorizeQuery(func(q url.Values) { q.Set("scope", "mcp") }))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := exchange(p, code, testVerifier)
	if err != nil {
		t.Fatal(err)
	}
	if rt := resp.GetExtra("refresh_token"); rt != nil {
		t.Fatalf("refresh token issued without offline_access: %v", rt)
	}
}

func TestProvider_RequiresPKCES256(t *testing.T) {
	p, _ := newTestProvider(t, testConfig())
	t.Run("missing challenge", func(t *testing.T) {
		_, _, err := authorize(t, p, authorizeQuery(func(q url.Values) {
			q.Del("code_challenge")
			q.Del("code_challenge_method")
		}))
		wantRFC6749(t, err, "invalid_request")
	})
	t.Run("plain method", func(t *testing.T) {
		_, _, err := authorize(t, p, authorizeQuery(func(q url.Values) {
			q.Set("code_challenge", testVerifier)
			q.Set("code_challenge_method", "plain")
		}))
		wantRFC6749(t, err, "invalid_request")
	})
	t.Run("missing method defaults to plain and is refused", func(t *testing.T) {
		_, _, err := authorize(t, p, authorizeQuery(func(q url.Values) {
			q.Set("code_challenge", testVerifier)
			q.Del("code_challenge_method")
		}))
		wantRFC6749(t, err, "invalid_request")
	})
	t.Run("wrong verifier", func(t *testing.T) {
		code, _, err := authorize(t, p, authorizeQuery(nil))
		if err != nil {
			t.Fatal(err)
		}
		_, err = exchange(p, code, testVerifier+"x")
		wantRFC6749(t, err, "invalid_grant")
	})
}

func TestProvider_RefusesOtherFlows(t *testing.T) {
	p, store := newTestProvider(t, testConfig())
	// A confidential client registered for everything, and a known user, so
	// only the composed handlers (not registration rules or bad credentials)
	// decide what is refused.
	hash, err := bcrypt.GenerateFromPassword([]byte("wide-secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	store.Clients["wide"] = &fosite.DefaultOpenIDConnectClient{
		DefaultClient: &fosite.DefaultClient{
			ID: "wide", Secret: hash, RedirectURIs: []string{testRedirect},
			GrantTypes:    []string{"authorization_code", "refresh_token", "implicit", "client_credentials", "password"},
			ResponseTypes: []string{"code", "token"}, Scopes: []string{"mcp", "offline_access"},
			Audience: []string{testResource},
		},
		TokenEndpointAuthMethod: "client_secret_basic",
	}
	store.Users["peter"] = storage.MemoryUserRelation{Username: "peter", Password: "pw"}

	// Implicit: response_type=token has no handler composed.
	_, _, err = authorize(t, p, authorizeQuery(func(q url.Values) {
		q.Set("client_id", "wide")
		q.Set("response_type", "token")
	}))
	if err == nil {
		t.Error("response_type=token accepted")
	}
	for _, grant := range []url.Values{
		{"grant_type": {"client_credentials"}, "scope": {"mcp"}},
		{"grant_type": {"password"}, "username": {"peter"}, "password": {"pw"}, "scope": {"mcp"}},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/token", strings.NewReader(grant.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetBasicAuth("wide", "wide-secret")
		ar, err := p.NewAccessRequest(context.Background(), r, &fosite.DefaultSession{Subject: uuid.NewString()})
		if err == nil {
			if _, err = p.NewAccessResponse(context.Background(), ar); err == nil {
				t.Errorf("grant %s accepted", grant.Get("grant_type"))
			}
		}
	}
}

func TestProvider_RefusesCustomSchemeRedirects(t *testing.T) {
	// A custom scheme can be claimed by any native app on the device.
	p, store := newTestProvider(t, testConfig())
	store.Clients["claude"].(*fosite.DefaultOpenIDConnectClient).RedirectURIs = []string{"myapp://callback"}
	_, _, err := authorize(t, p, authorizeQuery(func(q url.Values) { q.Set("redirect_uri", "myapp://callback") }))
	if err == nil {
		t.Fatal("custom scheme redirect accepted")
	}
}

func TestProvider_AudienceMustMatchExactly(t *testing.T) {
	// The default strategy treats a sub-path as a match; only the exact MCP
	// resource may be requested.
	p, _ := newTestProvider(t, testConfig())
	_, _, err := authorize(t, p, authorizeQuery(func(q url.Values) { q.Set("audience", testResource+"/admin") }))
	if err == nil {
		t.Fatal("sub-path audience accepted")
	}
	if _, _, err := authorize(t, p, authorizeQuery(func(q url.Values) { q.Set("audience", testResource) })); err != nil {
		t.Fatalf("exact audience refused: %v", err)
	}
}

func TestProvider_ScopesMustMatchExactly(t *testing.T) {
	// The hierarchic strategy would let a client holding "mcp" ask for
	// "mcp.anything".
	p, _ := newTestProvider(t, testConfig())
	_, _, err := authorize(t, p, authorizeQuery(func(q url.Values) { q.Set("scope", "mcp.admin") }))
	wantRFC6749(t, err, "invalid_scope")
}

func TestProvider_CodeLivesFiveMinutes(t *testing.T) {
	p, _ := newTestProvider(t, testConfig())
	before := time.Now().UTC()
	_, sess, err := authorize(t, p, authorizeQuery(nil))
	if err != nil {
		t.Fatal(err)
	}
	exp := sess.GetExpiresAt(fosite.AuthorizeCode)
	if exp.Before(before.Add(5*time.Minute-time.Second)) || exp.After(before.Add(5*time.Minute+time.Second)) {
		t.Fatalf("code expires at %v, want 5 minutes after %v", exp, before)
	}
}

func TestProvider_ReusedCodeIsRefusedAndRevokesItsTokens(t *testing.T) {
	p, _ := newTestProvider(t, testConfig())
	code, _, err := authorize(t, p, authorizeQuery(nil))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := exchange(p, code, testVerifier)
	if err != nil {
		t.Fatal(err)
	}
	_, err = exchange(p, code, testVerifier)
	wantRFC6749(t, err, "invalid_grant")
	if err := introspect(p, resp.GetAccessToken()); err == nil {
		t.Fatal("access token from a replayed code still valid")
	}
}

func TestProvider_RefreshRotatesAndReplayRevokesTheFamily(t *testing.T) {
	p, _ := newTestProvider(t, testConfig())
	code, _, err := authorize(t, p, authorizeQuery(nil))
	if err != nil {
		t.Fatal(err)
	}
	first, err := exchange(p, code, testVerifier)
	if err != nil {
		t.Fatal(err)
	}
	rt1 := first.GetExtra("refresh_token").(string)

	second, err := refresh(p, rt1)
	if err != nil {
		t.Fatal(err)
	}
	rt2 := second.GetExtra("refresh_token").(string)
	if rt2 == rt1 {
		t.Fatal("refresh token not rotated")
	}
	if err := introspect(p, first.GetAccessToken()); err == nil {
		t.Fatal("old access token still valid after rotation")
	}
	if err := introspect(p, second.GetAccessToken()); err != nil {
		t.Fatalf("new access token: %v", err)
	}

	// Replaying the rotated token kills the whole family.
	_, err = refresh(p, rt1)
	wantRFC6749(t, err, "invalid_grant")
	if err := introspect(p, second.GetAccessToken()); err == nil {
		t.Fatal("access token survived a refresh replay")
	}
	if _, err := refresh(p, rt2); err == nil {
		t.Fatal("new refresh token survived a refresh replay")
	}
}

func TestProvider_ExpiredRefreshTokenIsInvalidGrant(t *testing.T) {
	cfg := testConfig()
	cfg.RefreshTokenTTL = time.Second
	p, _ := newTestProvider(t, cfg)
	code, _, err := authorize(t, p, authorizeQuery(nil))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := exchange(p, code, testVerifier)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	_, err = refresh(p, resp.GetExtra("refresh_token").(string))
	wantRFC6749(t, err, "invalid_grant")
}

func TestProvider_PreviousSecretStillVerifies(t *testing.T) {
	old := testConfig()
	p, store := newTestProvider(t, old)
	code, _, err := authorize(t, p, authorizeQuery(nil))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := exchange(p, code, testVerifier)
	if err != nil {
		t.Fatal(err)
	}

	rotated := testConfig()
	rotated.HMACSecret = []byte(strings.Repeat("n", 32))
	rotated.HMACSecretPrevious = [][]byte{old.HMACSecret}
	p2, err := NewProvider(testPublicURL, rotated, store)
	if err != nil {
		t.Fatal(err)
	}
	if err := introspect(p2, resp.GetAccessToken()); err != nil {
		t.Fatalf("token under the previous secret: %v", err)
	}

	// Without the previous secret the same token is dead.
	dropped := rotated
	dropped.HMACSecretPrevious = nil
	p3, err := NewProvider(testPublicURL, dropped, store)
	if err != nil {
		t.Fatal(err)
	}
	if err := introspect(p3, resp.GetAccessToken()); err == nil {
		t.Fatal("token verified after its secret was dropped")
	}
}

func TestProvider_DebugDetailNeverReachesClients(t *testing.T) {
	// fosite v0.49 folds the debug text into error_description when
	// SendDebugMessagesToClients is on; it may carry storage errors.
	p, _ := newTestProvider(t, testConfig())
	const detail = "internal-debug-detail-42"
	rec := httptest.NewRecorder()
	p.WriteAccessError(context.Background(), rec, fosite.NewAccessRequest(&fosite.DefaultSession{}),
		fosite.ErrInvalidGrant.WithDebug(detail))
	if strings.Contains(rec.Body.String(), detail) {
		t.Fatalf("debug detail sent to the client: %s", rec.Body.String())
	}
}

func TestResource(t *testing.T) {
	for _, in := range []string{"https://paca.example.com", "https://paca.example.com/"} {
		if got := Resource(in); got != testResource {
			t.Errorf("Resource(%q) = %q", in, got)
		}
	}
}

func TestProvider_RevokingTheRefreshTokenRevokesTheGrant(t *testing.T) {
	p, _ := newTestProvider(t, testConfig())
	code, _, err := authorize(t, p, authorizeQuery(nil))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := exchange(p, code, testVerifier)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"client_id": {"claude"}, "token": {resp.GetExtra("refresh_token").(string)}}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/revoke", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := p.NewRevocationRequest(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if err := introspect(p, resp.GetAccessToken()); err == nil {
		t.Fatal("access token valid after its refresh token was revoked")
	}
}
