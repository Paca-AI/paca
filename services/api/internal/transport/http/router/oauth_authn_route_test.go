package router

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
	"github.com/ory/fosite/storage"

	"github.com/Paca-AI/api/internal/config"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

const (
	authnPublicURL = "https://paca.example.com"
	authnRedirect  = "https://claude.ai/api/mcp/auth_callback"
	authnVerifier  = "a-long-enough-code-verifier-0123456789-abcdefghijklmnop"
)

type existingUsers struct{ id uuid.UUID }

func (e existingUsers) FindByID(_ context.Context, id uuid.UUID) (*userdom.User, error) {
	if id != e.id {
		return nil, userdom.ErrNotFound
	}
	return &userdom.User{ID: id}, nil
}

// connectorToken runs the code flow through the real fosite provider and
// returns an access token for user, granted scope and the MCP resource.
func connectorToken(t *testing.T, p fosite.OAuth2Provider, store *storage.MemoryStore, user uuid.UUID, scope string) string {
	t.Helper()
	ctx := t.Context()
	sum := sha256.Sum256([]byte(authnVerifier))
	q := url.Values{
		"response_type": {"code"}, "client_id": {"c"}, "redirect_uri": {authnRedirect}, "scope": {scope},
		"state": {"state-0123456789"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	ar, err := p.NewAuthorizeRequest(ctx, httptest.NewRequestWithContext(ctx, http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range ar.GetRequestedScopes() {
		ar.GrantScope(s)
	}
	ar.GrantAudience(oauthsvc.Resource(authnPublicURL))
	resp, err := p.NewAuthorizeResponse(ctx, ar, &fosite.DefaultSession{Subject: user.String()})
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {"c"}, "code": {resp.GetCode()}, "redirect_uri": {authnRedirect}, "code_verifier": {authnVerifier}}
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	acc, err := p.NewAccessRequest(ctx, req, &fosite.DefaultSession{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.NewAccessResponse(ctx, acc)
	if err != nil {
		t.Fatal(err)
	}
	return out.GetAccessToken()
}

// An OAuth access token authenticates as its user and goes through the same
// IAM gates as the user's session, but only reaches what an API key can:
// session-only routes (API key management, the consent API) refuse it.
func TestOAuthAccessTokenReachesIAMGatedRoutesButNotSessionOnlyOnes(t *testing.T) {
	user := uuid.New()
	store := storage.NewMemoryStore()
	store.Clients["c"] = &fosite.DefaultClient{
		ID: "c", RedirectURIs: []string{authnRedirect}, Public: true,
		GrantTypes: []string{"authorization_code"}, ResponseTypes: []string{"code"},
		Scopes: []string{"mcp"}, Audience: []string{oauthsvc.Resource(authnPublicURL)},
	}
	provider, err := oauthsvc.NewProvider(authnPublicURL, config.OAuthConfig{
		Enabled: true, HMACSecret: []byte(strings.Repeat("s", 32)), AccessTokenTTL: time.Hour, RefreshTokenTTL: time.Hour,
	}, store)
	if err != nil {
		t.Fatal(err)
	}
	build := func(grants ...iam.Grant) http.Handler {
		deps := coverageDeps(newTestIAM(&iamUserStore{grants: grants}))
		deps.APIKeyAuth = httpmw.WithOAuth(stubKeyAuth{}, oauthsvc.NewAuthenticator(provider, existingUsers{user}, authnPublicURL))
		return New(deps)
	}
	call := func(h http.Handler, method, path, token string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	good := connectorToken(t, provider, store, user, "mcp")

	// The IAM gate decides, as for a session: no role, 403; a role, past it.
	if got := call(build(), http.MethodPost, "/api/v1/projects", good); got != http.StatusForbidden {
		t.Errorf("no grant: POST /projects = %d, want 403 from the IAM gate", got)
	}
	holder := platformRole(allow([]string{string(iam.ActionProjectsCreate)}, testPlatformRoots...))
	if got := call(build(holder), http.MethodPost, "/api/v1/projects", good); got == http.StatusUnauthorized || got == http.StatusForbidden {
		t.Errorf("with the grant: POST /projects = %d, want past authn and IAM", got)
	}

	// Session-only routes refuse it even for a user who holds every role.
	for _, path := range []string{"/api/v1/users/me/api-keys", "/api/v1/oauth/consent"} {
		if got := call(build(holder), http.MethodGet, path, good); got != http.StatusForbidden {
			t.Errorf("GET %s with an OAuth token = %d, want 403", path, got)
		}
	}

	// Unknown user, wrong scope and garbage are 401.
	for name, tok := range map[string]string{
		"other user":    connectorToken(t, provider, store, uuid.New(), "mcp"),
		"garbage":       "ory_at_nope.nope",
		"not a session": "ory_rt_x.y",
	} {
		if got := call(build(holder), http.MethodPost, "/api/v1/projects", tok); got != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", name, got)
		}
	}
}
