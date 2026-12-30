package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
)

// maxListedAccessRequests bounds one listing. The oldest come first, so
// deciding them brings up the rest.
const maxListedAccessRequests = 100

// ProjectAccessRequestRepository stores the pending requests to be let into a
// project.
type ProjectAccessRequestRepository struct {
	db *sqlx.DB
}

// NewProjectAccessRequestRepository returns a repository over db.
func NewProjectAccessRequestRepository(db *sqlx.DB) *ProjectAccessRequestRepository {
	return &ProjectAccessRequestRepository{db: db}
}

// notAMemberSQL holds for an account without an active membership.
func notAMemberSQL(project, account string) string {
	return `NOT EXISTS (SELECT 1 FROM project_members pm
		WHERE pm.project_id = ` + project + ` AND pm.account_id = ` + account + ` AND pm.deleted_at IS NULL)`
}

// Create stores the request and reports whether it is new. Nothing is stored,
// and no error returned, when the project does not exist, the account is a
// member already or not a person, or a request is pending.
func (r *ProjectAccessRequestRepository) Create(ctx context.Context, projectID, accountID uuid.UUID, message string) (bool, error) {
	res, err := r.db.ExecContext(ctx, `
		INSERT INTO project_access_requests (project_id, account_id, message)
		SELECT p.id, u.id, $3 FROM projects p, users u
		WHERE p.id = $1 AND p.deleted_at IS NULL AND u.id = $2 AND `+notAMemberSQL("p.id", "u.id")+`
		ON CONFLICT (project_id, account_id) DO NOTHING`, projectID, accountID, message)
	if err != nil {
		return false, fmt.Errorf("project access request repo: create: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// List returns the project's pending requests, oldest first, without those of
// deleted accounts and of people who got in by another way.
func (r *ProjectAccessRequestRepository) List(ctx context.Context, projectID uuid.UUID) ([]*projectdom.AccessRequest, error) {
	out := []*projectdom.AccessRequest{}
	if err := r.db.SelectContext(ctx, &out, fmt.Sprintf(`
		SELECT q.account_id, u.username, a.name AS full_name, a.avatar_thumb_key, q.message, q.created_at
		FROM project_access_requests q
		JOIN users u ON u.id = q.account_id
		JOIN accounts a ON a.id = q.account_id AND a.deleted_at IS NULL
		WHERE q.project_id = $1 AND %s
		ORDER BY q.created_at, q.account_id LIMIT %d`, notAMemberSQL("q.project_id", "q.account_id"), maxListedAccessRequests), projectID); err != nil {
		return nil, fmt.Errorf("project access request repo: list: %w", err)
	}
	return out, nil
}

// Delete removes the account's pending request and reports whether there was one.
func (r *ProjectAccessRequestRepository) Delete(ctx context.Context, projectID, accountID uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx, `DELETE FROM project_access_requests WHERE project_id = $1 AND account_id = $2`, projectID, accountID)
	if err != nil {
		return false, fmt.Errorf("project access request repo: delete: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
