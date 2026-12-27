package oauthdom

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Connector is one live grant a user gave a registered client, for their own
// account or for an agent, as the user sees it in their connector list.
type Connector struct {
	// AgentID and AgentName are set when the grant acts as an agent.
	AgentID      *uuid.UUID
	AgentName    string
	ClientID     string
	ClientName   string
	RedirectURIs []string
	Scopes       []string
	// CreatedAt is when the oldest live token of the grant was issued.
	CreatedAt time.Time
	// LastUsedAt is nil until a token of the grant is recorded as used.
	LastUsedAt *time.Time
}

// ConnectorStore lists and revokes a user's connectors. Every method is
// scoped to the user, so one user can never see or end another's grant.
type ConnectorStore interface {
	// ListConnectors returns the grants the user holds or approved that still
	// have a live (active, unexpired) access or refresh token, newest first.
	ListConnectors(ctx context.Context, account uuid.UUID) ([]Connector, error)
	// RevokeConnector deletes every token row of the client the user holds or
	// approved, and returns the agents that lost a grant. It is idempotent: no
	// rows is not an error.
	RevokeConnector(ctx context.Context, account uuid.UUID, clientID string) ([]uuid.UUID, error)
}
