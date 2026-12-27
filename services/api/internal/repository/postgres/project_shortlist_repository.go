package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
)

// maxRecentProjects is how many recently opened projects a shortlist holds.
const maxRecentProjects = 3

// ProjectShortlistRepository stores each account's own shortcuts to projects:
// the ones they starred and when they last opened one.
type ProjectShortlistRepository struct {
	db *sqlx.DB
}

// NewProjectShortlistRepository returns a repository over db.
func NewProjectShortlistRepository(db *sqlx.DB) *ProjectShortlistRepository {
	return &ProjectShortlistRepository{db: db}
}

// SetStarred stars or unstars a live project for the account.
func (r *ProjectShortlistRepository) SetStarred(ctx context.Context, accountID, projectID uuid.UUID, starred bool) error {
	return r.upsert(ctx, "starred_at", `CASE WHEN $3::boolean THEN NOW() END`, accountID, projectID, starred)
}

// RecordOpened remembers that the account opened a live project now.
func (r *ProjectShortlistRepository) RecordOpened(ctx context.Context, accountID, projectID uuid.UUID) error {
	return r.upsert(ctx, "last_opened_at", `NOW()`, accountID, projectID)
}

func (r *ProjectShortlistRepository) upsert(ctx context.Context, column, value string, args ...any) error {
	res, err := r.db.ExecContext(ctx, `
		INSERT INTO project_shortlist (account_id, project_id, `+column+`)
		SELECT $1::uuid, id, `+value+` FROM projects WHERE id = $2 AND deleted_at IS NULL
		ON CONFLICT (account_id, project_id) DO UPDATE SET `+column+` = EXCLUDED.`+column, args...)
	if err != nil {
		return fmt.Errorf("project shortlist repo: set %s: %w", column, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("project shortlist repo: set %s: %w", column, err)
	} else if n == 0 {
		return projectdom.ErrNotFound
	}
	return nil
}

// List returns the account's starred projects by name, and the last few others
// it opened, latest first. A project the account no longer sees is left out:
// unless allProjects is set, it must be a member of it.
func (r *ProjectShortlistRepository) List(ctx context.Context, accountID uuid.UUID, allProjects bool) (starred, recent []*projectdom.Project, err error) {
	member := &accountID
	if allProjects {
		member = nil
	}
	read := func(rest string) ([]*projectdom.Project, error) {
		args := &argList{}
		var records []projectRecord
		if err := r.db.SelectContext(ctx, &records, `
			SELECT `+projectSelectColsQualified+` FROM project_shortlist s
			JOIN projects ON projects.id = s.project_id
			WHERE s.account_id = `+args.addArg(accountID)+` AND `+visibleProjectSQL(member, args)+` AND `+rest, args.args...); err != nil {
			return nil, fmt.Errorf("project shortlist repo: list: %w", err)
		}
		return toProjectEntities(records)
	}
	if starred, err = read(`s.starred_at IS NOT NULL ORDER BY lower(projects.name), projects.id`); err != nil {
		return nil, nil, err
	}
	recent, err = read(fmt.Sprintf(`s.starred_at IS NULL AND s.last_opened_at IS NOT NULL
		ORDER BY s.last_opened_at DESC, projects.id LIMIT %d`, maxRecentProjects))
	if err != nil {
		return nil, nil, err
	}
	return starred, recent, nil
}
