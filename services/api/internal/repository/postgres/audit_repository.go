package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	auditdom "github.com/Paca-AI/api/internal/domain/audit"
)

// AuditRepository stores the administrative audit log (see migration 000101).
type AuditRepository struct {
	db *sqlx.DB
}

// NewAuditRepository returns a repository backed by db.
func NewAuditRepository(db *sqlx.DB) *AuditRepository {
	return &AuditRepository{db: db}
}

type auditRow struct {
	ID             string    `db:"id"`
	OccurredAt     time.Time `db:"occurred_at"`
	ActorAccountID *string   `db:"actor_account_id"`
	ActorKind      string    `db:"actor_kind"`
	ActorName      *string   `db:"actor_name"`
	AuthMethod     string    `db:"auth_method"`
	Action         string    `db:"action"`
	Resource       string    `db:"resource"`
	TargetID       string    `db:"target_id"`
	HTTPMethod     string    `db:"http_method"`
	Route          string    `db:"route"`
	Status         int       `db:"status"`
	Outcome        string    `db:"outcome"`
	IP             string    `db:"ip"`
	UserAgent      string    `db:"user_agent"`
	RequestID      string    `db:"request_id"`
	Request        *string   `db:"request"`
}

// Create appends e. The id and time are assigned here when unset.
func (r *AuditRepository) Create(ctx context.Context, e *auditdom.Entry) error {
	if e.ID == uuid.Nil {
		e.ID = uuid.New()
	}
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now()
	}
	var actor *string
	if e.ActorAccountID != nil {
		s := e.ActorAccountID.String()
		actor = &s
	}
	var request *string
	if len(e.Request) > 0 {
		s := string(e.Request)
		request = &s
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO audit_log (id, occurred_at, actor_account_id, actor_kind, auth_method, action, resource,
			target_id, http_method, route, status, outcome, ip, user_agent, request_id, request)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16::jsonb)`,
		e.ID.String(), e.OccurredAt, actor, e.ActorKind, e.AuthMethod, e.Action, e.Resource,
		e.TargetID, e.HTTPMethod, e.Route, e.Status, string(e.Outcome), e.IP, e.UserAgent, e.RequestID, request,
	)
	if err != nil {
		return fmt.Errorf("audit repo: create: %w", err)
	}
	return nil
}

// List returns up to limit entries matching f, newest first.
func (r *AuditRepository) List(ctx context.Context, f auditdom.Filter, after *auditdom.Cursor, limit int) ([]*auditdom.Entry, bool, error) {
	var where []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if f.ActorAccountID != nil {
		where = append(where, "l.actor_account_id = "+arg(f.ActorAccountID.String()))
	}
	if f.Resource != "" {
		// A resource filter also matches its sub-resources: "users" covers
		// "users.roles" and "users.mfa".
		n := arg(f.Resource)
		// starts_with, not LIKE: the value is a literal prefix, so "%" and
		// "_" in it must not act as wildcards.
		where = append(where, "(l.resource = "+n+" OR starts_with(l.resource, "+n+" || '.'))")
	}
	if f.Outcome != "" {
		where = append(where, "l.outcome = "+arg(string(f.Outcome)))
	}
	if f.From != nil {
		where = append(where, "l.occurred_at >= "+arg(*f.From))
	}
	if f.To != nil {
		where = append(where, "l.occurred_at < "+arg(*f.To))
	}
	if after != nil {
		where = append(where, fmt.Sprintf("(l.occurred_at, l.id) < (%s, %s)", arg(after.OccurredAt), arg(after.ID.String())))
	}
	q := `
		SELECT l.id, l.occurred_at, l.actor_account_id, l.actor_kind, a.name AS actor_name, l.auth_method,
			l.action, l.resource, l.target_id, l.http_method, l.route, l.status, l.outcome, l.ip,
			l.user_agent, l.request_id, l.request::text AS request
		FROM audit_log l
		LEFT JOIN accounts a ON a.id = l.actor_account_id`
	if len(where) > 0 {
		q += "\n\t\tWHERE " + strings.Join(where, " AND ")
	}
	q += "\n\t\tORDER BY l.occurred_at DESC, l.id DESC LIMIT " + arg(limit+1)

	var rows []auditRow
	if err := r.db.SelectContext(ctx, &rows, q, args...); err != nil {
		return nil, false, fmt.Errorf("audit repo: list: %w", err)
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	out := make([]*auditdom.Entry, 0, len(rows))
	for i := range rows {
		e, err := rows[i].toEntity()
		if err != nil {
			return nil, false, err
		}
		out = append(out, e)
	}
	return out, hasMore, nil
}

func (row *auditRow) toEntity() (*auditdom.Entry, error) {
	id, err := uuid.Parse(row.ID)
	if err != nil {
		return nil, fmt.Errorf("audit repo: parse id: %w", err)
	}
	e := &auditdom.Entry{
		ID: id, OccurredAt: row.OccurredAt, ActorKind: row.ActorKind, AuthMethod: row.AuthMethod,
		Action: row.Action, Resource: row.Resource, TargetID: row.TargetID, HTTPMethod: row.HTTPMethod,
		Route: row.Route, Status: row.Status, Outcome: auditdom.Outcome(row.Outcome), IP: row.IP,
		UserAgent: row.UserAgent, RequestID: row.RequestID,
	}
	if row.ActorAccountID != nil {
		actor, err := uuid.Parse(*row.ActorAccountID)
		if err != nil {
			return nil, fmt.Errorf("audit repo: parse actor: %w", err)
		}
		e.ActorAccountID = &actor
	}
	if row.ActorName != nil {
		e.ActorName = *row.ActorName
	}
	if row.Request != nil {
		e.Request = json.RawMessage(*row.Request)
	}
	return e, nil
}
