package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	"github.com/Paca-AI/api/internal/config"
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
)

// The composed fosite provider over the Postgres store: the code flow, a
// refresh, a replay, then a scan of every stored byte for the tokens.
func TestOAuthFlowPG_TokensNeverReachTheTableAndReplayRevokesTheFamily(t *testing.T) {
	db := newIAMPGTestDB(t)
	ctx := context.Background()
	const redirect = "https://claude.ai/api/mcp/auth_callback"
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

	p, err := oauthsvc.NewProvider("https://paca.example.com", config.OAuthConfig{
		HMACSecret: []byte(strings.Repeat("s", 32)), AccessTokenTTL: time.Hour, RefreshTokenTTL: 720 * time.Hour,
	}, NewOAuthStore(db, testAudience))
	if err != nil {
		t.Fatal(err)
	}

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
	code := aresp.GetCode()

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
	first, err := tokenReq(url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {redirect}, "code_verifier": {verifier}})
	if err != nil {
		t.Fatal(err)
	}
	rt1 := first.GetExtra("refresh_token").(string)
	second, err := tokenReq(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt1}})
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	rt2 := second.GetExtra("refresh_token").(string)

	// No token, and no token's random key half, is anywhere in the table.
	var dump string
	if err := db.GetContext(ctx, &dump, `SELECT COALESCE(string_agg(t::text, E'\n'), '') FROM oauth_tokens t`); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{code, verifier, first.GetAccessToken(), rt1, second.GetAccessToken(), rt2} {
		key, _, _ := strings.Cut(tok, ".")
		if strings.Contains(dump, tok) || (key != tok && strings.Contains(dump, key)) {
			t.Fatalf("a raw token or its key is stored: %.12s…", tok)
		}
	}

	introspect := func(at string) error {
		_, _, err := p.IntrospectToken(ctx, at, fosite.AccessToken, &fosite.DefaultSession{})
		return err
	}
	if err := introspect(second.GetAccessToken()); err != nil {
		t.Fatalf("live access token: %v", err)
	}
	// Replaying the rotated refresh token revokes the whole family.
	if _, err := tokenReq(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt1}}); err == nil {
		t.Fatal("replayed refresh token accepted")
	}
	if err := introspect(second.GetAccessToken()); err == nil {
		t.Fatal("access token survived a refresh replay")
	}
	if _, err := tokenReq(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt2}}); err == nil {
		t.Fatal("new refresh token survived a refresh replay")
	}
}
