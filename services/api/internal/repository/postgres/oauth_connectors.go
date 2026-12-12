package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
)

var _ oauthdom.ConnectorStore = (*OAuthStore)(nil)

// ListConnectors returns the account's grants with a live token: an access
// or refresh token that is still active and unexpired. Authorization codes
// and PKCE rows are not grants yet, and a rotated-away refresh token is
// inactive. Scopes come from the newest such row, the dates span the grant.
func (s *OAuthStore) ListConnectors(ctx context.Context, account uuid.UUID) ([]oauthdom.Connector, error) {
	var rows []struct {
		ClientID     string     `db:"client_id"`
		Name         string     `db:"name"`
		RedirectURIs textArray  `db:"redirect_uris"`
		Scopes       textArray  `db:"scopes"`
		CreatedAt    time.Time  `db:"created_at"`
		LastUsedAt   *time.Time `db:"last_used_at"`
	}
	err := sqlx.SelectContext(ctx, s.q(ctx), &rows, `
		SELECT t.client_id, c.name, to_json(c.redirect_uris) AS redirect_uris,
		       to_json(t.granted_scopes) AS scopes, t.created_at, t.last_used_at
		FROM (
			SELECT DISTINCT ON (client_id) client_id, granted_scopes,
			       min(requested_at) OVER (PARTITION BY client_id) AS created_at,
			       max(last_used_at) OVER (PARTITION BY client_id) AS last_used_at
			FROM oauth_tokens
			WHERE account_id = $1 AND kind IN ($2, $3) AND active AND expires_at > now()
			ORDER BY client_id, requested_at DESC
		) t JOIN oauth_clients c ON c.id = t.client_id
		ORDER BY t.created_at DESC, t.client_id`,
		account, oauthKindAccess, oauthKindRefresh)
	if err != nil {
		return nil, fmt.Errorf("oauth store: list connectors: %w", err)
	}
	out := make([]oauthdom.Connector, 0, len(rows))
	for _, r := range rows {
		out = append(out, oauthdom.Connector{
			ClientID: r.ClientID, ClientName: r.Name, RedirectURIs: r.RedirectURIs,
			Scopes: r.Scopes, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt,
		})
	}
	return out, nil
}

// RevokeConnector deletes every token row (codes, PKCE, access, refresh) of
// the account's grants to the client. The WHERE names the account, so a
// client id guessed from someone else's list reaches none of their rows.
func (s *OAuthStore) RevokeConnector(ctx context.Context, account uuid.UUID, clientID string) error {
	if _, err := s.q(ctx).ExecContext(ctx,
		`DELETE FROM oauth_tokens WHERE account_id = $1 AND client_id = $2`, account, clientID); err != nil {
		return fmt.Errorf("oauth store: revoke connector: %w", err)
	}
	return nil
}
