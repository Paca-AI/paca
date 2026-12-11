package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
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
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

const confSecret = "a-confidential-client-secret"

type tokenFixture struct {
	token   *handler.OAuthTokenHandler
	consent *handler.OAuthConsentHandler
	p       fosite.OAuth2Provider
	user    uuid.UUID
}

// newTokenFixture wires /oauth/token and the consent API over one fosite
// provider and a MemoryStore with a public client ("claude") and a
// confidential client ("conf", client_secret_basic).
func newTokenFixture(t *testing.T, refreshTTL time.Duration) *tokenFixture {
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
	hash, err := bcrypt.GenerateFromPassword([]byte(confSecret), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	store.Clients["conf"] = &fosite.DefaultOpenIDConnectClient{
		DefaultClient: &fosite.DefaultClient{
			ID: "conf", Secret: hash, RedirectURIs: []string{claudeCallback},
			GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
			Scopes: []string{"mcp", "offline_access"}, Audience: []string{authzResource},
		},
		TokenEndpointAuthMethod: "client_secret_basic",
	}
	p, err := oauthsvc.NewProvider(authzPublicURL, config.OAuthConfig{
		Enabled: true, HMACSecret: []byte(strings.Repeat("s", 32)),
		AccessTokenTTL: time.Hour, RefreshTokenTTL: refreshTTL,
	}, store)
	if err != nil {
		t.Fatal(err)
	}
	clients := fakeClientReader{map[string]*oauthdom.Client{
		"claude": {ID: "claude", Name: "Claude", RedirectURIs: []string{claudeCallback}},
		"conf":   {ID: "conf", Name: "Conf", RedirectURIs: []string{claudeCallback}},
	}}
	return &tokenFixture{
		token:   handler.NewOAuthTokenHandler(p, authzPublicURL),
		consent: handler.NewOAuthConsentHandler(p, clients, authzPublicURL),
		p:       p, user: uuid.New(),
	}
}

// code approves consent for clientID and returns the authorization code.
func (f *tokenFixture) code(t *testing.T, clientID, scope string) string {
	t.Helper()
	q := authzQuery(func(q url.Values) {
		q.Set("client_id", clientID)
		q.Set("scope", scope)
	}).Encode()
	rec := consentPOST(f.consent, session(f.user), "application/json", decisionBody(q, true))
	if rec.Code != http.StatusOK {
		t.Fatalf("consent: status %d, %s", rec.Code, rec.Body)
	}
	to, _ := url.Parse(data(t, rec)["redirectTo"].(string))
	code := to.Query().Get("code")
	if code == "" {
		t.Fatalf("consent issued no code: %v", to)
	}
	return code
}

func (f *tokenFixture) post(form url.Values, basic ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if len(basic) == 2 {
		req.SetBasicAuth(basic[0], basic[1])
	}
	rec := httptest.NewRecorder()
	f.token.Token(rec, req)
	return rec
}

func exchangeForm(code string, mutate func(url.Values)) url.Values {
	f := url.Values{
		"grant_type": {"authorization_code"}, "client_id": {"claude"}, "code": {code},
		"redirect_uri": {claudeCallback}, "code_verifier": {authzVerifier},
	}
	if mutate != nil {
		mutate(f)
	}
	return f
}

func refreshForm(rt string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "client_id": {"claude"}, "refresh_token": {rt}}
}

func tokenJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	return m
}

func wantOAuthError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body)
	}
	if got := tokenJSON(t, rec)["error"]; got != code {
		t.Fatalf("error = %v, want %s; body %s", got, code, rec.Body)
	}
}

func (f *tokenFixture) introspect(at string) (fosite.AccessRequester, error) {
	_, ar, err := f.p.IntrospectToken(context.Background(), at, fosite.AccessToken, &fosite.DefaultSession{})
	return ar, err
}

