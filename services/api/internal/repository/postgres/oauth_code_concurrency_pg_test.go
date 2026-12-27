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
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	"github.com/Paca-AI/api/internal/config"
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// codeGate holds every code exchange until `want` of them have passed fosite's
// checks: first once they have read the PKCE request (which the winner would
// delete), then in BeginTX (before the winner consumes the code).
type codeGate struct {
	*OAuthStore
	want       int32
	pkce, open atomic.Int32
}

func (g *codeGate) wait(arrived *atomic.Int32) {
	arrived.Add(1)
	deadline := time.Now().Add(10 * time.Second)
	for arrived.Load() < g.want && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
}

func (g *codeGate) GetPKCERequestSession(ctx context.Context, signature string, session fosite.Session) (fosite.Requester, error) {
	req, err := g.OAuthStore.GetPKCERequestSession(ctx, signature, session)
	g.wait(&g.pkce)
	return req, err
}

func (g *codeGate) BeginTX(ctx context.Context) (context.Context, error) {
	g.wait(&g.open)
	return g.OAuthStore.BeginTX(ctx)
}

// GHSA-q6g7-6rw4-r4ff, MED-05: identical code exchanges that have all passed
// every check before any consumes the code. One gets tokens; the others get
// invalid_grant, and as for any code replay the winner's tokens are revoked.
func TestOAuthTokenHTTPPG_ConcurrentCodeExchangeIssuesOneGrant(t *testing.T) {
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
	gate := &codeGate{OAuthStore: NewOAuthStore(db, []string{oauthsvc.Resource(issuer)}), want: racers}
	p, err := oauthsvc.NewProvider(issuer, config.OAuthConfig{
		HMACSecret: []byte(strings.Repeat("s", 32)), AccessTokenTTL: time.Hour, RefreshTokenTTL: 720 * time.Hour,
	}, gate)
	if err != nil {
		t.Fatal(err)
	}
	h := handler.NewOAuthTokenHandler(p, issuer)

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
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {client.ID}, "code": {aresp.GetCode()},
		"redirect_uri": {redirect}, "code_verifier": {verifier}}.Encode()

	statuses := make([]int, racers)
	bodies := make([]map[string]any, racers)
	var wg sync.WaitGroup
	for i := range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/token", strings.NewReader(form))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			h.Token(rec, req)
			statuses[i] = rec.Code
			if err := json.Unmarshal(rec.Body.Bytes(), &bodies[i]); err != nil {
				t.Errorf("body %q: %v", rec.Body, err)
			}
		}()
	}
	wg.Wait()

	wins := 0
	for i, st := range statuses {
		if st == http.StatusOK {
			wins++
			continue
		}
		if st != http.StatusBadRequest || bodies[i]["error"] != "invalid_grant" {
			t.Errorf("racer %d: %d %v, want 400 invalid_grant", i, st, bodies[i])
		}
	}
	if wins != 1 {
		t.Fatalf("%d exchanges of one code got tokens, want 1", wins)
	}
	var left int
	if err := db.GetContext(ctx, &left, `SELECT count(*) FROM oauth_tokens WHERE kind IN ('access_token', 'refresh_token')`); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("%d tokens of a replayed code survive, want 0", left)
	}
}
