package oauthdom

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Connector is one live grant of a user to a registered client, as the user
// sees it in their connector list.
type Connector struct {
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
// scoped to the account, so one user can never see or end another's grant.
type ConnectorStore interface {
	// ListConnectors returns the account's grants that still hold a live
	// (active, unexpired) access or refresh token, newest first.
	ListConnectors(ctx context.Context, account uuid.UUID) ([]Connector, error)
	// RevokeConnector deletes every token row of (account, client). It is
	// idempotent: no rows is not an error.
	RevokeConnector(ctx context.Context, account uuid.UUID, clientID string) error
}