func TestOAuthToken_CodeWithPKCEIssuesTokensForTheResource(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	rec := f.post(exchangeForm(f.code(t, "claude", "mcp offline_access"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if rec.Header().Get("Pragma") != "no-cache" {
		t.Errorf("Pragma = %q, want no-cache", rec.Header().Get("Pragma"))
	}
	b := tokenJSON(t, rec)
	at, _ := b["access_token"].(string)
	rt, _ := b["refresh_token"].(string)
	if !strings.HasPrefix(at, "ory_at_") || !strings.HasPrefix(rt, "ory_rt_") {
		t.Errorf("tokens = %q / %q", at, rt)
	}
	// expires_in counts down from the one-hour lifetime as the clock ticks.
	if exp, _ := b["expires_in"].(float64); !strings.EqualFold(b["token_type"].(string), "bearer") || exp < 3590 || exp > 3600 || b["scope"] != "mcp offline_access" {
		t.Errorf("body = %v", b)
	}
	ar, err := f.introspect(at)
	if err != nil {
		t.Fatalf("introspect: %v", err)
	}
	if !ar.GetGrantedAudience().Has(authzResource) || len(ar.GetGrantedAudience()) != 1 {
		t.Errorf("audience = %v, want only %s", ar.GetGrantedAudience(), authzResource)
	}
	if ar.GetSession().GetSubject() != f.user.String() {
		t.Errorf("subject = %q, want %s", ar.GetSession().GetSubject(), f.user)
	}
}

func TestOAuthToken_NoRefreshTokenWithoutOfflineAccess(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	rec := f.post(exchangeForm(f.code(t, "claude", "mcp"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if _, ok := tokenJSON(t, rec)["refresh_token"]; ok {
		t.Errorf("a refresh token was issued without offline_access: %s", rec.Body)
	}
}

func TestOAuthToken_RefusesWhatDoesNotMatchTheCode(t *testing.T) {
	cases := map[string]func(url.Values){
		"wrong verifier":   func(f url.Values) { f.Set("code_verifier", authzVerifier+"-tampered") },
		"no verifier":      func(f url.Values) { f.Del("code_verifier") },
		"other redirect":   func(f url.Values) { f.Set("redirect_uri", "https://evil.example.com/cb") },
		"no redirect":      func(f url.Values) { f.Del("redirect_uri") },
		"other client":     func(f url.Values) { f.Set("client_id", "conf") },
		"unknown code":     func(f url.Values) { f.Set("code", "ory_ac_nope.nope") },
		"short verifier":   func(f url.Values) { f.Set("code_verifier", "short") },
		"verifier is code": func(f url.Values) { f.Set("code_verifier", f.Get("code")) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newTokenFixture(t, time.Hour)
			rec := f.post(exchangeForm(f.code(t, "claude", "mcp offline_access"), mutate), "conf", confSecret)
			if rec.Code == http.StatusOK {
				t.Fatalf("issued tokens: %s", rec.Body)
			}
			if strings.Contains(rec.Body.String(), "access_token") {
				t.Errorf("body leaks a token: %s", rec.Body)
			}
		})
	}
	// The same table for the public client proper (no Basic auth), asserting
	// the OAuth error code for the PKCE and redirect cases.
	for name, mutate := range map[string]func(url.Values){
		"wrong verifier": cases["wrong verifier"],
		"other redirect": cases["other redirect"],
	} {
		t.Run("public/"+name, func(t *testing.T) {
			f := newTokenFixture(t, time.Hour)
			wantOAuthError(t, f.post(exchangeForm(f.code(t, "claude", "mcp"), mutate)), http.StatusBadRequest, "invalid_grant")
		})
	}
}

func TestOAuthToken_ReusedCodeIsRefusedAndRevokesItsTokens(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	code := f.code(t, "claude", "mcp offline_access")
	first := f.post(exchangeForm(code, nil))
	if first.Code != http.StatusOK {
		t.Fatalf("first exchange: %d %s", first.Code, first.Body)
	}
	wantOAuthError(t, f.post(exchangeForm(code, nil)), http.StatusBadRequest, "invalid_grant")
	if _, err := f.introspect(tokenJSON(t, first)["access_token"].(string)); err == nil {
		t.Error("the access token from a replayed code is still valid")
	}
}

func TestOAuthToken_RefreshRotatesAndReplayRevokesTheGrant(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	first := tokenJSON(t, f.post(exchangeForm(f.code(t, "claude", "mcp offline_access"), nil)))
	rt1 := first["refresh_token"].(string)

	rec := f.post(refreshForm(rt1))
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
	}
	second := tokenJSON(t, rec)
	rt2 := second["refresh_token"].(string)
	if rt2 == rt1 || second["access_token"] == first["access_token"] {
		t.Fatal("tokens were not rotated")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("refresh Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	if _, err := f.introspect(first["access_token"].(string)); err == nil {
		t.Error("the old access token survived rotation")
	}
	ar, err := f.introspect(second["access_token"].(string))
	if err != nil || !ar.GetGrantedAudience().Has(authzResource) {
		t.Fatalf("new access token: %v / %v", err, ar)
	}

	// Replaying the rotated token kills everything issued from it.
	wantOAuthError(t, f.post(refreshForm(rt1)), http.StatusBadRequest, "invalid_grant")
	if _, err := f.introspect(second["access_token"].(string)); err == nil {
		t.Error("the access token survived a refresh replay")
	}
	if rec := f.post(refreshForm(rt2)); rec.Code == http.StatusOK {
		t.Error("the new refresh token survived a refresh replay")
	}
}

func TestOAuthToken_ExpiredRefreshTokenIsInvalidGrant(t *testing.T) {
	f := newTokenFixture(t, time.Second)
	rt := tokenJSON(t, f.post(exchangeForm(f.code(t, "claude", "mcp offline_access"), nil)))["refresh_token"].(string)
	time.Sleep(2 * time.Second)
	wantOAuthError(t, f.post(refreshForm(rt)), http.StatusBadRequest, "invalid_grant")
}

// RFC 8707: a resource that is sent must be this server's MCP endpoint
// (exactly one); an absent one is the granted audience carried over.
func TestOAuthToken_ResourceMustBeTheMCPEndpointWhenSent(t *testing.T) {
	cases := []struct {
		name     string
		resource []string
		ok       bool
	}{
		{"absent", nil, true},
		{"exact", []string{authzResource}, true},
		{"other host", []string{"https://evil.example.com/mcp"}, false},
		{"other path", []string{authzPublicURL + "/api"}, false},
		{"issuer without /mcp", []string{authzPublicURL}, false},
		{"twice", []string{authzResource, authzResource}, false},
		{"empty", []string{""}, false},
	}
	for _, c := range cases {
		for _, grant := range []string{"authorization_code", "refresh_token"} {
			t.Run(grant+"/"+c.name, func(t *testing.T) {
				f := newTokenFixture(t, time.Hour)
				var form url.Values
				if grant == "authorization_code" {
					form = exchangeForm(f.code(t, "claude", "mcp offline_access"), nil)
				} else {
					first := tokenJSON(t, f.post(exchangeForm(f.code(t, "claude", "mcp offline_access"), nil)))
					form = refreshForm(first["refresh_token"].(string))
				}
				form["resource"] = c.resource
				rec := f.post(form)
				if c.ok && rec.Code != http.StatusOK {
					t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
				}
				if !c.ok {
					wantOAuthError(t, rec, http.StatusBadRequest, "invalid_target")
				}
			})
		}
	}
}

// A token request cannot widen the audience: `audience` is fosite's own
// parameter, and the grant stays bound to the MCP resource.
func TestOAuthToken_AudienceParameterCannotWidenTheGrant(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	rec := f.post(exchangeForm(f.code(t, "claude", "mcp"), func(v url.Values) { v.Set("audience", "https://evil.example.com/mcp") }))
	if rec.Code == http.StatusOK {
		ar, err := f.introspect(tokenJSON(t, rec)["access_token"].(string))
		if err != nil || len(ar.GetGrantedAudience()) != 1 || !ar.GetGrantedAudience().Has(authzResource) {
			t.Errorf("audience widened: %v (%v)", ar.GetGrantedAudience(), err)
		}
	}
}

func TestOAuthToken_ClientAuthenticationFollowsTheRegisteredMethod(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	form := func() url.Values {
		return exchangeForm(f.code(t, "conf", "mcp offline_access"), func(v url.Values) { v.Set("client_id", "conf") })
	}
	if rec := f.post(form(), "conf", confSecret); rec.Code != http.StatusOK {
		t.Errorf("right secret: %d %s", rec.Code, rec.Body)
	}
	for name, basic := range map[string][]string{"wrong secret": {"conf", "nope"}, "no secret": nil} {
		rec := f.post(form(), basic...)
		wantOAuthError(t, rec, http.StatusUnauthorized, "invalid_client")
		if strings.Contains(rec.Body.String(), "access_token") {
			t.Errorf("%s: leaked a token", name)
		}
	}
	// A public client authenticates by PKCE, not a secret, and cannot use
	// another client's id to skip the secret.
	other := exchangeForm(f.code(t, "claude", "mcp"), func(v url.Values) { v.Set("client_id", "conf") })
	if rec := f.post(other); rec.Code == http.StatusOK {
		t.Errorf("a confidential client id was accepted without its secret: %s", rec.Body)
	}
}

func TestOAuthToken_OnlyTheCodeAndRefreshGrants(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	for _, grant := range []string{"client_credentials", "password", "implicit", "urn:ietf:params:oauth:grant-type:device_code", ""} {
		rec := f.post(url.Values{"grant_type": {grant}, "client_id": {"claude"}, "scope": {"mcp"}, "username": {"u"}, "password": {"p"}})
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusUnauthorized {
			t.Errorf("grant %q: status %d, body %s", grant, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "access_token") {
			t.Errorf("grant %q issued a token", grant)
		}
	}
}

func TestOAuthToken_ErrorsAreNoStoreJSONWithoutInternalDetail(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	rec := f.post(exchangeForm("ory_ac_nope.nope", nil))
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	if strings.Contains(rec.Body.String(), "debug") {
		t.Errorf("debug detail reached the client: %s", rec.Body)
	}
}

// A valid exchange padded past the cap is refused, not served: the body is
// bounded before fosite parses it.
func TestOAuthToken_RefusesAnOversizedBody(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	form := exchangeForm(f.code(t, "claude", "mcp"), func(v url.Values) { v.Set("padding", strings.Repeat("a", 64<<10)) })
	rec := f.post(form)
	if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "access_token") {
		t.Errorf("an oversized request was served: %d %.200s", rec.Code, rec.Body)
	}
}

// No code, verifier or token may reach the logs, on success or failure.
func TestOAuthToken_NeverLogsSecrets(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	f := newTokenFixture(t, time.Hour)
	code := f.code(t, "claude", "mcp offline_access")
	secrets := []string{code, authzVerifier}
	ok := f.post(exchangeForm(code, nil))
	body := tokenJSON(t, ok)
	secrets = append(secrets, body["access_token"].(string), body["refresh_token"].(string))
	f.post(exchangeForm(code, nil))                                                                                                                       // replayed code
	f.post(exchangeForm(f.code(t, "claude", "mcp"), func(v url.Values) { v.Set("code_verifier", "wrong-verifier-wrong-verifier-wrong-verifier-wrong") })) // bad verifier
	f.post(refreshForm(body["refresh_token"].(string)))
	f.post(refreshForm(body["refresh_token"].(string))) // replayed refresh token
	f.post(url.Values{"grant_type": {"authorization_code"}, "client_id": {"conf"}, "code": {"x"}}, "conf", "wrong-secret-value")
	secrets = append(secrets, "wrong-secret-value")

	logs := buf.String()
	for _, s := range secrets {
		if strings.Contains(logs, s) {
			t.Errorf("logs contain %.12s...: %s", s, logs)
		}
	}
}
