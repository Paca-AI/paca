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

// ListConnectors returns the grants the user holds, and the agent grants they
// approved, with a live token: an access or refresh token that is still active
// and unexpired. Authorization codes and PKCE rows are not grants yet, and a
// rotated-away refresh token is inactive. Scopes come from the newest such
// row, the dates span the grant.
func (s *OAuthStore) ListConnectors(ctx context.Context, account uuid.UUID) ([]oauthdom.Connector, error) {
	var rows []struct {
		ClientID     string     `db:"client_id"`
		Name         string     `db:"name"`
		RedirectURIs textArray  `db:"redirect_uris"`
		Scopes       textArray  `db:"scopes"`
		CreatedAt    time.Time  `db:"created_at"`
		LastUsedAt   *time.Time `db:"last_used_at"`
		AgentID      *uuid.UUID `db:"agent_id"`
		AgentName    string     `db:"agent_name"`
	}
	err := sqlx.SelectContext(ctx, s.q(ctx), &rows, `
		SELECT t.client_id, c.name, to_json(c.redirect_uris) AS redirect_uris,
		       to_json(t.granted_scopes) AS scopes, t.created_at, t.last_used_at,
		       t.agent_id, COALESCE(a.name, '') AS agent_name
		FROM (
			SELECT DISTINCT ON (client_id, account_id) client_id, granted_scopes,
			       CASE WHEN granted_by IS NOT NULL THEN account_id END AS agent_id,
			       min(requested_at) OVER g AS created_at,
			       max(last_used_at) OVER g AS last_used_at
			FROM oauth_tokens
			WHERE ((account_id = $1 AND granted_by IS NULL) OR granted_by = $1)
			  AND kind IN ($2, $3) AND active AND expires_at > now()
			WINDOW g AS (PARTITION BY client_id, account_id)
			ORDER BY client_id, account_id, requested_at DESC
		) t JOIN oauth_clients c ON c.id = t.client_id
		LEFT JOIN accounts a ON a.id = t.agent_id
		WHERE a.deleted_at IS NULL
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
			AgentID: r.AgentID, AgentName: r.AgentName,
		})
	}
	return out, nil
}

// RevokeConnector deletes every token row (codes, PKCE, access, refresh) of
// the client that the user holds or approved, and returns the agents that lost
// one. The WHERE names the user, so a client id guessed from someone else's
// list reaches none of their rows.
func (s *OAuthStore) RevokeConnector(ctx context.Context, account uuid.UUID, clientID string) ([]uuid.UUID, error) {
	var agents []uuid.UUID
	if err := sqlx.SelectContext(ctx, s.q(ctx), &agents, `
		WITH gone AS (
			DELETE FROM oauth_tokens
			WHERE client_id = $2 AND (account_id = $1 OR granted_by = $1)
			RETURNING account_id, granted_by
		)
		SELECT DISTINCT account_id FROM gone WHERE granted_by IS NOT NULL`, account, clientID); err != nil {
		return nil, fmt.Errorf("oauth store: revoke connector: %w", err)
	}
	return agents, nil
}

// RevokeAgentGrants deletes every token of every grant that acts as the agent.
func (s *OAuthStore) RevokeAgentGrants(ctx context.Context, agentID uuid.UUID) error {
	if _, err := s.q(ctx).ExecContext(ctx,
		`DELETE FROM oauth_tokens WHERE account_id = $1 AND granted_by IS NOT NULL`, agentID); err != nil {
		return fmt.Errorf("oauth store: revoke agent grants: %w", err)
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
