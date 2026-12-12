package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

type fakeClientReader struct{ clients map[string]*oauthdom.Client }

func (f fakeClientReader) Get(_ context.Context, id string) (*oauthdom.Client, error) {
	if c, ok := f.clients[id]; ok {
		return c, nil
	}
	return nil, oauthdom.ErrClientNotFound
}

func newConsentHandler(t *testing.T) (*handler.OAuthConsentHandler, fosite.OAuth2Provider) {
	t.Helper()
	_, p := newTestOAuthProvider(t)
	clients := fakeClientReader{map[string]*oauthdom.Client{
		"claude": {ID: "claude", Name: "Claude", RedirectURIs: []string{claudeCallback}},
		"local":  {ID: "local", Name: "Local tool", RedirectURIs: []string{"http://127.0.0.1/cb"}},
	}}
	return handler.NewOAuthConsentHandler(p, clients, authzPublicURL), p
}

func session(id uuid.UUID) httpmw.Principal {
	return httpmw.Principal{AccountID: id, Kind: accountdom.KindUser, Method: httpmw.MethodSession}
}

func withPrincipal(r *http.Request, p httpmw.Principal) *http.Request {
	return r.WithContext(httpmw.WithPrincipal(r.Context(), p))
}

func consentGET(h *handler.OAuthConsentHandler, p httpmw.Principal, rawQuery string) *httptest.ResponseRecorder {
	req := withPrincipal(httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/oauth/consent?"+rawQuery, nil), p)
	rec := httptest.NewRecorder()
	h.Show(rec, req)
	return rec
}

func consentPOST(h *handler.OAuthConsentHandler, p httpmw.Principal, contentType, body string) *httptest.ResponseRecorder {
	req := withPrincipal(httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/oauth/consent", strings.NewReader(body)), p)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.Decide(rec, req)
	return rec
}

func decisionBody(rawQuery string, approve bool) string {
	b, _ := json.Marshal(map[string]any{"query": rawQuery, "approve": approve})
	return string(b)
}

func data(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	return env.Data
}

func TestOAuthConsentShow_ReturnsWhatThePageDisplays(t *testing.T) {
	h, _ := newConsentHandler(t)
	rec := consentGET(h, session(uuid.New()), authzQuery(nil).Encode())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	got := data(t, rec)
	if got["clientId"] != "claude" || got["clientName"] != "Claude" || got["redirectHost"] != "claude.ai" || got["loopbackOnly"] != false {
		t.Errorf("data = %v", got)
	}
	if sc, _ := got["scopes"].([]any); len(sc) != 2 || sc[0] != "mcp" || sc[1] != "offline_access" {
		t.Errorf("scopes = %v", got["scopes"])
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

func TestOAuthConsentShow_NamelessClientIsShownByRedirectHost(t *testing.T) {
	_, p := newTestOAuthProvider(t)
	clients := fakeClientReader{map[string]*oauthdom.Client{
		"claude": {ID: "claude", Name: "  ", RedirectURIs: []string{claudeCallback}},
	}}
	h := handler.NewOAuthConsentHandler(p, clients, authzPublicURL)
	rec := consentGET(h, session(uuid.New()), authzQuery(nil).Encode())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if got := data(t, rec); got["clientName"] != "claude.ai" {
		t.Errorf("clientName = %v, want the redirect host", got["clientName"])
	}
}

func TestOAuthConsentShow_FlagsLoopbackRedirects(t *testing.T) {
	h, _ := newConsentHandler(t)
	rec := consentGET(h, session(uuid.New()), authzQuery(func(q url.Values) {
		q.Set("client_id", "local")
		q.Set("redirect_uri", "http://127.0.0.1:5555/cb")
		q.Set("scope", "mcp")
	}).Encode())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if got := data(t, rec); got["loopbackOnly"] != true || got["redirectHost"] != "127.0.0.1:5555" {
		t.Errorf("data = %v", got)
	}
}

// Only a human's web session may consent: agents, service accounts and API-key
// or OAuth callers get 403, and nothing is issued.
func TestOAuthConsent_HumanSessionsOnly(t *testing.T) {
	h, _ := newConsentHandler(t)
	q := authzQuery(nil).Encode()
	id := uuid.New()
	for name, p := range map[string]httpmw.Principal{
		"agent":           {AccountID: id, Kind: accountdom.KindAgent, Method: httpmw.MethodAPIKey},
		"service account": {AccountID: id, Kind: accountdom.KindServiceAccount, Method: httpmw.MethodAPIKey},
		"user API key":    {AccountID: id, Kind: accountdom.KindUser, Method: httpmw.MethodAPIKey},
		"user via oauth":  {AccountID: id, Kind: accountdom.KindUser, Method: "oauth"},
		"agent session":   {AccountID: id, Kind: accountdom.KindAgent, Method: httpmw.MethodSession},
	} {
		t.Run(name, func(t *testing.T) {
			if rec := consentGET(h, p, q); rec.Code != http.StatusForbidden {
				t.Errorf("GET status = %d, want 403", rec.Code)
			}
			rec := consentPOST(h, p, "application/json", decisionBody(q, true))
			if rec.Code != http.StatusForbidden {
				t.Errorf("POST status = %d, want 403", rec.Code)
			}
			if strings.Contains(rec.Body.String(), "code=") {
				t.Errorf("a code was issued: %s", rec.Body)
			}
		})
	}
	// No principal at all (the router's Authn would have answered 401 first).
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/oauth/consent?"+q, nil)
	rec := httptest.NewRecorder()
	h.Show(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("no principal: status = %d, want 403", rec.Code)
	}
}

// The page can never show, nor the API issue, something /oauth/authorize
// would have refused: both re-validate the forwarded query.
func TestOAuthConsent_RevalidatesTamperedQuery(t *testing.T) {
	h, _ := newConsentHandler(t)
	cases := map[string]func(url.Values){
		"no code_challenge": func(q url.Values) { q.Del("code_challenge") },
		"plain method":      func(q url.Values) { q.Set("code_challenge_method", "plain") },
		"wrong resource":    func(q url.Values) { q.Set("resource", "https://evil.example.com/mcp") },
		"no resource":       func(q url.Values) { q.Del("resource") },
		"other redirect":    func(q url.Values) { q.Set("redirect_uri", "https://evil.example.com/cb") },
		"unknown client":    func(q url.Values) { q.Set("client_id", "nobody") },
		"unknown scope":     func(q url.Values) { q.Set("scope", "mcp admin") },
		"implicit":          func(q url.Values) { q.Set("response_type", "token") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			q := authzQuery(mutate).Encode()
			if rec := consentGET(h, session(uuid.New()), q); rec.Code != http.StatusBadRequest {
				t.Errorf("GET status = %d, want 400; %s", rec.Code, rec.Body)
			}
			rec := consentPOST(h, session(uuid.New()), "application/json", decisionBody(q, true))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("POST status = %d, want 400; %s", rec.Code, rec.Body)
			}
			if strings.Contains(rec.Body.String(), "redirectTo") {
				t.Errorf("answered with a redirect: %s", rec.Body)
			}
		})
	}
}

func TestOAuthConsentDecide_ApproveIssuesARedeemableCodeForThatUser(t *testing.T) {
	h, p := newConsentHandler(t)
	user := uuid.New()
	rec := consentPOST(h, session(user), "application/json", decisionBody(authzQuery(nil).Encode(), true))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	to, err := url.Parse(data(t, rec)["redirectTo"].(string))
	if err != nil || !strings.HasPrefix(to.String(), claudeCallback+"?") {
		t.Fatalf("redirectTo = %v (err %v)", to, err)
	}
	if to.Query().Get("state") != "state-0123456789" || to.Query().Get("error") != "" {
		t.Errorf("redirectTo query = %v", to.Query())
	}
	code := to.Query().Get("code")
	if code == "" {
		t.Fatal("no code")
	}

	// Redeem it as /oauth/token will: the grant belongs to this user, for the
	// MCP resource and the requested scopes.
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {"claude"}, "code": {code},
		"redirect_uri": {claudeCallback}, "code_verifier": {authzVerifier}}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ar, err := p.NewAccessRequest(req.Context(), req, &fosite.DefaultSession{})
	if err != nil {
		t.Fatalf("NewAccessRequest: %v", err)
	}
	resp, err := p.NewAccessResponse(req.Context(), ar)
	if err != nil {
		t.Fatalf("NewAccessResponse: %v", err)
	}
	_, tokenAR, err := p.IntrospectToken(req.Context(), resp.GetAccessToken(), fosite.AccessToken, &fosite.DefaultSession{})
	if err != nil {
		t.Fatalf("IntrospectToken: %v", err)
	}
	if got := tokenAR.GetSession().GetSubject(); got != user.String() {
		t.Errorf("subject = %q, want %s", got, user)
	}
	if !tokenAR.GetGrantedAudience().Has(authzResource) || !tokenAR.GetGrantedScopes().Has("mcp") || !tokenAR.GetGrantedScopes().Has("offline_access") {
		t.Errorf("granted audience %v scopes %v", tokenAR.GetGrantedAudience(), tokenAR.GetGrantedScopes())
	}
	if resp.GetExtra("refresh_token") == nil && resp.ToMap()["refresh_token"] == nil {
		t.Error("offline_access was granted but no refresh token was issued")
	}
}

func TestOAuthConsentDecide_DenyReturnsAccessDeniedAndNoCode(t *testing.T) {
	h, _ := newConsentHandler(t)
	rec := consentPOST(h, session(uuid.New()), "application/json", decisionBody(authzQuery(nil).Encode(), false))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	to, _ := url.Parse(data(t, rec)["redirectTo"].(string))
	if !strings.HasPrefix(to.String(), claudeCallback+"?") || to.Query().Get("error") != "access_denied" || to.Query().Get("code") != "" {
		t.Errorf("redirectTo = %v", to)
	}
	if to.Query().Get("state") != "state-0123456789" {
		t.Errorf("state not echoed: %v", to.Query())
	}
}

// CSRF: the POST authenticates by a SameSite=Lax cookie, which a cross-site
// form or fetch cannot send with a JSON content type.
func TestOAuthConsentDecide_RejectsNonJSON(t *testing.T) {
	h, _ := newConsentHandler(t)
	body := decisionBody(authzQuery(nil).Encode(), true)
	for name, ct := range map[string]string{
		"form":       "application/x-www-form-urlencoded",
		"text/plain": "text/plain",
		"multipart":  "multipart/form-data; boundary=x",
		"missing":    "",
	} {
		t.Run(name, func(t *testing.T) {
			rec := consentPOST(h, session(uuid.New()), ct, body)
			if rec.Code != http.StatusUnsupportedMediaType {
				t.Errorf("status = %d, want 415; %s", rec.Code, rec.Body)
			}
			if strings.Contains(rec.Body.String(), "code=") {
				t.Errorf("a code was issued: %s", rec.Body)
			}
		})
	}
	if rec := consentPOST(h, session(uuid.New()), "application/json; charset=utf-8", body); rec.Code != http.StatusOK {
		t.Errorf("json with charset: status = %d, want 200", rec.Code)
	}
}

func TestOAuthConsentDecide_RejectsMalformedBodies(t *testing.T) {
	h, _ := newConsentHandler(t)
	q := authzQuery(nil).Encode()
	for name, body := range map[string]string{
		"not json":         `approve`,
		"approve missing":  `{"query":"` + q + `"}`,
		"approve a string": `{"query":"` + q + `","approve":"true"}`,
		"query missing":    `{"approve":true}`,
		"too large":        `{"query":"` + strings.Repeat("a", 20<<10) + `","approve":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := consentPOST(h, session(uuid.New()), "application/json", body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400; %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestOAuthConsentDecide_AcceptsALeadingQuestionMark(t *testing.T) {
	h, _ := newConsentHandler(t)
	rec := consentPOST(h, session(uuid.New()), "application/json", decisionBody("?"+authzQuery(nil).Encode(), true))
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, body %s", rec.Code, rec.Body)
	}
}
