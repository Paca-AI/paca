package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
	apikeydom "github.com/Paca-AI/api/internal/domain/apikey"
)

// stubOAuth accepts exactly one token, as one user.
type stubOAuth struct {
	token string
	id    uuid.UUID
	kind  accountdom.Kind // a user when empty
	calls int
}

func (s *stubOAuth) AuthenticateAccessToken(_ context.Context, tok string) (uuid.UUID, accountdom.Kind, string, error) {
	s.calls++
	if tok != s.token {
		return uuid.Nil, "", "", errors.New("invalid")
	}
	if s.kind == "" {
		return s.id, accountdom.KindUser, "grant-1", nil
	}
	return s.id, s.kind, "grant-1", nil
}

const oauthTok = "ory_at_abc.def"

func oauthReq(t *testing.T, mutate func(*http.Request)) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/p", nil)
	req.Header.Set("Authorization", "Bearer "+oauthTok)
	if mutate != nil {
		mutate(req)
	}
	return req
}

func TestAuthn_OAuth_BearerTokenIsAUserWithTheOAuthMethod(t *testing.T) {
	id := uuid.New()
	a := WithOAuth(&stubAPIKeyAuth{err: apikeydom.ErrNotFound}, &stubOAuth{token: oauthTok, id: id})
	r := chi.NewRouter()
	r.With(Authn(newTestTokenManager(), a)).Get("/p", principalProbe)

	code, got := probe(t, r, oauthReq(t, nil))
	if code != http.StatusOK {
		t.Fatalf("code %d", code)
	}
	if got.AccountID != id.String() || got.Kind != string(accountdom.KindUser) || got.Method != MethodOAuth || got.Actor != id.String() {
		t.Fatalf("principal = %+v", got)
	}
	if got.AgentOK {
		t.Fatal("an OAuth caller must not look like an agent")
	}
}

func TestAuthn_OAuth_AgentTokenIsThatAgent(t *testing.T) {
	id := uuid.New()
	a := WithOAuth(&stubAPIKeyAuth{err: apikeydom.ErrNotFound}, &stubOAuth{token: oauthTok, id: id, kind: accountdom.KindAgent})
	r := chi.NewRouter()
	r.With(Authn(newTestTokenManager(), a)).Get("/p", principalProbe)

	code, got := probe(t, r, oauthReq(t, nil))
	if code != http.StatusOK {
		t.Fatalf("code %d", code)
	}
	if got.Kind != string(accountdom.KindAgent) || got.Method != MethodOAuth || !got.AgentOK || got.GrantID != "grant-1" {
		t.Fatalf("principal = %+v", got)
	}
}

