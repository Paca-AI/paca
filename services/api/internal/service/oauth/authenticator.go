package oauthsvc

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	userdom "github.com/Paca-AI/api/internal/domain/user"
)

// ErrInvalidAccessToken is the one error AuthenticateAccessToken returns for
// every refusal (unknown, expired, revoked, wrong audience or scope, deleted
// user). Callers learn nothing more, and it never carries the token.
var ErrInvalidAccessToken = errors.New("oauth: invalid access token")

// UserFinder is the part of the user repository the authenticator needs. It
// returns userdom.ErrNotFound for a missing or deleted user.
type UserFinder interface {
	FindByID(ctx context.Context, id uuid.UUID) (*userdom.User, error)
}

// UseTracker records that an access token was just used. The authenticator
// calls it best-effort: an error never fails authentication.
type UseTracker interface {
	TouchAccessToken(ctx context.Context, requestID string) error
}

// Authenticator turns an OAuth access token into the user it acts for. The
// HTTP Authn middleware calls it for ory_at_ bearer tokens.
type Authenticator struct {
	provider fosite.OAuth2Provider
	users    UserFinder
	resource string
	tracker  UseTracker
}

// NewAuthenticator returns an Authenticator for tokens issued for
// Resource(publicURL).
func NewAuthenticator(provider fosite.OAuth2Provider, users UserFinder, publicURL string) *Authenticator {
	return &Authenticator{provider: provider, users: users, resource: Resource(publicURL)}
}

// WithUseTracker makes the authenticator record each accepted token's use
// (oauth_tokens.last_used_at) and returns it.
func (a *Authenticator) WithUseTracker(t UseTracker) *Authenticator {
	a.tracker = t
	return a
}

// AuthenticateAccessToken returns the id of the user the token was granted
// to. The token must be a live access token (fosite checks signature, store
// row and expiry, so revocation is immediate), granted for this server's MCP
// resource and the mcp scope, for a user that still exists.
func (a *Authenticator) AuthenticateAccessToken(ctx context.Context, token string) (uuid.UUID, error) {
	// fosite's introspection falls back to the refresh token handler whatever
	// the hint says, so check what kind of token it actually was.
	use, ar, err := a.provider.IntrospectToken(ctx, token, fosite.AccessToken, &fosite.DefaultSession{})
	if err != nil || use != fosite.AccessToken {
		return uuid.Nil, ErrInvalidAccessToken
	}
	if !ar.GetGrantedAudience().Has(a.resource) || !ar.GetGrantedScopes().Has(ScopeMCP) {
		return uuid.Nil, ErrInvalidAccessToken
	}
	id, err := uuid.Parse(ar.GetSession().GetSubject())
	if err != nil {
		return uuid.Nil, ErrInvalidAccessToken
	}
	if _, err := a.users.FindByID(ctx, id); err != nil {
		return uuid.Nil, ErrInvalidAccessToken
	}
	if a.tracker != nil {
		_ = a.tracker.TouchAccessToken(ctx, ar.GetID()) // best-effort: bookkeeping must not fail auth
	}
	return id, nil
}
