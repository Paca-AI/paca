package postgres

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"

	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
)

var _ oauthdom.ClientRepository = (*OAuthClientRepository)(nil)

// OAuthClientRepository stores OAuth clients registered through DCR.
type OAuthClientRepository struct {
	db *sqlx.DB
}

// NewOAuthClientRepository returns an OAuthClientRepository backed by db.
func NewOAuthClientRepository(db *sqlx.DB) *OAuthClientRepository {
	return &OAuthClientRepository{db: db}
}

// Create inserts c. SecretHash nil stores NULL (a public client).
func (r *OAuthClientRepository) Create(ctx context.Context, c *oauthdom.Client) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO oauth_clients (id, secret_hash, name, redirect_uris, grant_types, response_types,
		                           scopes, token_endpoint_auth_method, created_at)
		VALUES ($1, $2, $3, $4::text[], $5::text[], $6::text[], $7::text[], $8, $9)`,
		c.ID, c.SecretHash, c.Name, c.RedirectURIs, c.GrantTypes, c.ResponseTypes,
		c.Scopes, c.TokenEndpointAuthMethod, c.CreatedAt)
	if err != nil {
		return fmt.Errorf("oauth client repo: create: %w", err)
	}
	return nil
}