func TestRequireAgentSignIn(t *testing.T) {
	id := uuid.New()
	for name, tc := range map[string]struct {
		p    Principal
		want int
	}{
		"agent signed in":   {Principal{AccountID: id, Kind: accountdom.KindAgent, Method: MethodOAuth}, http.StatusNoContent},
		"agent API key":     {Principal{AccountID: id, Kind: accountdom.KindAgent, Method: MethodAPIKey}, http.StatusForbidden},
		"user via OAuth":    {Principal{AccountID: id, Kind: accountdom.KindUser, Method: MethodOAuth}, http.StatusForbidden},
		"user session":      {Principal{AccountID: id, Kind: accountdom.KindUser, Method: MethodSession}, http.StatusForbidden},
		"not authenticated": {Principal{}, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			h := RequireAgentSignIn()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
			if tc.p.AccountID != uuid.Nil {
				req = req.WithContext(WithPrincipal(req.Context(), tc.p))
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

func TestAuthn_OAuth_RefusedCases(t *testing.T) {
	id := uuid.New()
	configured := func() APIKeyAuthenticator {
		return WithOAuth(&stubAPIKeyAuth{key: &apikeydom.APIKey{ID: uuid.New(), AccountID: id, AccountKind: accountdom.KindUser}}, &stubOAuth{token: oauthTok, id: id})
	}
	tests := []struct {
		name string
		auth APIKeyAuthenticator
		req  func(*http.Request)
	}{
		{"bad token", configured(), func(r *http.Request) { r.Header.Set("Authorization", "Bearer ory_at_wrong.sig") }},
		{"no authenticator configured fails closed", &stubAPIKeyAuth{}, nil},
		{"no authenticator at all", nil, nil},
		{"as an API key header", configured(), func(r *http.Request) {
			r.Header.Del("Authorization")
			r.Header.Set("X-API-Key", oauthTok)
		}},
		{"as an ApiKey scheme", configured(), func(r *http.Request) { r.Header.Set("Authorization", "ApiKey "+oauthTok) }},
		{"as a cookie", configured(), func(r *http.Request) {
			r.Header.Del("Authorization")
			r.AddCookie(&http.Cookie{Name: "access_token", Value: oauthTok})
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := chi.NewRouter()
			if tc.auth == nil {
				r.With(Authn(newTestTokenManager())).Get("/p", okHandler)
			} else {
				r.With(Authn(newTestTokenManager(), tc.auth)).Get("/p", okHandler)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, oauthReq(t, tc.req))
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("code %d, want 401 (%s)", w.Code, w.Body)
			}
		})
	}
}

// Only the ory_at_ prefix reaches the OAuth authenticator: a session JWT and
// an API key never do, so they behave exactly as before.
func TestAuthn_OAuth_OnlyTheAccessTokenPrefixIsRouted(t *testing.T) {
	oa := &stubOAuth{token: oauthTok, id: uuid.New()}
	id := uuid.New()
	a := WithOAuth(&stubAPIKeyAuth{key: &apikeydom.APIKey{ID: uuid.New(), AccountID: id, AccountKind: accountdom.KindUser}}, oa)
	tm := newTestTokenManager()
	jwt, err := tm.IssueAccess(testUserID, "alice", "USER", "fam", false)
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	r.With(Authn(tm, a)).Get("/p", principalProbe)

	for _, hdr := range []struct{ k, v, method string }{
		{"Authorization", "Bearer " + jwt, MethodSession},
		{"X-API-Key", "paca_somekey", MethodAPIKey},
		{"Authorization", "Bearer ory_rt_abc.def", ""},
		{"Authorization", "Bearer ory_ac_abc.def", ""},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/p", nil)
		req.Header.Set(hdr.k, hdr.v)
		code, got := probe(t, r, req)
		if hdr.method == "" {
			if code != http.StatusUnauthorized {
				t.Fatalf("%s: code %d, want 401", hdr.v, code)
			}
			continue
		}
		if code != http.StatusOK || got.Method != hdr.method {
			t.Fatalf("%s: code %d method %q", hdr.k, code, got.Method)
		}
	}
	if oa.calls != 0 {
		t.Fatalf("the OAuth authenticator saw %d non-ory_at_ credentials", oa.calls)
	}
}

func TestRequireJWTAuth_BlocksOAuth(t *testing.T) {
	id := uuid.New()
	a := WithOAuth(&stubAPIKeyAuth{}, &stubOAuth{token: oauthTok, id: id})
	r := chi.NewRouter()
	r.With(Authn(newTestTokenManager(), a), RequireJWTAuth()).Get("/p", okHandler)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, oauthReq(t, nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("code %d, want 403", w.Code)
	}
}

func TestOptionalAuthn_OAuth_BadTokenProceedsUnauthenticated(t *testing.T) {
	a := WithOAuth(&stubAPIKeyAuth{}, &stubOAuth{token: oauthTok, id: uuid.New()})
	r := chi.NewRouter()
	r.With(OptionalAuthn(newTestTokenManager(), a)).Get("/p", func(w http.ResponseWriter, req *http.Request) {
		if _, ok := PrincipalFrom(req); ok {
			http.Error(w, "must be unauthenticated", http.StatusInternalServerError)
		}
	})
	req := oauthReq(t, func(r *http.Request) { r.Header.Set("Authorization", "Bearer ory_at_bad.sig") })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("code %d", w.Code)
	}
}
