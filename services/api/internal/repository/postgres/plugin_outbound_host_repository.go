package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

// PluginOutboundHostRepository is the PostgreSQL implementation of
// plugindom.OutboundHostRepository.
type PluginOutboundHostRepository struct{ db *sqlx.DB }

// NewPluginOutboundHostRepository creates a PluginOutboundHostRepository.
func NewPluginOutboundHostRepository(db *sqlx.DB) *PluginOutboundHostRepository {
	return &PluginOutboundHostRepository{db: db}
}

// List returns every record, pending ones first.
func (r *PluginOutboundHostRepository) List(ctx context.Context) ([]plugindom.OutboundHost, error) {
	var rows []struct {
		PluginID    uuid.UUID  `db:"plugin_id"`
		PluginName  string     `db:"plugin_name"`
		Host        string     `db:"host"`
		Reason      string     `db:"reason"`
		Status      string     `db:"status"`
		RequestedAt time.Time  `db:"requested_at"`
		ApprovedAt  *time.Time `db:"approved_at"`
	}
	err := r.db.SelectContext(ctx, &rows, `
		SELECT h.plugin_id, p.name AS plugin_name, h.host, h.reason, h.status, h.requested_at, h.approved_at
		  FROM plugin_outbound_hosts h JOIN plugins p ON p.id = h.plugin_id
		 ORDER BY (h.status = 'pending') DESC, p.name, h.host`)
	if err != nil {
		return nil, err
	}
	out := make([]plugindom.OutboundHost, len(rows))
	for i, row := range rows {
		out[i] = plugindom.OutboundHost(row)
	}
	return out, nil
}

// ApprovedHosts returns the hosts approved for the plugin.
func (r *PluginOutboundHostRepository) ApprovedHosts(ctx context.Context, pluginID uuid.UUID) ([]string, error) {
	var hosts []string
	err := r.db.SelectContext(ctx, &hosts,
		`SELECT host FROM plugin_outbound_hosts WHERE plugin_id = $1 AND status = 'approved'`, pluginID)
	return hosts, err
}

// Request records a pending host and returns the record's status.
func (r *PluginOutboundHostRepository) Request(ctx context.Context, pluginID uuid.UUID, host, reason string, limit int) (string, error) {
	// The limit is a bound against a runaway plugin, not an exact one:
	// concurrent requests may pass it by a few.
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO plugin_outbound_hosts (plugin_id, host, reason, status)
		SELECT $1, $2, $3, 'pending'
		 WHERE (SELECT count(*) FROM plugin_outbound_hosts WHERE plugin_id = $1 AND status = 'pending') < $4
		ON CONFLICT (plugin_id, host) DO NOTHING`, pluginID, host, reason, limit); err != nil {
		return "", err
	}
	var status string
	err := r.db.GetContext(ctx, &status,
		`SELECT status FROM plugin_outbound_hosts WHERE plugin_id = $1 AND host = $2`, pluginID, host)
	if errors.Is(err, sql.ErrNoRows) {
		return "", plugindom.ErrOutboundHostLimit
	}
	return status, err
}

// Approve approves a host, adding it if the plugin never asked for it.
func (r *PluginOutboundHostRepository) Approve(ctx context.Context, pluginID uuid.UUID, host string) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO plugin_outbound_hosts (plugin_id, host, status, approved_at)
		VALUES ($1, $2, 'approved', now())
		ON CONFLICT (plugin_id, host) DO UPDATE
		   SET status = 'approved', approved_at = COALESCE(plugin_outbound_hosts.approved_at, now())`,
		pluginID, host)
	return err
}

// Delete rejects a pending host or revokes an approved one.
func (r *PluginOutboundHostRepository) Delete(ctx context.Context, pluginID uuid.UUID, host string) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM plugin_outbound_hosts WHERE plugin_id = $1 AND host = $2`, pluginID, host)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return plugindom.ErrOutboundHostNotFound
}
