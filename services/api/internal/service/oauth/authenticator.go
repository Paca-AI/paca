package oauthsvc

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	userdom "github.com/Paca-AI/api/internal/domain/user"
)

// GrantedByExtra is the session extra of an agent's grant that names the user
// who approved it.
const GrantedByExtra = "granted_by"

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

// AgentFinder is the part of the agent repository the authenticator needs. It
// returns an error for a missing or deleted agent.
type AgentFinder interface {
	FindAgentByID(ctx context.Context, id uuid.UUID) (*agentdom.Agent, error)
}

// Authenticator turns an OAuth access token into the account it acts for. The
// HTTP Authn middleware calls it for ory_at_ bearer tokens.
type Authenticator struct {
	provider fosite.OAuth2Provider
	users    UserFinder
	agents   AgentFinder
	resource string
	tracker  UseTracker
}

// WithAgents lets the authenticator accept tokens of agent grants and returns
// it. Without it they are refused.
func (a *Authenticator) WithAgents(agents AgentFinder) *Authenticator {
	a.agents = agents
	return a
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

// AuthenticateAccessToken returns the account the token was granted for and
// its kind. The token must be a live access token (fosite checks signature,
// store row and expiry, so revocation is immediate), granted for this server's
// MCP resource: with the mcp scope for a user that still exists, or with the
// agent scope for an ACP agent, approved by a user, both still there.
func (a *Authenticator) AuthenticateAccessToken(ctx context.Context, token string) (uuid.UUID, accountdom.Kind, string, error) {
	// fosite's introspection falls back to the refresh token handler whatever
	// the hint says, so check what kind of token it actually was.
	use, ar, err := a.provider.IntrospectToken(ctx, token, fosite.AccessToken, &fosite.DefaultSession{})
	if err != nil || use != fosite.AccessToken || !ar.GetGrantedAudience().Has(a.resource) {
		return uuid.Nil, "", "", ErrInvalidAccessToken
	}
	id, err := uuid.Parse(ar.GetSession().GetSubject())
	if err != nil {
		return uuid.Nil, "", "", ErrInvalidAccessToken
	}
	var kind accountdom.Kind
	switch {
	case ar.GetGrantedScopes().Has(ScopeAgent):
		if !a.agentStillGranted(ctx, id, ar.GetSession()) {
			return uuid.Nil, "", "", ErrInvalidAccessToken
		}
		kind = accountdom.KindAgent
	case ar.GetGrantedScopes().Has(ScopeMCP):
		if _, err := a.users.FindByID(ctx, id); err != nil {
			return uuid.Nil, "", "", ErrInvalidAccessToken
		}
		kind = accountdom.KindUser
	default:
		return uuid.Nil, "", "", ErrInvalidAccessToken
	}
	if a.tracker != nil {
		_ = a.tracker.TouchAccessToken(ctx, ar.GetID()) // best-effort: bookkeeping must not fail auth
	}
	return id, kind, ar.GetID(), nil
}

// agentStillGranted reports whether the agent of a grant, and the user who
// approved it, both still exist. An agent that is no longer run through ACP
// has no use for the grant.
func (a *Authenticator) agentStillGranted(ctx context.Context, agentID uuid.UUID, session fosite.Session) bool {
	s, ok := session.(*fosite.DefaultSession)
	if !ok || a.agents == nil {
		return false
	}
	raw, _ := s.Extra[GrantedByExtra].(string)
	approver, err := uuid.Parse(raw)
	if err != nil {
		return false
	}
	if _, err := a.users.FindByID(ctx, approver); err != nil {
		return false
	}
	agent, err := a.agents.FindAgentByID(ctx, agentID)
	return err == nil && agent.AgentType == agentdom.AgentTypeACP
}
