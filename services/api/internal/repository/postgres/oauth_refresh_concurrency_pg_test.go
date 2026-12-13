package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	"github.com/Paca-AI/api/internal/config"
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
)

// refreshGate holds every refresh in BeginTX until `want` of them are there.
// fosite reads the refresh token before it opens the transaction that
// rotates it, so by the time the gate opens every request has seen the token
// as active: the overlap a real concurrent submission has, made deterministic.
type refreshGate struct {
	*OAuthStore
	want    int32
	arrived atomic.Int32
	off     atomic.Bool
}

func (g *refreshGate) BeginTX(ctx context.Context) (context.Context, error) {
	if !g.off.Load() {
		g.arrived.Add(1)
		deadline := time.Now().Add(10 * time.Second)
		for g.arrived.Load() < g.want && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
	}
	return g.OAuthStore.BeginTX(ctx)
}

// N5 (pikann, 2026-12-10): identical refresh tokens submitted concurrently.
// Of N overlapping requests exactly one rotates the token; the others get
// fosite's retryable invalid_request (a serialization failure), not a family
// revocation, so the winner's new tokens, and the grant, survive.
func TestOAuthFlowPG_ConcurrentIdenticalRefreshTokensRotateOnce(t *testing.T) {
	db := newIAMPGTestDB(t)
	ctx := context.Background()
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	const racers = 6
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
	gate := &refreshGate{OAuthStore: NewOAuthStore(db, testAudience), want: racers}
	p, err := oauthsvc.NewProvider("https://paca.example.com", config.OAuthConfig{
		HMACSecret: []byte(strings.Repeat("s", 32)), AccessTokenTTL: time.Hour, RefreshTokenTTL: 720 * time.Hour,
	}, gate)
	if err != nil {
		t.Fatal(err)
	}

	tokenReq := func(form url.Values) (fosite.AccessResponder, error) {
		form.Set("client_id", client.ID)
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req, err := p.NewAccessRequest(ctx, r, &fosite.DefaultSession{})
		if err != nil {
			return nil, err
		}
		return p.NewAccessResponse(ctx, req)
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
	ar.GrantAudience(testAudience[0])
	aresp, err := p.NewAuthorizeResponse(ctx, ar, &fosite.DefaultSession{Subject: account.String()})
	if err != nil {
		t.Fatal(err)
	}
	first, err := tokenReq(url.Values{"grant_type": {"authorization_code"}, "code": {aresp.GetCode()},
		"redirect_uri": {redirect}, "code_verifier": {verifier}})
	if err != nil {
		t.Fatal(err)
	}
	rt1 := first.GetExtra("refresh_token").(string)

	// Now race `racers` identical refreshes of rt1.
	gate.off.Store(false)
	results := make([]struct {
		resp fosite.AccessResponder
		err  error
	}, racers)
	var wg sync.WaitGroup
	for i := range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i].resp, results[i].err = tokenReq(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt1}})
		}()
	}
	wg.Wait()
	gate.off.Store(true)

	var winner fosite.AccessResponder
	wins := 0
	for i, r := range results {
		if r.err == nil {
			wins++
			winner = r.resp
			continue
		}
		if got := fosite.ErrorToRFC6749Error(r.err).ErrorField; got != "invalid_request" {
			t.Errorf("racer %d: error %q, want the retryable invalid_request (a revocation would be invalid_grant)", i, got)
		}
	}
	if wins != 1 {
		t.Fatalf("%d racers rotated the token, want exactly 1", wins)
	}

	// Nothing was revoked: the winner's access token is live and its new
	// refresh token rotates once more.
	if _, _, err := p.IntrospectToken(ctx, winner.GetAccessToken(), fosite.AccessToken, &fosite.DefaultSession{}); err != nil {
		t.Fatalf("the winner's access token was revoked: %v", err)
	}
	if _, err := tokenReq(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {winner.GetExtra("refresh_token").(string)}}); err != nil {
		t.Fatalf("the winner's new refresh token does not work: %v", err)
	}
	// One family, not several: a racer never minted a second chain.
	var live int
	if err := db.GetContext(ctx, &live, `SELECT count(*) FROM oauth_tokens WHERE kind = 'refresh_token' AND active`); err != nil {
		t.Fatal(err)
	}
	if live != 1 {
		t.Errorf("%d active refresh tokens, want 1", live)
	}
}
