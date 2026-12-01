package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

// CommentTriggerRepository implements
// agentdom.PendingCommentTriggerRepository over
// agent_pending_comment_triggers (migration 000100).
type CommentTriggerRepository struct {
	db *sqlx.DB
}

// NewCommentTriggerRepository creates a CommentTriggerRepository.
func NewCommentTriggerRepository(db *sqlx.DB) *CommentTriggerRepository {
	return &CommentTriggerRepository{db: db}
}

type pendingCommentTriggerRecord struct {
	AgentID        string    `db:"agent_id"`
	TaskID         string    `db:"task_id"`
	ProjectID      string    `db:"project_id"`
	ActorMemberID  string    `db:"actor_member_id"`
	FirstCommentID string    `db:"first_comment_id"`
	LastCommentID  string    `db:"last_comment_id"`
	CommentCount   int       `db:"comment_count"`
	Message        string    `db:"message"`
	FireAt         time.Time `db:"fire_at"`
	CreatedAt      time.Time `db:"created_at"`
}

// Append implements agentdom.PendingCommentTriggerRepository.
func (r *CommentTriggerRepository) Append(ctx context.Context, p *agentdom.PendingCommentTrigger) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO agent_pending_comment_triggers
		  (agent_id, task_id, project_id, actor_member_id, first_comment_id, last_comment_id,
		   comment_count, message, fire_at)
		VALUES ($1, $2, $3, $4, $5, $5, 1, $6, $7)
		ON CONFLICT (agent_id, task_id) DO UPDATE SET
		  actor_member_id = EXCLUDED.actor_member_id,
		  last_comment_id = EXCLUDED.last_comment_id,
		  comment_count   = agent_pending_comment_triggers.comment_count + 1,
		  message         = agent_pending_comment_triggers.message || E'\n\n' || EXCLUDED.message
		WHERE agent_pending_comment_triggers.last_comment_id <> EXCLUDED.last_comment_id`,
		p.AgentID.String(), p.TaskID.String(), p.ProjectID.String(), p.ActorMemberID.String(),
		p.LastCommentID.String(), p.Message, p.FireAt,
	)
	return err
}

// ListDue implements agentdom.PendingCommentTriggerRepository.
func (r *CommentTriggerRepository) ListDue(ctx context.Context, now time.Time, limit int) ([]*agentdom.PendingCommentTrigger, error) {
	var rows []pendingCommentTriggerRecord
	if err := r.db.SelectContext(ctx, &rows, `
		SELECT agent_id, task_id, project_id, actor_member_id, first_comment_id, last_comment_id,
		       comment_count, message, fire_at, created_at
		FROM agent_pending_comment_triggers
		WHERE fire_at <= $1
		ORDER BY fire_at ASC
		LIMIT $2`, now, limit); err != nil {
		return nil, err
	}
	out := make([]*agentdom.PendingCommentTrigger, 0, len(rows))
	for _, row := range rows {
		p, err := pendingCommentTriggerFromRecord(row)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Claim implements agentdom.PendingCommentTriggerRepository.
func (r *CommentTriggerRepository) Claim(ctx context.Context, agentID, taskID, lastCommentID uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM agent_pending_comment_triggers
		 WHERE agent_id = $1 AND task_id = $2 AND last_comment_id = $3`,
		agentID.String(), taskID.String(), lastCommentID.String())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func pendingCommentTriggerFromRecord(row pendingCommentTriggerRecord) (*agentdom.PendingCommentTrigger, error) {
	ids := [6]uuid.UUID{}
	for i, raw := range []string{row.AgentID, row.TaskID, row.ProjectID, row.ActorMemberID, row.FirstCommentID, row.LastCommentID} {
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, err
		}
		ids[i] = id
	}
	return &agentdom.PendingCommentTrigger{
		AgentID:        ids[0],
		TaskID:         ids[1],
		ProjectID:      ids[2],
		ActorMemberID:  ids[3],
		FirstCommentID: ids[4],
		LastCommentID:  ids[5],
		CommentCount:   row.CommentCount,
		Message:        row.Message,
		FireAt:         row.FireAt,
		CreatedAt:      row.CreatedAt,
	}, nil
}
