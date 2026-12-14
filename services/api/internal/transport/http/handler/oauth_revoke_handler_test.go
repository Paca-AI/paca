package handler_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// issue runs the code flow for clientID and returns the token response.
func (f *tokenFixture) issue(t *testing.T, clientID string) (access, refresh string) {
	t.Helper()
	form := exchangeForm(f.code(t, clientID, "mcp offline_access"), func(v url.Values) { v.Set("client_id", clientID) })
	var rec *httptest.ResponseRecorder
	if clientID == "conf" {
		rec = f.post(form, "conf", confSecret)
	} else {
		rec = f.post(form)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("token: %d %s", rec.Code, rec.Body)
	}
	b := tokenJSON(t, rec)
	return b["access_token"].(string), b["refresh_token"].(string)
}

func revokePost(h *handler.OAuthRevokeHandler, form url.Values, basic ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/oauth/revoke", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if len(basic) == 2 {
		req.SetBasicAuth(basic[0], basic[1])
	}
	rec := httptest.NewRecorder()
	h.Revoke(rec, req)
	return rec
}

func revokeForm(token, hint string) url.Values {
	f := url.Values{"client_id": {"claude"}, "token": {token}}
	if hint != "" {
		f.Set("token_type_hint", hint)
	}
	return f
}

func TestOAuthRevoke_EitherTokenKillsTheWholeGrant(t *testing.T) {
	for name, pick := range map[string]func(at, rt string) (string, string){
		"access token":  func(at, _ string) (string, string) { return at, "access_token" },
		"refresh token": func(_, rt string) (string, string) { return rt, "refresh_token" },
		"no hint":       func(_, rt string) (string, string) { return rt, "" },
		"wrong hint":    func(at, _ string) (string, string) { return at, "refresh_token" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newTokenFixture(t, time.Hour)
			h := handler.NewOAuthRevokeHandler(f.p)
			at, rt := f.issue(t, "claude")
			tok, hint := pick(at, rt)

			rec := revokePost(h, revokeForm(tok, hint))
			if rec.Code != http.StatusOK {
				t.Fatalf("revoke = %d %s, want 200", rec.Code, rec.Body)
			}
			if _, err := f.introspect(at); err == nil {
				t.Error("access token still valid after revoke")
			}
			wantOAuthError(t, f.post(refreshForm(rt)), http.StatusBadRequest, "invalid_grant")
		})
	}
}

func TestOAuthRevoke_UnknownTokenIs200(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	h := handler.NewOAuthRevokeHandler(f.p)
	for _, tok := range []string{"ory_at_nope.nope", "ory_rt_nope.nope", "garbage", ""} {
		if rec := revokePost(h, revokeForm(tok, "")); rec.Code != http.StatusOK {
			t.Errorf("token %q: %d %s, want 200 (RFC 7009 2.2)", tok, rec.Code, rec.Body)
		}
	}
}

func TestOAuthRevoke_AnotherClientsTokenIsIgnoredAndSurvives(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	h := handler.NewOAuthRevokeHandler(f.p)
	at, rt := f.issue(t, "conf")

	// The public client "claude" tries to revoke the confidential client's tokens.
	for _, tok := range []string{at, rt} {
		rec := revokePost(h, revokeForm(tok, ""))
		// fosite answers 200 (RFC 7009 2.2) so a client learns nothing
		// about tokens that are not its own, but revokes nothing.
		if rec.Code != http.StatusOK {
			t.Fatalf("cross-client revoke = %d %s, want 200", rec.Code, rec.Body)
		}
	}
	if _, err := f.introspect(at); err != nil {
		t.Errorf("the other client's access token was revoked: %v", err)
	}
	if rec := f.post(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}}, "conf", confSecret); rec.Code != http.StatusOK {
		t.Errorf("the other client's refresh token was revoked: %d %s", rec.Code, rec.Body)
	}
}

func TestOAuthRevoke_ConfidentialClientMustAuthenticate(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	h := handler.NewOAuthRevokeHandler(f.p)
	at, _ := f.issue(t, "conf")

	if rec := revokePost(h, url.Values{"client_id": {"conf"}, "token": {at}}); rec.Code != http.StatusUnauthorized {
		t.Errorf("no secret = %d %s, want 401", rec.Code, rec.Body)
	}
	if _, err := f.introspect(at); err != nil {
		t.Fatalf("token revoked without client authentication: %v", err)
	}
	if rec := revokePost(h, url.Values{"token": {at}}, "conf", confSecret); rec.Code != http.StatusOK {
		t.Errorf("with secret = %d %s, want 200", rec.Code, rec.Body)
	}
	if _, err := f.introspect(at); err == nil {
		t.Error("token still valid after an authenticated revoke")
	}
}

func TestOAuthRevoke_ResponseHygiene(t *testing.T) {
	f := newTokenFixture(t, time.Hour)
	h := handler.NewOAuthRevokeHandler(f.p)
	at, _ := f.issue(t, "claude")

	rec := revokePost(h, revokeForm(at, ""))
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	big := revokeForm(strings.Repeat("a", 32<<10), "")
	if rec := revokePost(h, big); rec.Code != http.StatusBadRequest {
		t.Errorf("oversize body = %d, want 400", rec.Code)
	}
}
