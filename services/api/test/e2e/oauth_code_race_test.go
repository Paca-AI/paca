package e2e_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
)

const (
	e2eOAuthRedirect = "http://127.0.0.1:8765/callback"
	e2eOAuthVerifier = "a-long-enough-code-verifier-0123456789-abcdefghijklmnop"
)

type oauthTokenReply struct {
	status int
	body   map[string]any
	err    error
}

// oauthToken posts form to /oauth/token. Safe to call from goroutines.
func oauthToken(env *e2eEnv, form url.Values) oauthTokenReply {
	req, err := http.NewRequestWithContext(env.ctx, http.MethodPost, env.base+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return oauthTokenReply{err: err}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return oauthTokenReply{err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	r := oauthTokenReply{status: resp.StatusCode}
	r.err = json.NewDecoder(resp.Body).Decode(&r.body)
	return r
}

// Concurrent exchanges of one authorization code (GHSA-q6g7-6rw4-r4ff,
// MED-05), through registration, consent and /oauth/token: at most one gets
// tokens, the others get invalid_grant.
func TestE2EOAuth_ConcurrentCodeExchangeIssuesOneGrant(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	seedTaskMemberUser(t, env, "oauth-race-user", "oauthracepass1")
	client, session := taskMemberLogin(t, env, "oauth-race-user", "oauthracepass1")

	// Dynamic client registration (public client).
	req := mustRequest(env.ctx, t, http.MethodPost, env.base+"/oauth/register", jsonBody(t, map[string]any{
		"client_name": "Race", "redirect_uris": []string{e2eOAuthRedirect},
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"},
	}))
	resp := mustDo(t, env.client, req)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusCreated)
	var reg struct {
		ClientID string `json:"client_id"`
	}
	decodeJSON(t, resp, &reg)

	sum := sha256.Sum256([]byte(e2eOAuthVerifier))
	query := url.Values{
		"response_type": {"code"}, "client_id": {reg.ClientID}, "redirect_uri": {e2eOAuthRedirect},
		"scope": {"mcp offline_access"}, "state": {"state-0123456789"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"resource": {oauthsvc.Resource(e2eOAuthPublicURL)},
	}.Encode()

	newCode := func() string {
		status, e, err := apiCall(env, t, client, session, http.MethodPost, env.base+"/api/v1/oauth/consent",
			map[string]any{"query": query, "approve": true})
		if err != nil || status != http.StatusOK {
			t.Fatalf("consent: status=%d code=%q err=%v", status, e.ErrorCode, err)
		}
		to, _ := assertDataMap(t, e)["redirectTo"].(string)
		u, err := url.Parse(to)
		if err != nil || u.Query().Get("code") == "" {
			t.Fatalf("consent redirect %q: no code (%v)", to, err)
		}
		return u.Query().Get("code")
	}

	// Real requests overlap only sometimes, so several rounds.
	const rounds, racers = 15, 8
	for round := range rounds {
		exchange := url.Values{
			"grant_type": {"authorization_code"}, "client_id": {reg.ClientID}, "code": {newCode()},
			"redirect_uri": {e2eOAuthRedirect}, "code_verifier": {e2eOAuthVerifier},
		}
		fns := make([]func() oauthTokenReply, racers)
		for i := range fns {
			fns[i] = func() oauthTokenReply { return oauthToken(env, exchange) }
		}
		var winners []map[string]any
		for _, r := range fireConcurrently(fns...) {
			switch {
			case r.err != nil:
				t.Fatalf("round %d: %v", round, r.err)
			case r.status == http.StatusOK:
				winners = append(winners, r.body)
			case r.status != http.StatusBadRequest || r.body["error"] != "invalid_grant":
				t.Errorf("round %d: losing exchange got %d %v, want 400 invalid_grant", round, r.status, r.body["error"])
			}
		}
		if len(winners) != 1 {
			t.Fatalf("round %d: %d exchanges of one code got tokens, want 1", round, len(winners))
		}

		// A later replay is refused and revokes what the code issued.
		if r := oauthToken(env, exchange); r.status != http.StatusBadRequest || r.body["error"] != "invalid_grant" {
			t.Fatalf("round %d: replay got %d %v", round, r.status, r.body)
		}
		refresh := oauthToken(env, url.Values{"grant_type": {"refresh_token"}, "client_id": {reg.ClientID},
			"refresh_token": {winners[0]["refresh_token"].(string)}})
		if refresh.status == http.StatusOK {
			t.Fatalf("round %d: the grant survived a code replay", round)
		}
	}
}
