package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
)

// ProjectGroupRepository implements projectgroupdom.Repository.
type ProjectGroupRepository struct {
	db *sqlx.DB
}

var _ projectgroupdom.Repository = (*ProjectGroupRepository)(nil)

// NewProjectGroupRepository returns a repository over db.
func NewProjectGroupRepository(db *sqlx.DB) *ProjectGroupRepository {
	return &ProjectGroupRepository{db: db}
}

type projectGroupRecord struct {
	ID           uuid.UUID     `db:"id"`
	Name         string        `db:"name"`
	CreatedBy    uuid.NullUUID `db:"created_by"`
	CreatedAt    time.Time     `db:"created_at"`
	UpdatedAt    time.Time     `db:"updated_at"`
	ProjectCount int           `db:"project_count"`
}

func (r *projectGroupRecord) entity() *projectgroupdom.Group {
	g := &projectgroupdom.Group{
		ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, ProjectCount: r.ProjectCount,
	}
	if r.CreatedBy.Valid {
		g.CreatedBy = &r.CreatedBy.UUID
	}
	return g
}

// List returns the groups viewer sees, in the order of ListByGroup.
func (r *ProjectGroupRepository) List(ctx context.Context, viewer projectgroupdom.Viewer) ([]*projectgroupdom.Group, error) {
	return r.visible(ctx, viewer, nil)
}

// Find returns one group viewer sees.
func (r *ProjectGroupRepository) Find(ctx context.Context, viewer projectgroupdom.Viewer, id uuid.UUID) (*projectgroupdom.Group, error) {
	groups, err := r.visible(ctx, viewer, &id)
	if err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return nil, projectgroupdom.ErrNotFound
	}
	return groups[0], nil
}

func (r *ProjectGroupRepository) visible(ctx context.Context, viewer projectgroupdom.Viewer, only *uuid.UUID) ([]*projectgroupdom.Group, error) {
	args := &argList{}
	var memberID *uuid.UUID
	if !viewer.AllProjects {
		memberID = &viewer.AccountID
	}
	visibleProjects := visibleProjectSQL(memberID, args)
	where := ""
	if only != nil {
		where = " WHERE g.id = " + args.addArg(*only)
	}
	scope, none, err := scopeSQL(ctx, "project_group", projectGroupScopeColumns, args)
	if err != nil {
		return nil, fmt.Errorf("project group repo: list: %w", err)
	}
	switch {
	case none:
		scope = "FALSE"
	case scope == "":
		scope = "TRUE"
	}
	var records []projectGroupRecord
	if err := r.db.SelectContext(ctx, &records, `
		SELECT g.id, g.name, g.created_by, g.created_at, g.updated_at, COUNT(projects.id) AS project_count
		FROM project_groups g LEFT JOIN projects ON projects.project_group_id = g.id AND `+visibleProjects+where+`
		GROUP BY g.id
		HAVING COUNT(projects.id) > 0 OR (`+scope+`)
		ORDER BY lower(g.name), g.id`, args.args...); err != nil {
		return nil, fmt.Errorf("project group repo: list: %w", err)
	}
	groups := make([]*projectgroupdom.Group, len(records))
	for i := range records {
		groups[i] = records[i].entity()
	}
	return groups, nil
}

// Create inserts a new group.
func (r *ProjectGroupRepository) Create(ctx context.Context, g *projectgroupdom.Group) error {
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO project_groups (id, name, created_by, created_at, updated_at) VALUES ($1, $2, $3, $4, $5)`,
		g.ID, g.Name, g.CreatedBy, g.CreatedAt, g.UpdatedAt); err != nil {
		return fmt.Errorf("project group repo: create: %w", err)
	}
	return nil
}

// Rename changes the name of a group.
func (r *ProjectGroupRepository) Rename(ctx context.Context, id uuid.UUID, name string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE project_groups SET name = $2, updated_at = NOW() WHERE id = $1`, id, name)
	if err != nil {
		return fmt.Errorf("project group repo: rename: %w", err)
	}
	return requireRow(res, projectgroupdom.ErrNotFound)
}

// errProjectJoined means a project came into the group before it was locked.
var errProjectJoined = errors.New("project group repo: a project joined the group")

// Delete removes a group and returns the live projects that were in it.
func (r *ProjectGroupRepository) Delete(ctx context.Context, id uuid.UUID) ([]projectgroupdom.Project, error) {
	projects, err := r.deleteOnce(ctx, id)
	for range 4 {
		if !errors.Is(err, errProjectJoined) {
			break
		}
		projects, err = r.deleteOnce(ctx, id)
	}
	return projects, err
}

func (r *ProjectGroupRepository) deleteOnce(ctx context.Context, id uuid.UUID) ([]projectgroupdom.Project, error) {
	var records []struct {
		ID   uuid.UUID `db:"id"`
		Name string    `db:"name"`
	}
	err := WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		// Projects before their group, as when one is moved (see
		// project_group_sync.go). Deleted projects too: the foreign key below
		// writes to them.
		var locked []uuid.UUID
		if err := tx.SelectContext(ctx, &locked, `
			SELECT id FROM projects WHERE project_group_id = $1 ORDER BY id FOR NO KEY UPDATE`, id); err != nil {
			return fmt.Errorf("project group repo: lock projects: %w", err)
		}
		// Holding the group keeps projects from moving in after they were taken
		// out; the foreign key would take those out without reporting them.
		groups, err := lockGroupsTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if len(groups) == 0 {
			return projectgroupdom.ErrNotFound
		}
		var members, joined bool
		if err := tx.QueryRowxContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM project_group_members WHERE group_id = $1),
			       EXISTS (SELECT 1 FROM projects WHERE project_group_id = $1 AND id <> ALL($2::uuid[]))`,
			id, uuidStrings(locked)).Scan(&members, &joined); err != nil {
			return fmt.Errorf("project group repo: read what is left: %w", err)
		}
		if members {
			return projectgroupdom.ErrHasMembers
		}
		if joined { // locking it now would be the wrong order, so start over
			return errProjectJoined
		}
		if err := tx.SelectContext(ctx, &records, `
			UPDATE projects SET project_group_id = NULL
			WHERE project_group_id = $1 AND deleted_at IS NULL RETURNING id, name`, id); err != nil {
			return fmt.Errorf("project group repo: take projects out: %w", err)
		}
		// The foreign key takes out what is left: deleted projects.
		if _, err := tx.ExecContext(ctx, `DELETE FROM project_groups WHERE id = $1`, id); err != nil {
			return fmt.Errorf("project group repo: delete: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	projects := make([]projectgroupdom.Project, len(records))
	for i, rec := range records {
		projects[i] = projectgroupdom.Project{ID: rec.ID, Name: rec.Name}
	}
	return projects, nil
}
