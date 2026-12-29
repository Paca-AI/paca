// Package oauthsvc is the OAuth 2.1 authorization server for remote MCP
// (#906), built on ory/fosite v0.49.0.
package oauthsvc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ory/fosite"
	"github.com/ory/fosite/compose"
	"github.com/ory/fosite/handler/oauth2"
	"github.com/ory/fosite/handler/pkce"

	"github.com/Paca-AI/api/internal/config"
	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
)

// Scopes, as oauthdom declares them.
const (
	ScopeMCP           = oauthdom.ScopeMCP
	ScopeOfflineAccess = oauthdom.ScopeOfflineAccess
	ScopeAgent         = oauthdom.ScopeAgent
)

// authorizeCodeTTL is how long an authorization code may wait for /token.
// fosite's default is 15 minutes; agreed on #906: 5.
const authorizeCodeTTL = 5 * time.Minute

// minSecretLen is the shortest HMAC secret fosite signs with
// (token/hmac/hmacsha.go, minimumSecretLength).
const minSecretLen = 32

// Storage is what the composed handlers need: clients, the code flow,
// refresh and revocation, and PKCE. postgres.OAuthStore implements it (and
// fosite's storage.Transactional, which the refresh handler uses).
type Storage interface {
	fosite.ClientManager
	oauth2.CoreStorage
	oauth2.TokenRevocationStorage
	pkce.PKCERequestStorage
}

// Resource is the protected resource every token is issued for, and the
// only audience a client may be granted.
func Resource(publicURL string) string { return strings.TrimRight(publicURL, "/") + "/mcp" }

// NewProvider composes the fosite provider: authorization code with PKCE
// S256, refresh tokens with rotation, revocation, and introspection (for the
// API's own Authn). Implicit, client credentials, password, OpenID Connect
// and PAR are deliberately not composed.
func NewProvider(publicURL string, cfg config.OAuthConfig, store Storage) (fosite.OAuth2Provider, error) {
	// Config refuses short secrets at startup; refuse here too so no caller
	// can build a provider around a weak key. Never echo the secret.
	if len(cfg.HMACSecret) < minSecretLen {
		return nil, fmt.Errorf("oauth: HMAC secret must be at least %d bytes", minSecretLen)
	}
	for _, s := range cfg.HMACSecretPrevious {
		if len(s) < minSecretLen {
			return nil, fmt.Errorf("oauth: previous HMAC secrets must be at least %d bytes", minSecretLen)
		}
	}
	issuer := strings.TrimRight(publicURL, "/")
	fc := &fosite.Config{
		AccessTokenLifespan:   cfg.AccessTokenTTL,
		RefreshTokenLifespan:  cfg.RefreshTokenTTL,
		AuthorizeCodeLifespan: authorizeCodeTTL,
		GlobalSecret:          cfg.HMACSecret,
		RotatedGlobalSecrets:  cfg.HMACSecretPrevious,
		// OAuth 2.1: PKCE for every client, S256 only.
		EnforcePKCE:                    true,
		EnablePKCEPlainChallengeMethod: false,
		// A refresh token only when offline_access is granted.
		RefreshTokenScopes:       []string{ScopeOfflineAccess},
		ScopeStrategy:            fosite.ExactScopeStrategy,
		AudienceMatchingStrategy: fosite.ExactAudienceMatchingStrategy,
		// https, or http on loopback only; no custom schemes.
		RedirectSecureChecker:      fosite.IsRedirectURISecureStrict,
		SendDebugMessagesToClients: false,
		TokenURL:                   issuer + "/oauth/token",
	}
	return &provider{
		OAuth2Provider: compose.Compose(fc, store, compose.NewOAuth2HMACStrategy(fc),
			compose.OAuth2AuthorizeExplicitFactory,
			compose.OAuth2RefreshTokenGrantFactory,
			compose.OAuth2PKCEFactory,
			compose.OAuth2TokenRevocationFactory,
			compose.OAuth2TokenIntrospectionFactory,
		),
		store: store,
	}, nil
}

// provider is fosite's provider with one gap closed: an authorization code
// exchanged twice at the same time.
type provider struct {
	fosite.OAuth2Provider
	store Storage
}

// NewAccessResponse treats an exchange that lost the race for its code like a
// later replay (RFC 6749 4.1.2): invalid_grant, and the tokens issued from the
// code are revoked. fosite does that itself only when it reads the code as
// already used; losing at the consume step it reports as server_error. The
// loser's transaction is rolled back by then, and the winner's is committed.
func (p *provider) NewAccessResponse(ctx context.Context, ar fosite.AccessRequester) (fosite.AccessResponder, error) {
	resp, err := p.OAuth2Provider.NewAccessResponse(ctx, ar)
	if !errors.Is(err, fosite.ErrInvalidatedAuthorizeCode) {
		return resp, err
	}
	// A client that hangs up must not skip the revocation.
	ctx = context.WithoutCancel(ctx)
	if revErr := errors.Join(
		p.store.RevokeAccessToken(ctx, ar.GetID()),
		p.store.RevokeRefreshToken(ctx, ar.GetID()),
	); revErr != nil {
		return nil, fosite.ErrServerError.WithWrap(revErr)
	}
	return nil, fosite.ErrInvalidGrant.WithHint("The authorization code has already been used.")
}
