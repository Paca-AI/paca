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

// PurgeExpiredOAuthTokens deletes up to limit token rows that expired before
// the cutoff, oldest first, and returns how many. Rows expired only recently
// stay: a rotated refresh token is what detects its replay.
func (s *OAuthStore) PurgeExpiredOAuthTokens(ctx context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	res, err := s.q(ctx).ExecContext(ctx, `
		DELETE FROM oauth_tokens
		WHERE (kind, signature) IN (
			SELECT kind, signature FROM oauth_tokens
			WHERE expires_at < $1
			ORDER BY expires_at
			LIMIT $2
		)`, before, limit)
	if err != nil {
		return 0, fmt.Errorf("oauth store: purge tokens: %w", err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// PurgeOrphanOAuthClients deletes up to limit clients created before the
// cutoff that hold no token rows, oldest first, and returns how many. These
// are registrations nobody finished, or whose grants are long gone; a client
// that comes back registers again (RFC 7591).
func (s *OAuthStore) PurgeOrphanOAuthClients(ctx context.Context, createdBefore time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	res, err := s.q(ctx).ExecContext(ctx, `
		DELETE FROM oauth_clients
		WHERE id IN (
			SELECT c.id FROM oauth_clients c
			WHERE c.created_at < $1
			  AND NOT EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.client_id = c.id)
			ORDER BY c.created_at
			LIMIT $2
		)`, createdBefore, limit)
	if err != nil {
		return 0, fmt.Errorf("oauth store: purge clients: %w", err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}
