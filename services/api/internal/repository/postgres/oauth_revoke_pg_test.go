package postgres

import (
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
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// revokeFx runs real code-flow grants over Postgres for one client.
type revokeFx struct {
	t        *testing.T
	p        fosite.OAuth2Provider
	store    *OAuthStore
	clientID string
	redirect string
}

func newRevokeFx(t *testing.T) (*revokeFx, uuid.UUID) {
	t.Helper()
	db := newIAMPGTestDB(t)
	const redirect = "https://claude.ai/api/mcp/auth_callback"
	client := &oauthdom.Client{
		ID: uuid.NewString(), Name: "Claude", RedirectURIs: []string{redirect},
		GrantTypes:    []string{"authorization_code", "refresh_token"},
		ResponseTypes: []string{"code"}, Scopes: []string{"mcp", "offline_access"},
		TokenEndpointAuthMethod: "none", CreatedAt: time.Now().UTC(),
	}
	if err := NewOAuthClientRepository(db).Create(t.Context(), client); err != nil {
		t.Fatal(err)
	}
	store := NewOAuthStore(db, testAudience)
	p, err := oauthsvc.NewProvider("https://paca.example.com", config.OAuthConfig{
		HMACSecret: []byte(strings.Repeat("s", 32)), AccessTokenTTL: time.Hour, RefreshTokenTTL: 720 * time.Hour,
	}, store)
	if err != nil {
		t.Fatal(err)
	}
	return &revokeFx{t: t, p: p, store: store, clientID: client.ID, redirect: redirect}, newIAMFx(t, db).user(false)
}

// grant authorizes and exchanges a code for account, returning the tokens.
func (fx *revokeFx) grant(account uuid.UUID) (access, refresh string) {
	fx.t.Helper()
	ctx := fx.t.Context()
	verifier := "a-long-enough-code-verifier-0123456789-abcdefghijklmnop"
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type": {"code"}, "client_id": {fx.clientID}, "redirect_uri": {fx.redirect},
		"scope": {"mcp offline_access"}, "state": {"state-0123456789"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}
	ar, err := fx.p.NewAuthorizeRequest(ctx, httptest.NewRequestWithContext(ctx, http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
	if err != nil {
		fx.t.Fatal(err)
	}
	ar.GrantScope("mcp")
	ar.GrantScope("offline_access")
	ar.GrantAudience(testAudience[0])
	resp, err := fx.p.NewAuthorizeResponse(ctx, ar, &fosite.DefaultSession{Subject: account.String()})
	if err != nil {
		fx.t.Fatal(err)
	}
	tr, err := fx.token(url.Values{"grant_type": {"authorization_code"}, "code": {resp.GetCode()},
		"redirect_uri": {fx.redirect}, "code_verifier": {verifier}})
	if err != nil {
		fx.t.Fatal(err)
	}
	return tr.GetAccessToken(), tr.GetExtra("refresh_token").(string)
}

func (fx *revokeFx) token(form url.Values) (fosite.AccessResponder, error) {
	ctx := fx.t.Context()
	form.Set("client_id", fx.clientID)
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req, err := fx.p.NewAccessRequest(ctx, r, &fosite.DefaultSession{})
	if err != nil {
		return nil, err
	}
	return fx.p.NewAccessResponse(ctx, req)
}

func (fx *revokeFx) accessWorks(at string) bool {
	_, _, err := fx.p.IntrospectToken(fx.t.Context(), at, fosite.AccessToken, &fosite.DefaultSession{})
	return err == nil
}

func (fx *revokeFx) refreshWorks(rt string) bool {
	_, err := fx.token(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}})
	return err == nil
}

func TestOAuthRevokePG_EndpointKillsTheWholeGrantWhicheverTokenIsSent(t *testing.T) {
	for _, useRefresh := range []bool{false, true} {
		fx, account := newRevokeFx(t)
		at, rt := fx.grant(account)
		otherAt, otherRt := fx.grant(account) // a second grant must survive
		h := handler.NewOAuthRevokeHandler(fx.p)

		tok := at
		if useRefresh {
			tok = rt
		}
		form := url.Values{"client_id": {fx.clientID}, "token": {tok}}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/revoke", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.Revoke(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("refresh=%v: revoke = %d %s", useRefresh, rec.Code, rec.Body)
		}
		if fx.accessWorks(at) {
			t.Errorf("refresh=%v: the revoked access token still works", useRefresh)
		}
		if fx.refreshWorks(rt) {
			t.Errorf("refresh=%v: the revoked refresh token still works", useRefresh)
		}
		if !fx.accessWorks(otherAt) || !fx.refreshWorks(otherRt) {
			t.Errorf("refresh=%v: revoking one grant killed another", useRefresh)
		}
	}
}

func TestOAuthConnectorsPG_RevokeEndsTheClientsTokensImmediately(t *testing.T) {
	fx, account := newRevokeFx(t)
	at, rt := fx.grant(account)
	if got, err := fx.store.ListConnectors(t.Context(), account); err != nil || len(got) != 1 {
		t.Fatalf("connectors before = %v, %v, want 1", got, err)
	}

	for i := 0; i < 2; i++ {
		if _, err := fx.store.RevokeConnector(t.Context(), account, fx.clientID); err != nil {
			t.Fatal(err)
		}
	}
	if fx.accessWorks(at) {
		t.Error("access token still valid after the connector was revoked")
	}
	if fx.refreshWorks(rt) {
		t.Error("refresh token still valid after the connector was revoked")
	}
	if got, _ := fx.store.ListConnectors(t.Context(), account); len(got) != 0 {
		t.Errorf("connector still listed: %+v", got)
	}
}
