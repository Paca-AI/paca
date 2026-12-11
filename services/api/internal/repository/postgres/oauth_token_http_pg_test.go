package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	"github.com/Paca-AI/api/internal/config"
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// N5 (pikann, 2026-12-10) through POST /oauth/token itself: identical
// refresh tokens submitted at once get one 200 and otherwise a retryable 400
// invalid_request; the grant is not revoked, and the winner's new refresh
// token still works. A refresh retried after the first finished is a replay.
func TestOAuthTokenHTTPPG_ConcurrentIdenticalRefreshTokens(t *testing.T) {
	db := newIAMPGTestDB(t)
	ctx := context.Background()
	const (
		redirect = "https://claude.ai/api/mcp/auth_callback"
		issuer   = "https://paca.example.com"
		racers   = 6
	)
	client := &oauthdom.Client{
		ID: uuid.NewString(), Name: "Claude", RedirectURIs: []string{redirect},
		GrantTypes:    []string{"authorization_code", "refresh_token"},
		ResponseTypes: []string{"code"}, Scopes: []string{"mcp", "offline_access"},
		TokenEndpointAuthMethod: "none", CreatedAt: time.Now().UTC(),
	}
	if err := NewOAuthClientRepository(db).Create(ctx, client); err != nil {
		t.Fatal(err)
	}
	account := newIAMFx(t, db).user(false)
	gate := &refreshGate{OAuthStore: NewOAuthStore(db, []string{oauthsvc.Resource(issuer)}), want: racers}
	p, err := oauthsvc.NewProvider(issuer, config.OAuthConfig{
		HMACSecret: []byte(strings.Repeat("s", 32)), AccessTokenTTL: time.Hour, RefreshTokenTTL: 720 * time.Hour,
	}, gate)
	if err != nil {
		t.Fatal(err)
	}
	h := handler.NewOAuthTokenHandler(p, issuer)
	post := func(form url.Values) (int, map[string]any) {
		form.Set("client_id", client.ID)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.Token(rec, req)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Errorf("body %q: %v", rec.Body, err)
		}
		return rec.Code, body
	}

	// Initial tokens through the code flow (the gate is off for it).
	gate.off.Store(true)
	verifier := "a-long-enough-code-verifier-0123456789-abcdefghijklmnop"
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type": {"code"}, "client_id": {client.ID}, "redirect_uri": {redirect},
		"scope": {"mcp offline_access"}, "state": {"state-0123456789"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}
	ar, err := p.NewAuthorizeRequest(ctx, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
	if err != nil {
		t.Fatal(err)
	}
	ar.GrantScope("mcp")
	ar.GrantScope("offline_access")
	ar.GrantAudience(oauthsvc.Resource(issuer))
	aresp, err := p.NewAuthorizeResponse(ctx, ar, &fosite.DefaultSession{Subject: account.String()})
	if err != nil {
		t.Fatal(err)
	}
	status, first := post(url.Values{"grant_type": {"authorization_code"}, "code": {aresp.GetCode()},
		"redirect_uri": {redirect}, "code_verifier": {verifier}})
	if status != http.StatusOK {
		t.Fatalf("code exchange: %d %v", status, first)
	}
	rt1 := first["refresh_token"].(string)

	gate.off.Store(false)
	statuses := make([]int, racers)
	bodies := make([]map[string]any, racers)
	var wg sync.WaitGroup
	for i := range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i], bodies[i] = post(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt1}})
		}()
	}
	wg.Wait()
	gate.off.Store(true)

	var winner map[string]any
	wins := 0
	for i, st := range statuses {
		if st == http.StatusOK {
			wins++
			winner = bodies[i]
			continue
		}
		if st != http.StatusBadRequest || bodies[i]["error"] != "invalid_request" {
			t.Errorf("racer %d: %d %v, want 400 invalid_request (a revocation is invalid_grant)", i, st, bodies[i])
		}
		if _, leaked := bodies[i]["access_token"]; leaked {
			t.Errorf("racer %d: a losing request got a token", i)
		}
	}
	if wins != 1 {
		t.Fatalf("%d requests rotated the token, want exactly 1", wins)
	}

	// The grant survived: the winner's tokens work and rotate once more.
	if _, _, err := p.IntrospectToken(ctx, winner["access_token"].(string), fosite.AccessToken, &fosite.DefaultSession{}); err != nil {
		t.Fatalf("the winner's access token was revoked: %v", err)
	}
	rt2 := winner["refresh_token"].(string)
	if st, b := post(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt2}}); st != http.StatusOK {
		t.Fatalf("the winner's new refresh token: %d %v", st, b)
	}

	// Q8: a duplicate arriving after the winner finished is a replay and
	// revokes the grant (fosite has no grace window).
	if st, b := post(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt1}}); st != http.StatusBadRequest || b["error"] != "invalid_grant" {
		t.Errorf("late duplicate: %d %v, want 400 invalid_grant", st, b)
	}
	if st, _ := post(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt2}}); st == http.StatusOK {
		t.Error("the grant survived a replay of a rotated refresh token")
	}
}
