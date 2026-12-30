// Package postgres — sqlx implementation of taskdom.Repository.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// --- sqlx models ------------------------------------------------------------

type taskTypeRecord struct {
	ID          string    `db:"id"`
	ProjectID   string    `db:"project_id"`
	Name        string    `db:"name"`
	Icon        *string   `db:"icon"`
	Color       *string   `db:"color"`
	Description *string   `db:"description"`
	IsDefault   bool      `db:"is_default"`
	IsSystem    bool      `db:"is_system"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
}

type taskStatusRecord struct {
	ID        string    `db:"id"`
	ProjectID string    `db:"project_id"`
	Name      string    `db:"name"`
	Color     *string   `db:"color"`
	Position  int       `db:"position"`
	Category  string    `db:"category"`
	IsDefault bool      `db:"is_default"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

type taskRecord struct {
	ID             string           `db:"id"`
	ProjectID      string           `db:"project_id"`
	TaskNumber     int64            `db:"task_number"`
	TaskTypeID     *string          `db:"task_type_id"`
	StatusID       *string          `db:"status_id"`
	SprintID       *string          `db:"sprint_id"`
	ParentTaskID   *string          `db:"parent_task_id"`
	Title          string           `db:"title"`
	Description    *json.RawMessage `db:"description"`
	Importance     int              `db:"importance"`
	StoryPoints    *int             `db:"story_points"`
	ReporterID     *string          `db:"reporter_id"`
	CustomFields   []byte           `db:"custom_fields"`
	StartDate      *time.Time       `db:"start_date"`
	DueDate        *time.Time       `db:"due_date"`
	Tags           []byte           `db:"tags"`
	CreatedAt      time.Time        `db:"created_at"`
	UpdatedAt      time.Time        `db:"updated_at"`
	DeletedAt      *time.Time       `db:"deleted_at"`
	AssignmentMode string           `db:"assignment_mode"`
	Version        int64            `db:"version"`
}

// taskCounterRecord mirrors the task_counters table used for atomic
// per-project task number generation.
type taskCounterRecord struct {
	ProjectID string `db:"project_id"`
	LastValue int64  `db:"last_value"`
}

// taskWithPositionRow is a flat struct for scanning the view_position LEFT JOIN result.
type taskWithPositionRow struct {
	ID             string           `db:"id"`
	ProjectID      string           `db:"project_id"`
	TaskNumber     int64            `db:"task_number"`
	TaskTypeID     *string          `db:"task_type_id"`
	StatusID       *string          `db:"status_id"`
	SprintID       *string          `db:"sprint_id"`
	ParentTaskID   *string          `db:"parent_task_id"`
	Title          string           `db:"title"`
	Description    *json.RawMessage `db:"description"`
	Importance     int              `db:"importance"`
	StoryPoints    *int             `db:"story_points"`
	ReporterID     *string          `db:"reporter_id"`
	CustomFields   []byte           `db:"custom_fields"`
	StartDate      *time.Time       `db:"start_date"`
	DueDate        *time.Time       `db:"due_date"`
	Tags           []byte           `db:"tags"`
	CreatedAt      time.Time        `db:"created_at"`
	UpdatedAt      time.Time        `db:"updated_at"`
	DeletedAt      *time.Time       `db:"deleted_at"`
	AssignmentMode string           `db:"assignment_mode"`
	Version        int64            `db:"version"`
	VTPPosition    *float64         `db:"vtp_position"`
}

func (r *taskWithPositionRow) asTaskRecord() taskRecord {
	return taskRecord{
		ID:             r.ID,
		ProjectID:      r.ProjectID,
		TaskNumber:     r.TaskNumber,
		TaskTypeID:     r.TaskTypeID,
		StatusID:       r.StatusID,
		SprintID:       r.SprintID,
		ParentTaskID:   r.ParentTaskID,
		Title:          r.Title,
		Description:    r.Description,
		Importance:     r.Importance,
		StoryPoints:    r.StoryPoints,
		ReporterID:     r.ReporterID,
		CustomFields:   r.CustomFields,
		StartDate:      r.StartDate,
		DueDate:        r.DueDate,
		Tags:           r.Tags,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
		DeletedAt:      r.DeletedAt,
		AssignmentMode: r.AssignmentMode,
		Version:        r.Version,
	}
}

// --- Repository struct -------------------------------------------------------

// TaskRepository is the sqlx implementation of taskdom.Repository.
// It embeds TaskLinkRepository so that a single pointer satisfies the full
// taskdom.Repository interface (which now includes TaskLinkRepository).
type TaskRepository struct {
	db *sqlx.DB
	*TaskLinkRepository
}

// NewTaskRepository returns a new TaskRepository.
func NewTaskRepository(db *sqlx.DB) *TaskRepository {
	return &TaskRepository{db: db, TaskLinkRepository: NewTaskLinkRepository(db)}
}

// --- queryBuilder is a small helper for building parameterized SQL queries ---

type queryBuilder struct {
	whereClauses []string
	args         []interface{}
	idx          int
}

func newQueryBuilder() *queryBuilder {
	return &queryBuilder{idx: 1}
}

func (b *queryBuilder) addInClause(col string, vals []string) {
	if len(vals) == 0 {
		return
	}
	placeholders := make([]string, len(vals))
	for i, v := range vals {
		placeholders[i] = fmt.Sprintf("$%d", b.idx)
		b.args = append(b.args, v)
		b.idx++
	}
	b.whereClauses = append(b.whereClauses, col+" IN ("+strings.Join(placeholders, ",")+")")
}

func (b *queryBuilder) placeholder() string {
	p := fmt.Sprintf("$%d", b.idx)
	b.idx++
	return p
}

// applyTaskScope narrows a task query to the tasks the caller's IAM scope
// (attached to ctx by the handler) allows, inside the query itself so the
// page, the count and the sum are all computed over the allowed tasks. It
// reports none when the scope allows nothing.
func applyTaskScope(ctx context.Context, b *queryBuilder) (none bool, err error) {
	clause, none, err := scopeSQL(ctx, "task", taskScopeColumns, b)
	if err != nil || none {
		return none, err
	}
	if clause != "" {
		b.whereClauses = append(b.whereClauses, clause)
	}
	return false, nil
}

// --- Task Types -------------------------------------------------------------

const taskTypeCols = `id, project_id, name, icon, color, description, is_default, is_system, created_at, updated_at`

// ListTaskTypes returns all task types for a project.
func (r *TaskRepository) ListTaskTypes(ctx context.Context, projectID uuid.UUID) ([]*taskdom.TaskType, error) {
	var records []taskTypeRecord
	if err := r.db.SelectContext(ctx, &records, `SELECT `+taskTypeCols+` FROM task_types WHERE project_id = $1 ORDER BY name ASC`, projectID.String()); err != nil {
		return nil, fmt.Errorf("task type repo: list: %w", err)
	}
	out := make([]*taskdom.TaskType, 0, len(records))
	for i := range records {
		out = append(out, toTaskTypeEntity(&records[i]))
	}
	return out, nil
}

// FindTaskTypeByID returns the task type with the given ID.
func (r *TaskRepository) FindTaskTypeByID(ctx context.Context, id uuid.UUID) (*taskdom.TaskType, error) {
	var rec taskTypeRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+taskTypeCols+` FROM task_types WHERE id = $1`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, taskdom.ErrTypeNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("task type repo: find by id: %w", err)
	}
	return toTaskTypeEntity(&rec), nil
}

// CreateTaskType persists a new task type.
func (r *TaskRepository) CreateTaskType(ctx context.Context, t *taskdom.TaskType) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO task_types (id, project_id, name, icon, color, description, is_default, is_system, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		t.ID.String(), t.ProjectID.String(), t.Name, t.Icon, t.Color,
		t.Description, t.IsDefault, t.IsSystem, t.CreatedAt, t.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("task type repo: create: %w", err)
	}
	return nil
}

// UpdateTaskType persists changes to an existing task type.
func (r *TaskRepository) UpdateTaskType(ctx context.Context, t *taskdom.TaskType) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE task_types SET name=$1, icon=$2, color=$3, description=$4, updated_at=$5 WHERE id=$6`,
		t.Name, t.Icon, t.Color, t.Description, t.UpdatedAt, t.ID.String(),
	)
	if err != nil {
		return fmt.Errorf("task type repo: update: %w", err)
	}
	return nil
}

// DeleteTaskType removes a task type by ID, except the project's default
// (ErrTypeIsDefault): the check is part of the DELETE, so a SetDefaultTaskType
// landing after the service read the row cannot leave the project with no
// default. Deleting a type that is already gone is a no-op.
func (r *TaskRepository) DeleteTaskType(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM task_types WHERE id = $1 AND is_default = false`, id.String())
	if err != nil {
		return fmt.Errorf("task type repo: delete: %w", err)
	}
	if n, _ := result.RowsAffected(); n > 0 {
		return nil
	}
	var exists bool
	if err := r.db.GetContext(ctx, &exists, `SELECT EXISTS(SELECT 1 FROM task_types WHERE id = $1)`, id.String()); err != nil {
		return fmt.Errorf("task type repo: delete: %w", err)
	}
	if exists {
		return taskdom.ErrTypeIsDefault
	}
	return nil
}

// SetDefaultTaskType atomically marks typeID as the project's default task type,
// clearing is_default on all other types in the same project.
func (r *TaskRepository) SetDefaultTaskType(ctx context.Context, projectID, typeID uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		// Lock all types for this project to serialize concurrent calls.
		var ids []string
		if err := tx.SelectContext(ctx, &ids, `SELECT id FROM task_types WHERE project_id = $1 FOR UPDATE`, projectID.String()); err != nil {
			return fmt.Errorf("task type repo: set default (lock): %w", err)
		}

		found := false
		for _, id := range ids {
			if id == typeID.String() {
				found = true
				break
			}
		}
		if !found {
			return taskdom.ErrTypeNotFound
		}

		if _, err := tx.ExecContext(ctx, `UPDATE task_types SET is_default = false, updated_at = NOW() WHERE project_id = $1 AND is_default = true`, projectID.String()); err != nil {
			return fmt.Errorf("task type repo: set default (clear): %w", err)
		}

		if _, err := tx.ExecContext(ctx, `UPDATE task_types SET is_default = true, updated_at = NOW() WHERE id = $1 AND project_id = $2`, typeID.String(), projectID.String()); err != nil {
			return fmt.Errorf("task type repo: set default (set): %w", err)
		}

		return nil
	})
}

// --- Task Statuses ---------------------------------------------------------

const taskStatusCols = `id, project_id, name, color, position, category, is_default, created_at, updated_at`

// ListTaskStatuses returns all task statuses for a project ordered by position.
func (r *TaskRepository) ListTaskStatuses(ctx context.Context, projectID uuid.UUID) ([]*taskdom.TaskStatus, error) {
	var records []taskStatusRecord
	if err := r.db.SelectContext(ctx, &records, `SELECT `+taskStatusCols+` FROM task_statuses WHERE project_id = $1 ORDER BY position ASC`, projectID.String()); err != nil {
		return nil, fmt.Errorf("task status repo: list: %w", err)
	}
	out := make([]*taskdom.TaskStatus, 0, len(records))
	for i := range records {
		out = append(out, toTaskStatusEntity(&records[i]))
	}
	return out, nil
}

// FindTaskStatusByID returns the task status with the given ID.
func (r *TaskRepository) FindTaskStatusByID(ctx context.Context, id uuid.UUID) (*taskdom.TaskStatus, error) {
	var rec taskStatusRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+taskStatusCols+` FROM task_statuses WHERE id = $1`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, taskdom.ErrStatusNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("task status repo: find by id: %w", err)
	}
	return toTaskStatusEntity(&rec), nil
}

// CreateTaskStatus persists a new task status.
func (r *TaskRepository) CreateTaskStatus(ctx context.Context, s *taskdom.TaskStatus) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO task_statuses (id, project_id, name, color, position, category, is_default, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		s.ID.String(), s.ProjectID.String(), s.Name, s.Color, s.Position,
		string(s.Category), s.IsDefault, s.CreatedAt, s.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("task status repo: create: %w", err)
	}
	return nil
}

// UpdateTaskStatus persists changes to an existing task status.
func (r *TaskRepository) UpdateTaskStatus(ctx context.Context, s *taskdom.TaskStatus) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE task_statuses SET name=$1, color=$2, category=$3, position=$4, updated_at=$5 WHERE id=$6`,
		s.Name, s.Color, string(s.Category), s.Position, s.UpdatedAt, s.ID.String(),
	)
	if err != nil {
		return fmt.Errorf("task status repo: update: %w", err)
	}
	return nil
}

// DeleteTaskStatus removes a task status by ID, except the project's default
// (ErrStatusIsDefault) — see DeleteTaskType. Deleting a status that is already
// gone is a no-op.
func (r *TaskRepository) DeleteTaskStatus(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM task_statuses WHERE id = $1 AND is_default = false`, id.String())
	if err != nil {
		return fmt.Errorf("task status repo: delete: %w", err)
	}
	if n, _ := result.RowsAffected(); n > 0 {
		return nil
	}
	var exists bool
	if err := r.db.GetContext(ctx, &exists, `SELECT EXISTS(SELECT 1 FROM task_statuses WHERE id = $1)`, id.String()); err != nil {
		return fmt.Errorf("task status repo: delete: %w", err)
	}
	if exists {
		return taskdom.ErrStatusIsDefault
	}
	return nil
}

// SetDefaultTaskStatus marks statusID as the project's default task status,
// clearing is_default on all other statuses in the same project.
func (r *TaskRepository) SetDefaultTaskStatus(ctx context.Context, projectID, statusID uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		// Lock all statuses for this project to serialize concurrent calls.
		var ids []string
		if err := tx.SelectContext(ctx, &ids, `SELECT id FROM task_statuses WHERE project_id = $1 FOR UPDATE`, projectID.String()); err != nil {
			return fmt.Errorf("task status repo: set default (lock): %w", err)
		}

		found := false
		for _, id := range ids {
			if id == statusID.String() {
				found = true
				break
			}
		}
		if !found {
			return taskdom.ErrStatusNotFound
		}

		if _, err := tx.ExecContext(ctx, `UPDATE task_statuses SET is_default = false, updated_at = NOW() WHERE project_id = $1 AND is_default = true`, projectID.String()); err != nil {
			return fmt.Errorf("task status repo: set default (clear): %w", err)
		}

		if _, err := tx.ExecContext(ctx, `UPDATE task_statuses SET is_default = true, updated_at = NOW() WHERE id = $1 AND project_id = $2`, statusID.String(), projectID.String()); err != nil {
			return fmt.Errorf("task status repo: set default (set): %w", err)
		}

		return nil
	})
}

// ReorderTaskStatuses atomically assigns position = index in statusIDs to
// each status. It verifies statusIDs is an exact permutation of the
// project's existing statuses before writing anything.
func (r *TaskRepository) ReorderTaskStatuses(ctx context.Context, projectID uuid.UUID, statusIDs []uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		// Lock all statuses for this project to serialize concurrent reorders.
		var ids []string
		if err := tx.SelectContext(ctx, &ids, `SELECT id FROM task_statuses WHERE project_id = $1 FOR UPDATE`, projectID.String()); err != nil {
			return fmt.Errorf("task status repo: reorder (lock): %w", err)
		}

		if len(ids) != len(statusIDs) {
			return taskdom.ErrStatusReorderInvalid
		}
		existing := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			existing[id] = struct{}{}
		}
		for _, id := range statusIDs {
			if _, ok := existing[id.String()]; !ok {
				return taskdom.ErrStatusReorderInvalid
			}
		}

		for i, id := range statusIDs {
			if _, err := tx.ExecContext(ctx, `UPDATE task_statuses SET position = $1, updated_at = NOW() WHERE id = $2 AND project_id = $3`, i, id.String(), projectID.String()); err != nil {
				return fmt.Errorf("task status repo: reorder: %w", err)
			}
		}
		return nil
	})
}

// FindDefaultTaskType returns the project's default task type, or nil if none is set.
func (r *TaskRepository) FindDefaultTaskType(ctx context.Context, projectID uuid.UUID) (*taskdom.TaskType, error) {
	var rec taskTypeRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+taskTypeCols+` FROM task_types WHERE project_id = $1 AND is_default = true`, projectID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("task type repo: find default: %w", err)
	}
	return toTaskTypeEntity(&rec), nil
}

// FindDefaultTaskStatus returns the project's default task status, or nil if none is set.
func (r *TaskRepository) FindDefaultTaskStatus(ctx context.Context, projectID uuid.UUID) (*taskdom.TaskStatus, error) {
	var rec taskStatusRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+taskStatusCols+` FROM task_statuses WHERE project_id = $1 AND is_default = true`, projectID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("task status repo: find default: %w", err)
	}
	return toTaskStatusEntity(&rec), nil
}

// --- Tasks ------------------------------------------------------------------

const taskCols = `id, project_id, task_number, task_type_id, status_id, sprint_id, parent_task_id,
	title, description, importance, story_points, reporter_id,
	custom_fields, start_date, due_date, tags, created_at, updated_at, deleted_at, assignment_mode, version`

// applyEpicFilter keeps the tasks that sit under one of filter.EpicIDs, or
// under no Epic at all (filter.EpicNull), walking parent_task_id at most
// EpicDepth levels. The depth bound also ends the walk on a parent cycle.
// The walk follows a parent link only between tasks of one project, so a row
// whose parent sits in another project is treated as having no parent.
func applyEpicFilter(b *queryBuilder, filter taskdom.TaskFilter) {
	if len(filter.EpicIDs) == 0 && !filter.EpicNull {
		return
	}
	depth := filter.EpicDepth
	if depth <= 0 {
		depth = taskdom.DefaultEpicDepth
	}
	if depth > taskdom.MaxEpicDepth {
		depth = taskdom.MaxEpicDepth
	}

	var parts []string
	if len(filter.EpicIDs) > 0 {
		placeholders := make([]string, len(filter.EpicIDs))
		for i, id := range filter.EpicIDs {
			placeholders[i] = b.placeholder()
			b.args = append(b.args, id.String())
		}
		depthP := b.placeholder()
		b.args = append(b.args, depth)
		parts = append(parts, `tasks.id IN (
			WITH RECURSIVE epic_tree AS (
				SELECT c.id, c.project_id, 1 AS depth FROM tasks c
				JOIN tasks e ON e.id = c.parent_task_id AND e.project_id = c.project_id
				WHERE c.parent_task_id IN (`+strings.Join(placeholders, ",")+`) AND c.deleted_at IS NULL
				UNION ALL
				SELECT c.id, c.project_id, et.depth + 1 FROM tasks c
				JOIN epic_tree et ON c.parent_task_id = et.id AND c.project_id = et.project_id
				WHERE et.depth < `+depthP+` AND c.deleted_at IS NULL
			)
			SELECT id FROM epic_tree)`)
	}
	if filter.EpicNull {
		depthP := b.placeholder()
		b.args = append(b.args, depth)
		parts = append(parts, `NOT EXISTS (
			WITH RECURSIVE ancestors AS (
				SELECT p.parent_task_id, p.task_type_id, p.project_id, 1 AS depth FROM tasks p
				WHERE p.id = tasks.parent_task_id AND p.project_id = tasks.project_id AND p.deleted_at IS NULL
				UNION ALL
				SELECT p.parent_task_id, p.task_type_id, p.project_id, a.depth + 1 FROM tasks p
				JOIN ancestors a ON p.id = a.parent_task_id AND p.project_id = a.project_id
				WHERE a.depth < `+depthP+` AND p.deleted_at IS NULL
			)
			SELECT 1 FROM ancestors a
			JOIN task_types att ON att.id = a.task_type_id
			WHERE att.is_system AND att.name = 'Epic')`)
	}
	b.whereClauses = append(b.whereClauses, "("+strings.Join(parts, " OR ")+")")
}

// applyTaskFilter adds WHERE predicates for all TaskFilter fields.
// b is the shared queryBuilder; the base "project_id = $1 AND deleted_at IS NULL" clause is already set.
func applyTaskFilter(b *queryBuilder, filter taskdom.TaskFilter) {
	switch {
	case filter.ParentTaskID != nil:
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, "parent_task_id = "+p)
		b.args = append(b.args, filter.ParentTaskID.String())
	case len(filter.SprintIDs) > 0:
		b.addInClause("sprint_id", uuidSliceToStrSlice(filter.SprintIDs))
	case filter.BacklogOnly:
		b.whereClauses = append(b.whereClauses, "sprint_id IS NULL")
	case filter.SprintID != nil:
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, "sprint_id = "+p)
		b.args = append(b.args, filter.SprintID.String())
	}

	if len(filter.StatusIDs) > 0 {
		b.addInClause("status_id", uuidSliceToStrSlice(filter.StatusIDs))
	} else if filter.StatusID != nil {
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, "status_id = "+p)
		b.args = append(b.args, filter.StatusID.String())
	}

	switch {
	case filter.AssigneeNull && len(filter.AssigneeIDs) > 0:
		// Build: NOT EXISTS(any assignee) OR EXISTS(assignee IN (...))
		placeholders := make([]string, len(filter.AssigneeIDs))
		for i, id := range filter.AssigneeIDs {
			placeholders[i] = fmt.Sprintf("$%d", b.idx)
			b.args = append(b.args, id.String())
			b.idx++
		}
		b.whereClauses = append(b.whereClauses, "(NOT EXISTS (SELECT 1 FROM task_assignees ta WHERE ta.task_id = tasks.id) "+
			"OR EXISTS (SELECT 1 FROM task_assignees ta WHERE ta.task_id = tasks.id AND ta.member_id IN ("+strings.Join(placeholders, ",")+")))")
	case filter.AssigneeNull:
		b.whereClauses = append(b.whereClauses, "NOT EXISTS (SELECT 1 FROM task_assignees ta WHERE ta.task_id = tasks.id)")
	case len(filter.AssigneeIDs) > 0:
		placeholders := make([]string, len(filter.AssigneeIDs))
		for i, id := range filter.AssigneeIDs {
			placeholders[i] = fmt.Sprintf("$%d", b.idx)
			b.args = append(b.args, id.String())
			b.idx++
		}
		b.whereClauses = append(b.whereClauses, "EXISTS (SELECT 1 FROM task_assignees ta WHERE ta.task_id = tasks.id AND ta.member_id IN ("+strings.Join(placeholders, ",")+"))")
	case filter.AssigneeID != nil:
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, "EXISTS (SELECT 1 FROM task_assignees ta WHERE ta.task_id = tasks.id AND ta.member_id = "+p+")")
		b.args = append(b.args, filter.AssigneeID.String())
	}

	b.addInClause("reporter_id", uuidSliceToStrSlice(filter.ReporterIDs))

	switch {
	case filter.TaskTypeNull:
		b.whereClauses = append(b.whereClauses, "task_type_id IS NULL")
	case len(filter.TaskTypeIDs) > 0:
		b.addInClause("task_type_id", uuidSliceToStrSlice(filter.TaskTypeIDs))
	}

	applyEpicFilter(b, filter)

	if filter.ExcludeSubtasks {
		b.whereClauses = append(b.whereClauses, `NOT EXISTS (
			SELECT 1 FROM tasks sp
			WHERE sp.id = tasks.parent_task_id AND sp.project_id = tasks.project_id AND sp.deleted_at IS NULL
			AND sp.sprint_id IS NOT DISTINCT FROM tasks.sprint_id
			AND (sp.task_type_id IS NULL OR NOT EXISTS (
				SELECT 1 FROM task_types spt
				WHERE spt.id = sp.task_type_id AND spt.is_system AND spt.name = 'Epic')))`)
	}

	if filter.Search != nil {
		if q := strings.TrimSpace(*filter.Search); q != "" {
			pattern := "%" + escapeLikePattern(q) + "%"
			p1 := b.placeholder()
			b.args = append(b.args, pattern)
			p2 := b.placeholder()
			b.args = append(b.args, pattern)
			clause := fmt.Sprintf("title ILIKE %s OR ('#' || task_number::text) ILIKE %s", p1, p2)
			// Custom fields flagged use_in_search: match their stored value
			// (arrays, e.g. multi_select, are matched on their JSON text; for
			// objects that text also includes key names and punctuation).
			p4 := b.placeholder()
			b.args = append(b.args, pattern)
			clause += fmt.Sprintf(` OR EXISTS (
				SELECT 1 FROM custom_field_definitions cfd
				WHERE cfd.project_id = tasks.project_id AND cfd.use_in_search
				AND CASE WHEN jsonb_typeof(tasks.custom_fields -> cfd.field_key) IN ('array','object')
					THEN (tasks.custom_fields -> cfd.field_key)::text
					ELSE tasks.custom_fields ->> cfd.field_key END ILIKE %s)`, p4)
			if filter.SearchContent {
				p3 := b.placeholder()
				b.args = append(b.args, pattern)
				clause += fmt.Sprintf(` OR EXISTS (
					SELECT 1 FROM jsonb_path_query(COALESCE(description, 'null'::jsonb), 'lax $.**.text') AS t
					WHERE jsonb_typeof(t) = 'string' AND (t #>> '{}') ILIKE %s)`, p3)
			}
			b.whereClauses = append(b.whereClauses, "("+clause+")")
		}
	}

	if filter.StartDateAfter != nil {
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, "start_date >= "+p)
		b.args = append(b.args, *filter.StartDateAfter)
	}
	if filter.StartDateBefore != nil {
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, "start_date <= "+p)
		b.args = append(b.args, *filter.StartDateBefore)
	}
	if filter.DueDateAfter != nil {
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, "due_date >= "+p)
		b.args = append(b.args, *filter.DueDateAfter)
	}
	if filter.DueDateBefore != nil {
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, "due_date <= "+p)
		b.args = append(b.args, *filter.DueDateBefore)
	}
	if filter.Schedule != nil {
		applyScheduleFilter(b, *filter.Schedule)
	}
	if filter.StoryPointsMin != nil {
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, "story_points >= "+p)
		b.args = append(b.args, *filter.StoryPointsMin)
	}
	if filter.StoryPointsMax != nil {
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, "story_points <= "+p)
		b.args = append(b.args, *filter.StoryPointsMax)
	}
	if len(filter.ImportanceRanges) > 0 {
		parts := make([]string, len(filter.ImportanceRanges))
		for i, rg := range filter.ImportanceRanges {
			minP := b.placeholder()
			b.args = append(b.args, rg.Min)
			maxP := b.placeholder()
			b.args = append(b.args, rg.Max)
			parts[i] = "(importance BETWEEN " + minP + " AND " + maxP + ")"
		}
		b.whereClauses = append(b.whereClauses, "("+strings.Join(parts, " OR ")+")")
	}
	if len(filter.Tags) > 0 {
		parts := make([]string, len(filter.Tags))
		for i, tag := range filter.Tags {
			p := b.placeholder()
			b.args = append(b.args, tag)
			parts[i] = "tags @> to_jsonb(" + p + "::text)"
		}
		b.whereClauses = append(b.whereClauses, "("+strings.Join(parts, " OR ")+")")
	}

	applyCustomFieldFilters(b, filter.CustomFieldFilters)
	applyTaskGroup(b, filter.Group)
	applyTaskLane(b, filter.Lane)
}

// decimalKeyRe is the decimal grammar customFieldNumericExpr accepts, so a
// number group key is bound only when Postgres' numeric cast will take it.
var decimalKeyRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// customFieldUnsetSQL is true when the custom field bound at keyP holds no
// value: absent, JSON null, an empty string or an empty array.
func customFieldUnsetSQL(keyP string) string {
	f := "custom_fields->" + keyP
	return "(" + f + " IS NULL OR " + f + " = 'null'::jsonb OR " + f + " = '\"\"'::jsonb OR " + f + " = '[]'::jsonb)"
}

// applyTaskGroup narrows the query to one group (column) of a group-by
// dimension. A group whose key matches nothing the dimension can hold (a
// malformed id, an unknown importance bucket) selects no tasks rather than
// failing, so a stale column key in a client can't break a listing.
func applyTaskGroup(b *queryBuilder, g *taskdom.TaskGroup) {
	if g == nil {
		return
	}
	none := taskdom.IsGroupKeyNone(g.By, g.Key)
	never := func() { b.whereClauses = append(b.whereClauses, "FALSE") }
	// entity narrows by a nullable uuid column.
	entity := func(col string) {
		if none {
			b.whereClauses = append(b.whereClauses, col+" IS NULL")
			return
		}
		id, err := uuid.Parse(g.Key)
		if err != nil {
			never()
			return
		}
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, col+" = "+p)
		b.args = append(b.args, id.String())
	}

	switch g.By {
	case taskdom.GroupByStatus:
		entity("status_id")
	case taskdom.GroupBySprint:
		entity("sprint_id")
	case taskdom.GroupByType:
		entity("task_type_id")
	case taskdom.GroupByReporter:
		entity("reporter_id")
	case taskdom.GroupByAssignee:
		if none {
			b.whereClauses = append(b.whereClauses, "NOT EXISTS (SELECT 1 FROM task_assignees ta WHERE ta.task_id = tasks.id)")
			return
		}
		id, err := uuid.Parse(g.Key)
		if err != nil {
			never()
			return
		}
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, "EXISTS (SELECT 1 FROM task_assignees ta WHERE ta.task_id = tasks.id AND ta.member_id = "+p+")")
		b.args = append(b.args, id.String())
	case taskdom.GroupByImportance:
		bucket, err := strconv.Atoi(g.Key)
		rg, ok := taskdom.ImportanceBucketRange(bucket)
		if err != nil || !ok {
			never()
			return
		}
		minP := b.placeholder()
		b.args = append(b.args, rg.Min)
		maxP := b.placeholder()
		b.args = append(b.args, rg.Max)
		b.whereClauses = append(b.whereClauses, "(importance BETWEEN "+minP+" AND "+maxP+")")
	case taskdom.GroupByTags:
		if none {
			b.whereClauses = append(b.whereClauses, "jsonb_array_length(tags) = 0")
			return
		}
		p := b.placeholder()
		b.args = append(b.args, g.Key)
		b.whereClauses = append(b.whereClauses, "tags @> to_jsonb("+p+"::text)")
	default:
		// A custom field. A number key that isn't one selects nothing; checked
		// before binding so no parameter is left unused.
		if g.FieldType == "number" && !none && !decimalKeyRe.MatchString(g.Key) {
			never()
			return
		}
		keyP := b.placeholder()
		b.args = append(b.args, g.By)
		if none {
			b.whereClauses = append(b.whereClauses, customFieldUnsetSQL(keyP))
			return
		}
		valP := b.placeholder()
		b.args = append(b.args, g.Key)
		switch g.FieldType {
		case "number":
			// Compared as numbers so 1 and 1.0 are one group.
			b.whereClauses = append(b.whereClauses, customFieldNumericExpr(keyP)+" = "+valP+"::numeric")
		case "multi_select":
			b.whereClauses = append(b.whereClauses, "custom_fields->"+keyP+" @> to_jsonb("+valP+"::text)")
		case "boolean":
			if g.Key == "false" {
				// An unset checkbox is unchecked: it belongs to the "No" group.
				b.whereClauses = append(b.whereClauses, "((custom_fields->>"+keyP+") = "+valP+" OR "+customFieldUnsetSQL(keyP)+")")
			} else {
				b.whereClauses = append(b.whereClauses, "(custom_fields->>"+keyP+") = "+valP)
			}
		default:
			b.whereClauses = append(b.whereClauses, "(custom_fields->>"+keyP+") = "+valP)
		}
	}
}

// applyScheduleFilter adds the predicates of a ScheduleFilter. With both dates
// in play a task's days run from the earlier of its two dates to the later
// one: LEAST and GREATEST skip a NULL, so a task with one date occupies that
// day, and one with none is never inside a window.
func applyScheduleFilter(b *queryBuilder, f taskdom.ScheduleFilter) {
	first, last := "LEAST(start_date, due_date)", "GREATEST(start_date, due_date)"
	unscheduled := "(start_date IS NULL AND due_date IS NULL)"
	switch f.By {
	case taskdom.ScheduleByStartDate:
		first, last, unscheduled = "start_date", "start_date", "start_date IS NULL"
	case taskdom.ScheduleByDueDate:
		first, last, unscheduled = "due_date", "due_date", "due_date IS NULL"
	}
	if f.Unscheduled {
		b.whereClauses = append(b.whereClauses, unscheduled)
		return
	}
	if f.From != nil {
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, last+" >= "+p)
		b.args = append(b.args, *f.From)
	}
	if f.To != nil {
		p := b.placeholder()
		b.whereClauses = append(b.whereClauses, first+" <= "+p)
		b.args = append(b.args, *f.To)
	}
}

// ListGroupColumns returns the groups of a group-by dimension that hold at
// least one task among those filter matches — see
// taskdom.Repository.ListGroupColumns.
func (r *TaskRepository) ListGroupColumns(ctx context.Context, projectID uuid.UUID, filter taskdom.TaskFilter, by, fieldType string) ([]taskdom.GroupColumn, error) {
	// The columns are those of every group, so the listing's own group (the
	// one column being fetched) must not narrow them.
	filter.Group = nil

	b := newQueryBuilder()
	pidP := b.placeholder()
	b.args = append(b.args, projectID.String())
	baseWhere := "project_id = " + pidP + " AND deleted_at IS NULL"
	applyTaskFilter(b, filter)
	if none, err := applyTaskScope(ctx, b); err != nil {
		return nil, err
	} else if none {
		return []taskdom.GroupColumn{}, nil
	}
	whereSQL := baseWhere
	if len(b.whereClauses) > 0 {
		whereSQL += " AND " + strings.Join(b.whereClauses, " AND ")
	}
	// The matching tasks are selected first, in their own scope, so the
	// joins below can't make the filter's unqualified column names ambiguous.
	with := `WITH t AS (SELECT id, reporter_id, custom_fields, tags FROM tasks WHERE ` + whereSQL + `) `

	var query string
	switch by {
	case taskdom.GroupByTags:
		query = with + `SELECT tag AS key, tag AS label, COUNT(*) AS count
			FROM t, LATERAL jsonb_array_elements_text(t.tags) AS tag
			WHERE tag <> ''
			GROUP BY tag ORDER BY tag ASC`
	case taskdom.GroupByAssignee:
		query = with + `SELECT pm.id AS key, ac.name AS label, COUNT(*) AS count
			FROM t
			JOIN task_assignees ta ON ta.task_id = t.id
			JOIN project_members pm ON pm.id = ta.member_id
			JOIN accounts ac ON ac.id = pm.account_id
			GROUP BY pm.id, ac.name ORDER BY lower(ac.name) ASC, pm.id ASC`
	case taskdom.GroupByReporter:
		query = with + `SELECT pm.id AS key, ac.name AS label, COUNT(*) AS count
			FROM t
			JOIN project_members pm ON pm.id = t.reporter_id
			JOIN accounts ac ON ac.id = pm.account_id
			GROUP BY pm.id, ac.name ORDER BY lower(ac.name) ASC, pm.id ASC`
	case taskdom.GroupByStatus, taskdom.GroupBySprint, taskdom.GroupByType, taskdom.GroupByImportance:
		return nil, fmt.Errorf("task repo: list group columns: %q has a fixed set of columns", by)
	default:
		// A free-valued custom field: one column per distinct stored value.
		keyP := b.placeholder()
		b.args = append(b.args, by)
		if fieldType == "number" {
			// Grouped as numbers so 1 and 1.0 are one column.
			query = with + `SELECT trim_scale(n)::text AS key, trim_scale(n)::text AS label, COUNT(*) AS count
				FROM t, LATERAL (SELECT ` + customFieldNumericExpr(keyP) + ` AS n) x
				WHERE n IS NOT NULL
				GROUP BY n ORDER BY n ASC`
		} else {
			query = with + `SELECT v AS key, v AS label, COUNT(*) AS count
				FROM t, LATERAL (SELECT t.custom_fields->>` + keyP + ` AS v) x
				WHERE v IS NOT NULL AND v <> ''
				GROUP BY v ORDER BY v ASC`
		}
	}
	// One more than the cap, so the caller can tell the list was cut short.
	query += fmt.Sprintf(" LIMIT %d", taskdom.MaxGroupColumns+1)

	var rows []struct {
		Key   string `db:"key"`
		Label string `db:"label"`
		Count int64  `db:"count"`
	}
	if err := r.db.SelectContext(ctx, &rows, query, b.args...); err != nil {
		return nil, fmt.Errorf("task repo: list group columns: %w", err)
	}
	out := make([]taskdom.GroupColumn, len(rows))
	for i, row := range rows {
		out[i] = taskdom.GroupColumn{Key: row.Key, Label: row.Label, Count: row.Count}
	}
	return out, nil
}

// applyCustomFieldFilters adds WHERE predicates for TaskFilter.CustomFieldFilters,
// reading and casting the custom_fields JSONB column per field type. Field
// keys are bound as parameters (never string-concatenated) and iterated in
// sorted order so the generated SQL text is deterministic across calls with
// the same filter set, which helps the driver's prepared-statement cache.
func applyCustomFieldFilters(b *queryBuilder, filters map[string]taskdom.CustomFieldFilterQuery) {
	if len(filters) == 0 {
		return
	}
	keys := make([]string, 0, len(filters))
	for k := range filters {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, key := range keys {
		q := filters[key]
		switch q.FieldType {
		case "select", "boolean":
			if len(q.Values) == 0 {
				continue
			}
			keyP := b.placeholder()
			b.args = append(b.args, key)
			placeholders := make([]string, len(q.Values))
			for i, v := range q.Values {
				p := b.placeholder()
				b.args = append(b.args, v)
				placeholders[i] = p
			}
			b.whereClauses = append(b.whereClauses,
				"(custom_fields->>"+keyP+") IN ("+strings.Join(placeholders, ",")+")")
		case "multi_select":
			if len(q.Values) == 0 {
				continue
			}
			keyP := b.placeholder()
			b.args = append(b.args, key)
			parts := make([]string, len(q.Values))
			for i, v := range q.Values {
				p := b.placeholder()
				b.args = append(b.args, v)
				parts[i] = "custom_fields->" + keyP + " @> to_jsonb(" + p + "::text)"
			}
			b.whereClauses = append(b.whereClauses, "("+strings.Join(parts, " OR ")+")")
		case "number":
			if q.Min == nil && q.Max == nil {
				continue
			}
			keyP := b.placeholder()
			b.args = append(b.args, key)
			expr := customFieldNumericExpr(keyP)
			if q.Min != nil {
				p := b.placeholder()
				b.args = append(b.args, *q.Min)
				b.whereClauses = append(b.whereClauses, expr+" >= "+p)
			}
			if q.Max != nil {
				p := b.placeholder()
				b.args = append(b.args, *q.Max)
				b.whereClauses = append(b.whereClauses, expr+" <= "+p)
			}
		case "date":
			if q.After == nil && q.Before == nil {
				continue
			}
			keyP := b.placeholder()
			b.args = append(b.args, key)
			expr := customFieldDateExpr(keyP)
			if q.After != nil {
				p := b.placeholder()
				b.args = append(b.args, *q.After)
				b.whereClauses = append(b.whereClauses, expr+" >= "+p)
			}
			if q.Before != nil {
				p := b.placeholder()
				b.args = append(b.args, *q.Before)
				b.whereClauses = append(b.whereClauses, expr+" <= "+p)
			}
		case "text", "url", "long_text":
			if q.Contains == nil || strings.TrimSpace(*q.Contains) == "" {
				continue
			}
			keyP := b.placeholder()
			b.args = append(b.args, key)
			pattern := "%" + escapeLikePattern(*q.Contains) + "%"
			p := b.placeholder()
			b.args = append(b.args, pattern)
			b.whereClauses = append(b.whereClauses,
				"(custom_fields->>"+keyP+") ILIKE "+p)
		}
	}
}

// customFieldNumericExpr returns a SQL expression that reads the
// custom_fields JSONB text value under keyP (a bound $N placeholder holding
// the field key) and safely casts it to numeric, yielding NULL instead of
// erroring the whole query when the stored value isn't a valid number.
// custom_fields has no write-time validation against the field's declared
// type (any JSON value is accepted on task create/update), and a field
// definition can be deleted and recreated with the same field_key but a
// different type — either way, a task can end up with a stray/invalid value
// under a "numeric" field's key. A bare ::numeric cast on such a row aborts
// the entire query with a Postgres error instead of just excluding that row,
// so the cast is guarded by a regex check first.
func customFieldNumericExpr(keyP string) string {
	return "(CASE WHEN custom_fields->>" + keyP + " ~ '^-?[0-9]+(\\.[0-9]+)?$' THEN (custom_fields->>" + keyP + ")::numeric END)"
}

// customFieldDateExpr is the date-typed counterpart of customFieldNumericExpr.
// The web app stores a picked date as "YYYY-MM-DDT00:00:00Z", API clients may
// send a bare "YYYY-MM-DD"; both name the calendar day in the first 10 characters.
func customFieldDateExpr(keyP string) string {
	return "(CASE WHEN custom_fields->>" + keyP + " ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}(T.*)?$' THEN left(custom_fields->>" + keyP + ", 10)::date END)"
}

// escapeLikePattern escapes the LIKE/ILIKE wildcard characters (% and _) and
// the backslash escape character itself, so free-text search input is matched
// literally instead of as a glob pattern.
func escapeLikePattern(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "%", `\%`)
	s = strings.ReplaceAll(s, "_", `\_`)
	return s
}

// applyTaskSort returns the FROM/JOIN extension and ORDER BY clause.
// When view_position is used, it also returns a modified SELECT cols string.
func applyTaskSort(sort taskdom.TaskSort, b *queryBuilder) (fromClause, orderByClause, selectCols string) {
	selectCols = "tasks." + strings.ReplaceAll(taskCols, "\n\t", "\n\ttasks.")
	fromClause = "FROM tasks"

	switch sort.By {
	case "view_position":
		if sort.ViewID != nil {
			p := b.placeholder()
			b.args = append(b.args, sort.ViewID.String())
			fromClause = "FROM tasks LEFT JOIN view_task_positions vtp ON vtp.task_id = tasks.id AND vtp.view_id = " + p
			selectCols += ", vtp.position AS vtp_position"
		}
		orderByClause = "vtp.position ASC NULLS LAST, tasks.created_at ASC, tasks.id ASC"
	case "importance":
		orderByClause = "importance DESC, created_at ASC, id ASC"
	case "title":
		orderByClause = "title ASC, created_at ASC, id ASC"
	case "story_points":
		orderByClause = "story_points DESC NULLS LAST, created_at ASC, id ASC"
	case "start_date":
		orderByClause = "start_date ASC NULLS LAST, created_at ASC, id ASC"
	case "due_date":
		orderByClause = "due_date ASC NULLS LAST, created_at ASC, id ASC"
	default:
		if sort.By != "" && sort.CFType != "" {
			orderByClause = buildCFOrderBy(sort, b)
		} else {
			orderByClause = "created_at ASC, id ASC"
		}
	}
	return
}

func buildCFOrderBy(sort taskdom.TaskSort, b *queryBuilder) string {
	switch sort.CFType {
	case "number":
		p := b.placeholder()
		b.args = append(b.args, sort.By)
		return customFieldNumericExpr(p) + " ASC NULLS LAST, created_at ASC, id ASC"
	case "date":
		p := b.placeholder()
		b.args = append(b.args, sort.By)
		return customFieldDateExpr(p) + " ASC NULLS LAST, created_at ASC, id ASC"
	case "select":
		if len(sort.CFOpts) == 0 {
			return "created_at ASC, id ASC"
		}
		caseSQL, caseArgs := buildCFSelectCaseSQL(sort.By, sort.CFOpts, b)
		_ = caseArgs
		return caseSQL + " ASC, created_at ASC, id ASC"
	}
	return "created_at ASC, id ASC"
}

// buildCFSelectCaseSQL builds a parameterized CASE expression for select CF ordering.
func buildCFSelectCaseSQL(key string, opts []string, b *queryBuilder) (string, []interface{}) {
	keyP := b.placeholder()
	b.args = append(b.args, key)
	sql := "CASE custom_fields->>" + keyP
	for i, opt := range opts {
		p := b.placeholder()
		b.args = append(b.args, opt)
		sql += fmt.Sprintf(" WHEN %s THEN %d", p, i)
	}
	sql += " ELSE 9999 END"
	return sql, nil
}

// applyCursorWhere adds the keyset-pagination WHERE predicate.
func applyCursorWhere(b *queryBuilder, cur *taskdom.TaskCursor, sort taskdom.TaskSort) {
	ca := cur.CreatedAt.UTC()
	id := cur.ID

	switch cur.SortBy {
	case "view_position":
		if cur.SortNumVal != nil {
			pos := *cur.SortNumVal
			p1 := b.placeholder()
			b.args = append(b.args, pos)
			p2 := b.placeholder()
			b.args = append(b.args, pos)
			p3 := b.placeholder()
			b.args = append(b.args, ca)
			p4 := b.placeholder()
			b.args = append(b.args, id)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf(
				"(vtp.position > %s OR (vtp.position = %s AND (tasks.created_at, tasks.id) > (%s, %s)) OR vtp.position IS NULL)",
				p1, p2, p3, p4))
		} else {
			p1 := b.placeholder()
			b.args = append(b.args, ca)
			p2 := b.placeholder()
			b.args = append(b.args, id)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf("(vtp.position IS NULL AND (tasks.created_at, tasks.id) > (%s, %s))", p1, p2))
		}
	case "importance":
		imp := int64(*cur.SortNumVal)
		p1 := b.placeholder()
		b.args = append(b.args, imp)
		p2 := b.placeholder()
		b.args = append(b.args, imp)
		p3 := b.placeholder()
		b.args = append(b.args, ca)
		p4 := b.placeholder()
		b.args = append(b.args, id)
		b.whereClauses = append(b.whereClauses, fmt.Sprintf("(importance < %s OR (importance = %s AND (created_at, id) > (%s, %s)))", p1, p2, p3, p4))
	case "title":
		t := *cur.SortStrVal
		p1 := b.placeholder()
		b.args = append(b.args, t)
		p2 := b.placeholder()
		b.args = append(b.args, t)
		p3 := b.placeholder()
		b.args = append(b.args, ca)
		p4 := b.placeholder()
		b.args = append(b.args, id)
		b.whereClauses = append(b.whereClauses, fmt.Sprintf("(title > %s OR (title = %s AND (created_at, id) > (%s, %s)))", p1, p2, p3, p4))
	case "story_points":
		if cur.SortNumVal != nil {
			sp := int64(*cur.SortNumVal)
			p1 := b.placeholder()
			b.args = append(b.args, sp)
			p2 := b.placeholder()
			b.args = append(b.args, sp)
			p3 := b.placeholder()
			b.args = append(b.args, ca)
			p4 := b.placeholder()
			b.args = append(b.args, id)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf("(story_points < %s OR (story_points = %s AND (created_at, id) > (%s, %s)) OR story_points IS NULL)", p1, p2, p3, p4))
		} else {
			p1 := b.placeholder()
			b.args = append(b.args, ca)
			p2 := b.placeholder()
			b.args = append(b.args, id)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf("(story_points IS NULL AND (created_at, id) > (%s, %s))", p1, p2))
		}
	case "start_date":
		if cur.SortTimeVal != nil {
			d := *cur.SortTimeVal
			p1 := b.placeholder()
			b.args = append(b.args, d)
			p2 := b.placeholder()
			b.args = append(b.args, d)
			p3 := b.placeholder()
			b.args = append(b.args, ca)
			p4 := b.placeholder()
			b.args = append(b.args, id)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf("(start_date > %s::date OR (start_date = %s::date AND (created_at, id) > (%s, %s)) OR start_date IS NULL)", p1, p2, p3, p4))
		} else {
			p1 := b.placeholder()
			b.args = append(b.args, ca)
			p2 := b.placeholder()
			b.args = append(b.args, id)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf("(start_date IS NULL AND (created_at, id) > (%s, %s))", p1, p2))
		}
	case "due_date":
		if cur.SortTimeVal != nil {
			d := *cur.SortTimeVal
			p1 := b.placeholder()
			b.args = append(b.args, d)
			p2 := b.placeholder()
			b.args = append(b.args, d)
			p3 := b.placeholder()
			b.args = append(b.args, ca)
			p4 := b.placeholder()
			b.args = append(b.args, id)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf("(due_date > %s::date OR (due_date = %s::date AND (created_at, id) > (%s, %s)) OR due_date IS NULL)", p1, p2, p3, p4))
		} else {
			p1 := b.placeholder()
			b.args = append(b.args, ca)
			p2 := b.placeholder()
			b.args = append(b.args, id)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf("(due_date IS NULL AND (created_at, id) > (%s, %s))", p1, p2))
		}
	default:
		if cur.SortBy != "" && sort.CFType != "" {
			applyCFCursorWhere(b, cur, sort, ca, id)
			return
		}
		p1 := b.placeholder()
		b.args = append(b.args, ca)
		p2 := b.placeholder()
		b.args = append(b.args, id)
		b.whereClauses = append(b.whereClauses, fmt.Sprintf("((created_at, id) > (%s, %s))", p1, p2))
	}
}

// applyCFCursorWhere builds the keyset WHERE predicate for custom-field sorts.
func applyCFCursorWhere(b *queryBuilder, cur *taskdom.TaskCursor, sort taskdom.TaskSort, ca interface{}, id string) {
	switch sort.CFType {
	case "number":
		if cur.SortNumVal != nil {
			v := *cur.SortNumVal
			keyP := b.placeholder()
			b.args = append(b.args, sort.By)
			vP := b.placeholder()
			b.args = append(b.args, v)
			keyP2 := b.placeholder()
			b.args = append(b.args, sort.By)
			vP2 := b.placeholder()
			b.args = append(b.args, v)
			caP := b.placeholder()
			b.args = append(b.args, ca)
			idP := b.placeholder()
			b.args = append(b.args, id)
			keyP3 := b.placeholder()
			b.args = append(b.args, sort.By)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf(
				"(%s > %s OR (%s = %s AND (created_at, id) > (%s, %s)) OR custom_fields->>%s IS NULL)",
				customFieldNumericExpr(keyP), vP, customFieldNumericExpr(keyP2), vP2, caP, idP, keyP3))
		} else {
			keyP := b.placeholder()
			b.args = append(b.args, sort.By)
			caP := b.placeholder()
			b.args = append(b.args, ca)
			idP := b.placeholder()
			b.args = append(b.args, id)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf("(custom_fields->>%s IS NULL AND (created_at, id) > (%s, %s))", keyP, caP, idP))
		}
	case "date":
		if cur.SortTimeVal != nil {
			d := *cur.SortTimeVal
			keyP := b.placeholder()
			b.args = append(b.args, sort.By)
			dP := b.placeholder()
			b.args = append(b.args, d)
			keyP2 := b.placeholder()
			b.args = append(b.args, sort.By)
			dP2 := b.placeholder()
			b.args = append(b.args, d)
			caP := b.placeholder()
			b.args = append(b.args, ca)
			idP := b.placeholder()
			b.args = append(b.args, id)
			keyP3 := b.placeholder()
			b.args = append(b.args, sort.By)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf(
				"(%s > %s::date OR (%s = %s::date AND (created_at, id) > (%s, %s)) OR custom_fields->>%s IS NULL)",
				customFieldDateExpr(keyP), dP, customFieldDateExpr(keyP2), dP2, caP, idP, keyP3))
		} else {
			keyP := b.placeholder()
			b.args = append(b.args, sort.By)
			caP := b.placeholder()
			b.args = append(b.args, ca)
			idP := b.placeholder()
			b.args = append(b.args, id)
			b.whereClauses = append(b.whereClauses, fmt.Sprintf("(custom_fields->>%s IS NULL AND (created_at, id) > (%s, %s))", keyP, caP, idP))
		}
	case "select":
		curIdx := 9999
		if cur.SortStrVal != nil {
			for i, opt := range sort.CFOpts {
				if opt == *cur.SortStrVal {
					curIdx = i
					break
				}
			}
		}
		caseSQL1, _ := buildCFSelectCaseSQL(sort.By, sort.CFOpts, b)
		curIdxP := b.placeholder()
		b.args = append(b.args, curIdx)
		caseSQL2, _ := buildCFSelectCaseSQL(sort.By, sort.CFOpts, b)
		curIdxP2 := b.placeholder()
		b.args = append(b.args, curIdx)
		caP := b.placeholder()
		b.args = append(b.args, ca)
		idP := b.placeholder()
		b.args = append(b.args, id)
		b.whereClauses = append(b.whereClauses, fmt.Sprintf(
			"((%s) > %s OR ((%s) = %s AND (created_at, id) > (%s, %s)))",
			caseSQL1, curIdxP, caseSQL2, curIdxP2, caP, idP))
	default:
		p1 := b.placeholder()
		b.args = append(b.args, ca)
		p2 := b.placeholder()
		b.args = append(b.args, id)
		b.whereClauses = append(b.whereClauses, fmt.Sprintf("((created_at, id) > (%s, %s))", p1, p2))
	}
}

// ListChildTasks returns every task whose parent_task_id is parentTaskID —
// a thin convenience wrapper around ListTasks for callers (e.g. the
// automation engine's "children" retarget) that just want "this task's
// children" without building a full TaskFilter. Capped at 200 like the
// frontend's own subtask fetch (apps/web's listSubtasks) — no further
// pagination, same existing limitation, not a new one.
func (r *TaskRepository) ListChildTasks(ctx context.Context, projectID, parentTaskID uuid.UUID) ([]*taskdom.Task, error) {
	tasks, _, err := r.ListTasks(ctx, projectID, taskdom.TaskFilter{ParentTaskID: &parentTaskID}, 200, taskdom.TaskSort{})
	return tasks, err
}

// ListTasks returns a page of tasks with optional filter.
func (r *TaskRepository) ListTasks(ctx context.Context, projectID uuid.UUID, filter taskdom.TaskFilter, limit int, sort taskdom.TaskSort) ([]*taskdom.Task, bool, error) {
	b := newQueryBuilder()

	// Base fixed args
	pidP := b.placeholder()
	b.args = append(b.args, projectID.String())
	baseWhere := "tasks.project_id = " + pidP + " AND tasks.deleted_at IS NULL"

	// Apply sort first (it may add a JOIN arg for view_id)
	fromClause, orderByClause, selectCols := applyTaskSort(sort, b)

	// Apply filters
	applyTaskFilter(b, filter)
	if none, err := applyTaskScope(ctx, b); err != nil {
		return nil, false, err
	} else if none {
		return []*taskdom.Task{}, false, nil
	}

	// Apply cursor
	if filter.CursorAfter != nil {
		cur, err := taskdom.DecodeTaskCursor(*filter.CursorAfter)
		if err != nil {
			return nil, false, err
		}
		applyCursorWhere(b, cur, sort)
	}

	limitP := b.placeholder()
	b.args = append(b.args, limit+1)

	whereSQL := baseWhere
	if len(b.whereClauses) > 0 {
		whereSQL += " AND " + strings.Join(b.whereClauses, " AND ")
	}

	query := fmt.Sprintf(`SELECT %s %s WHERE %s ORDER BY %s LIMIT %s`, selectCols, fromClause, whereSQL, orderByClause, limitP)

	if sort.By == "view_position" && sort.ViewID != nil {
		var rows []taskWithPositionRow
		if err := r.db.SelectContext(ctx, &rows, query, b.args...); err != nil {
			return nil, false, fmt.Errorf("task repo: list (view_position): %w", err)
		}
		hasMore := len(rows) > limit
		if hasMore {
			rows = rows[:limit]
		}
		tasks := make([]*taskdom.Task, 0, len(rows))
		for i := range rows {
			rec := rows[i].asTaskRecord()
			t, err := toTaskEntity(&rec)
			if err != nil {
				return nil, false, err
			}
			t.ViewPosition = rows[i].VTPPosition
			tasks = append(tasks, t)
		}
		if err := r.attachAssigneeIDs(ctx, tasks); err != nil {
			return nil, false, err
		}
		if err := r.attachSubtaskCounts(ctx, tasks); err != nil {
			return nil, false, err
		}
		return tasks, hasMore, nil
	}

	var records []taskRecord
	if err := r.db.SelectContext(ctx, &records, query, b.args...); err != nil {
		return nil, false, fmt.Errorf("task repo: list: %w", err)
	}

	hasMore := len(records) > limit
	if hasMore {
		records = records[:limit]
	}

	tasks := make([]*taskdom.Task, 0, len(records))
	for i := range records {
		t, err := toTaskEntity(&records[i])
		if err != nil {
			return nil, false, err
		}
		tasks = append(tasks, t)
	}
	if err := r.attachAssigneeIDs(ctx, tasks); err != nil {
		return nil, false, err
	}
	if err := r.attachSubtaskCounts(ctx, tasks); err != nil {
		return nil, false, err
	}
	return tasks, hasMore, nil
}

// ListAssignedTasks returns open (non-done) tasks assigned to any of
// memberIDs, ordered by importance descending then created_at ascending.
// member_id already scopes each task_assignees row to a single project (via
// project_members), so unlike ListTasks this needs no project_id filter —
// the caller resolves memberIDs from whichever projects it wants included.
func (r *TaskRepository) ListAssignedTasks(ctx context.Context, memberIDs []uuid.UUID, limit int, cursorAfter *string) ([]*taskdom.Task, bool, error) {
	if len(memberIDs) == 0 {
		return nil, false, nil
	}

	b := newQueryBuilder()

	memberPlaceholders := make([]string, len(memberIDs))
	for i, id := range memberIDs {
		memberPlaceholders[i] = fmt.Sprintf("$%d", b.idx)
		b.args = append(b.args, id.String())
		b.idx++
	}
	baseWhere := "tasks.deleted_at IS NULL" +
		" AND EXISTS (SELECT 1 FROM task_assignees ta WHERE ta.task_id = tasks.id AND ta.member_id IN (" + strings.Join(memberPlaceholders, ",") + "))" +
		" AND NOT EXISTS (SELECT 1 FROM task_statuses ts WHERE ts.id = tasks.status_id AND ts.category = 'done')"

	// The list spans projects, so the caller's IAM scope is one predicate per
	// project, OR-ed: a project without one is not listed.
	clause, none, err := projectScopesSQL(ctx, "task", taskScopeColumns, "tasks.project_id", b)
	if err != nil {
		return nil, false, err
	}
	if none {
		return []*taskdom.Task{}, false, nil
	}
	if clause != "" {
		baseWhere += " AND " + clause
	}

	sort := taskdom.TaskSort{By: "importance"}
	fromClause, orderByClause, selectCols := applyTaskSort(sort, b)

	if cursorAfter != nil {
		cur, err := taskdom.DecodeTaskCursor(*cursorAfter)
		if err != nil {
			return nil, false, err
		}
		applyCursorWhere(b, cur, sort)
	}

	limitP := b.placeholder()
	b.args = append(b.args, limit+1)

	whereSQL := baseWhere
	if len(b.whereClauses) > 0 {
		whereSQL += " AND " + strings.Join(b.whereClauses, " AND ")
	}

	query := fmt.Sprintf(`SELECT %s %s WHERE %s ORDER BY %s LIMIT %s`, selectCols, fromClause, whereSQL, orderByClause, limitP)

	var records []taskRecord
	if err := r.db.SelectContext(ctx, &records, query, b.args...); err != nil {
		return nil, false, fmt.Errorf("task repo: list assigned: %w", err)
	}

	hasMore := len(records) > limit
	if hasMore {
		records = records[:limit]
	}

	tasks := make([]*taskdom.Task, 0, len(records))
	for i := range records {
		t, err := toTaskEntity(&records[i])
		if err != nil {
			return nil, false, err
		}
		tasks = append(tasks, t)
	}
	if err := r.attachAssigneeIDs(ctx, tasks); err != nil {
		return nil, false, err
	}
	return tasks, hasMore, nil
}

// ListWaitingTasks returns open (non-done) tasks in any of projectIDs,
// ordered by updated_at ascending (least recently active first) then id —
// "waiting" defined pragmatically as no recent activity. Fetches limit+1 rows
// to detect has_more; intentionally no keyset cursor in v1, the home page
// widget shows at most `limit` items (see taskdom.Repository docs).
func (r *TaskRepository) ListWaitingTasks(ctx context.Context, projectIDs []uuid.UUID, limit int) ([]*taskdom.Task, bool, error) {
	if len(projectIDs) == 0 {
		return nil, false, nil
	}

	b := newQueryBuilder()
	b.addInClause("tasks.project_id", uuidSliceToStrSlice(projectIDs))

	baseWhere := "tasks.deleted_at IS NULL" +
		" AND NOT EXISTS (SELECT 1 FROM task_statuses ts WHERE ts.id = tasks.status_id AND ts.category = 'done')"

	// The list spans projects, so the caller's IAM scope is one predicate per
	// project, OR-ed: a project without one is not listed.
	clause, none, err := projectScopesSQL(ctx, "task", taskScopeColumns, "tasks.project_id", b)
	if err != nil {
		return nil, false, err
	}
	if none {
		return []*taskdom.Task{}, false, nil
	}
	if clause != "" {
		baseWhere += " AND " + clause
	}

	limitP := b.placeholder()
	b.args = append(b.args, limit+1)

	whereSQL := baseWhere
	if len(b.whereClauses) > 0 {
		whereSQL += " AND " + strings.Join(b.whereClauses, " AND ")
	}

	selectCols := "tasks." + strings.ReplaceAll(taskCols, "\n	", "\n	tasks.")
	query := fmt.Sprintf(`SELECT %s FROM tasks WHERE %s ORDER BY tasks.updated_at ASC, tasks.id ASC LIMIT %s`,
		selectCols, whereSQL, limitP)

	var records []taskRecord
	if err := r.db.SelectContext(ctx, &records, query, b.args...); err != nil {
		return nil, false, fmt.Errorf("task repo: list waiting: %w", err)
	}

	hasMore := len(records) > limit
	if hasMore {
		records = records[:limit]
	}

	tasks := make([]*taskdom.Task, 0, len(records))
	for i := range records {
		t, err := toTaskEntity(&records[i])
		if err != nil {
			return nil, false, err
		}
		tasks = append(tasks, t)
	}
	if err := r.attachAssigneeIDs(ctx, tasks); err != nil {
		return nil, false, err
	}
	return tasks, hasMore, nil
}

// CountTasks returns the total number of tasks matching filter for a project.
func (r *TaskRepository) CountTasks(ctx context.Context, projectID uuid.UUID, filter taskdom.TaskFilter) (int64, error) {
	b := newQueryBuilder()

	pidP := b.placeholder()
	b.args = append(b.args, projectID.String())
	baseWhere := "project_id = " + pidP + " AND deleted_at IS NULL"

	applyTaskFilter(b, filter)
	if none, err := applyTaskScope(ctx, b); err != nil {
		return 0, err
	} else if none {
		return 0, nil
	}

	whereSQL := baseWhere
	if len(b.whereClauses) > 0 {
		whereSQL += " AND " + strings.Join(b.whereClauses, " AND ")
	}

	var count int64
	if err := r.db.GetContext(ctx, &count, `SELECT COUNT(*) FROM tasks WHERE `+whereSQL, b.args...); err != nil {
		return 0, fmt.Errorf("task repo: count: %w", err)
	}
	return count, nil
}

// CountOpenTasksByProjects returns the number of non-done tasks across all of
// projectIDs in a single query — the cross-project equivalent of calling
// CountTasks once per project, used by the home page's workspace stats
// widget to avoid an N-query fan-out. The INNER JOIN to task_statuses
// intentionally excludes tasks with no status assigned (status_id NULL),
// matching CountTasks' status_id-IN-clause semantics for a single project.
func (r *TaskRepository) CountOpenTasksByProjects(ctx context.Context, projectIDs []uuid.UUID) (int64, error) {
	if len(projectIDs) == 0 {
		return 0, nil
	}

	b := newQueryBuilder()
	b.addInClause("tasks.project_id", uuidSliceToStrSlice(projectIDs))

	// The caller's task scope of each project, when one is attached, applies
	// inside the count: a project without a scope, or whose scope allows no
	// task, contributes nothing.
	clause, none, err := projectScopesSQL(ctx, "task", taskScopeColumns, "tasks.project_id", b)
	if err != nil {
		return 0, fmt.Errorf("task repo: count open tasks by projects: %w", err)
	}
	if none {
		return 0, nil
	}
	if clause != "" {
		b.whereClauses = append(b.whereClauses, clause)
	}

	query := `
		SELECT COUNT(*) FROM tasks
		JOIN task_statuses ts ON ts.id = tasks.status_id
		WHERE tasks.deleted_at IS NULL AND ts.category != 'done' AND ` +
		strings.Join(b.whereClauses, " AND ")

	var count int64
	if err := r.db.GetContext(ctx, &count, query, b.args...); err != nil {
		return 0, fmt.Errorf("task repo: count open tasks by projects: %w", err)
	}
	return count, nil
}

// CountOpenTasksPerProject returns the number of open tasks of each project in
// projectIDs, counted as CountOpenTasksByProjects counts them; a project with
// none is not in the map. It applies no task scope: ask only for projects whose
// tasks the caller may all read.
func (r *TaskRepository) CountOpenTasksPerProject(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]int64, error) {
	counts := make(map[uuid.UUID]int64, len(projectIDs))
	if len(projectIDs) == 0 {
		return counts, nil
	}
	b := newQueryBuilder()
	b.addInClause("tasks.project_id", uuidSliceToStrSlice(projectIDs))
	var rows []struct {
		ProjectID uuid.UUID `db:"project_id"`
		Count     int64     `db:"count"`
	}
	if err := r.db.SelectContext(ctx, &rows, `
		SELECT tasks.project_id, COUNT(*) AS count FROM tasks
		JOIN task_statuses ts ON ts.id = tasks.status_id
		WHERE tasks.deleted_at IS NULL AND ts.category != 'done' AND `+
		strings.Join(b.whereClauses, " AND ")+`
		GROUP BY tasks.project_id`, b.args...); err != nil {
		return nil, fmt.Errorf("task repo: count open tasks per project: %w", err)
	}
	for _, row := range rows {
		counts[row.ProjectID] = row.Count
	}
	return counts, nil
}

// ListDistinctTags returns every distinct tag value used by any non-deleted
// task in the project, sorted alphabetically. tags is stored as a JSONB
// array of strings (see the tags column's containment filter above in
// applyTaskFilter), so jsonb_array_elements_text unnests it for DISTINCT.
//
// The caller's IAM task scope, when the handler attached one to ctx, narrows
// the tasks the tags are read from; with none attached (the auto-fill worker)
// every task in the project counts.
func (r *TaskRepository) ListDistinctTags(ctx context.Context, projectID uuid.UUID) ([]string, error) {
	b := newQueryBuilder()
	pidP := b.placeholder()
	b.args = append(b.args, projectID.String())
	if none, err := applyTaskScope(ctx, b); err != nil {
		return nil, err
	} else if none {
		return []string{}, nil
	}
	where := "project_id = " + pidP + " AND deleted_at IS NULL"
	if len(b.whereClauses) > 0 {
		where += " AND " + strings.Join(b.whereClauses, " AND ")
	}
	var tags []string
	query := `
		SELECT DISTINCT tag
		FROM tasks, LATERAL jsonb_array_elements_text(tags) AS tag
		WHERE ` + where + `
		ORDER BY tag ASC`
	if err := r.db.SelectContext(ctx, &tags, query, b.args...); err != nil {
		return nil, fmt.Errorf("task repo: list distinct tags: %w", err)
	}
	return tags, nil
}

// SumTaskField sums a numeric task field across all tasks matching filter.
func (r *TaskRepository) SumTaskField(ctx context.Context, projectID uuid.UUID, filter taskdom.TaskFilter, fieldKey string) (float64, error) {
	b := newQueryBuilder()

	pidP := b.placeholder()
	b.args = append(b.args, projectID.String())
	baseWhere := "project_id = " + pidP + " AND deleted_at IS NULL"

	applyTaskFilter(b, filter)
	if none, err := applyTaskScope(ctx, b); err != nil {
		return 0, err
	} else if none {
		return 0, nil
	}

	whereSQL := baseWhere
	if len(b.whereClauses) > 0 {
		whereSQL += " AND " + strings.Join(b.whereClauses, " AND ")
	}

	var sum float64
	var err error
	if fieldKey == "story_points" {
		err = r.db.GetContext(ctx, &sum, `SELECT COALESCE(SUM(story_points), 0) FROM tasks WHERE `+whereSQL, b.args...)
	} else {
		keyP := b.placeholder()
		b.args = append(b.args, fieldKey)
		err = r.db.GetContext(ctx, &sum, `SELECT COALESCE(SUM(`+customFieldNumericExpr(keyP)+`), 0) FROM tasks WHERE `+whereSQL, b.args...)
	}
	if err != nil {
		return 0, fmt.Errorf("task repo: sum field %q: %w", fieldKey, err)
	}
	return sum, nil
}

// FindTaskByID returns the task with the given ID (non-deleted).
func (r *TaskRepository) FindTaskByID(ctx context.Context, id uuid.UUID) (*taskdom.Task, error) {
	var rec taskRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+taskCols+` FROM tasks WHERE id = $1 AND deleted_at IS NULL`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, taskdom.ErrTaskNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("task repo: find by id: %w", err)
	}
	t, err := toTaskEntity(&rec)
	if err != nil {
		return nil, err
	}
	if err := r.attachAssigneeIDs(ctx, []*taskdom.Task{t}); err != nil {
		return nil, err
	}
	return t, nil
}

// FindTaskTitleByID returns only the title of a non-deleted task — a cheaper
// read than FindTaskByID (which pulls the full row, including the description
// JSONB, plus a second assignee query) for callers that need just the title,
// e.g. building a notification event payload. Returns ErrTaskNotFound when the
// task doesn't exist or is deleted.
func (r *TaskRepository) FindTaskTitleByID(ctx context.Context, id uuid.UUID) (string, error) {
	var title string
	err := r.db.GetContext(ctx, &title, `SELECT title FROM tasks WHERE id = $1 AND deleted_at IS NULL`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return "", taskdom.ErrTaskNotFound
	}
	if err != nil {
		return "", fmt.Errorf("task repo: find title by id: %w", err)
	}
	return title, nil
}

// FindTaskByNumber returns the task with the given project-scoped task number (non-deleted).
func (r *TaskRepository) FindTaskByNumber(ctx context.Context, projectID uuid.UUID, taskNumber int64) (*taskdom.Task, error) {
	var rec taskRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+taskCols+` FROM tasks WHERE project_id = $1 AND task_number = $2 AND deleted_at IS NULL`, projectID.String(), taskNumber)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, taskdom.ErrTaskNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("task repo: find by number: %w", err)
	}
	t, err := toTaskEntity(&rec)
	if err != nil {
		return nil, err
	}
	if err := r.attachAssigneeIDs(ctx, []*taskdom.Task{t}); err != nil {
		return nil, err
	}
	return t, nil
}

// FindTaskByKey returns the non-deleted task matching the given project task_id_prefix
// (case-insensitive) and project-scoped task_number.
func (r *TaskRepository) FindTaskByKey(ctx context.Context, prefix string, taskNumber int64) (*taskdom.Task, error) {
	var rec taskRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+taskCols+` FROM tasks WHERE id = (
		SELECT t.id
		FROM tasks t
		JOIN projects p ON p.id = t.project_id
		WHERE upper(p.task_id_prefix) = upper($1)
		  AND p.task_id_prefix <> ''
		  AND t.task_number = $2
		  AND t.deleted_at IS NULL
		  AND p.deleted_at IS NULL
	)`, prefix, taskNumber)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, taskdom.ErrTaskNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("task repo: find by key: %w", err)
	}
	t, err := toTaskEntity(&rec)
	if err != nil {
		return nil, err
	}
	if err := r.attachAssigneeIDs(ctx, []*taskdom.Task{t}); err != nil {
		return nil, err
	}
	return t, nil
}

// CreateTask persists a new task, assigning the next per-project task_number atomically.
func (r *TaskRepository) CreateTask(ctx context.Context, t *taskdom.Task) error {
	cf, err := json.Marshal(t.CustomFields)
	if err != nil {
		return fmt.Errorf("task repo: marshal custom_fields: %w", err)
	}
	tags := t.Tags
	if tags == nil {
		tags = []string{}
	}
	tagsJSON, err := json.Marshal(tags)
	if err != nil {
		return fmt.Errorf("task repo: marshal tags: %w", err)
	}

	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		// Atomically increment the per-project counter and retrieve its new value.
		var counter taskCounterRecord
		if err := tx.GetContext(ctx, &counter, `
			INSERT INTO task_counters (project_id, last_value)
			VALUES ($1, 1)
			ON CONFLICT (project_id) DO UPDATE
			  SET last_value = task_counters.last_value + 1
			RETURNING project_id, last_value`,
			t.ProjectID.String(),
		); err != nil {
			return fmt.Errorf("task repo: increment counter: %w", err)
		}
		t.TaskNumber = counter.LastValue

		_, err := tx.ExecContext(ctx, `
			INSERT INTO tasks (id, project_id, task_number, task_type_id, status_id, sprint_id, parent_task_id,
			  title, description, importance, story_points, reporter_id,
			  custom_fields, start_date, due_date, tags, created_at, updated_at, assignment_mode)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			t.ID.String(), t.ProjectID.String(), t.TaskNumber,
			uuidPtrToStrPtr(t.TaskTypeID), uuidPtrToStrPtr(t.StatusID),
			uuidPtrToStrPtr(t.SprintID), uuidPtrToStrPtr(t.ParentTaskID),
			t.Title, t.Description, t.Importance, t.StoryPoints,
			uuidPtrToStrPtr(t.ReporterID),
			cf, t.StartDate, t.DueDate, tagsJSON, t.CreatedAt, t.UpdatedAt,
			assignmentModeOrDefault(t.AssignmentMode),
		)
		if err != nil {
			return fmt.Errorf("task repo: create: %w", err)
		}
		t.Version = 1
		if err := insertTaskAssignees(ctx, tx, t.ID, t.AssigneeIDs); err != nil {
			return err
		}
		return nil
	})
}

// UpdateTask persists changes to an existing task.
func (r *TaskRepository) UpdateTask(ctx context.Context, t *taskdom.Task) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		return updateTaskTx(ctx, tx, t)
	})
}

// UpdateTaskFields implements taskdom.Repository — see its doc comment.
func (r *TaskRepository) UpdateTaskFields(ctx context.Context, t *taskdom.Task, fields []taskdom.TaskField, customFieldsPatch map[string]any) error {
	sets := []string{"updated_at=$1"}
	args := []any{t.UpdatedAt}
	add := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s=$%d", col, len(args)))
	}
	syncAssignees := false
	for _, f := range fields {
		switch f {
		case taskdom.TaskFieldTaskType:
			add("task_type_id", uuidPtrToStrPtr(t.TaskTypeID))
		case taskdom.TaskFieldStatus:
			add("status_id", uuidPtrToStrPtr(t.StatusID))
		case taskdom.TaskFieldSprint:
			add("sprint_id", uuidPtrToStrPtr(t.SprintID))
		case taskdom.TaskFieldParentTask:
			add("parent_task_id", uuidPtrToStrPtr(t.ParentTaskID))
		case taskdom.TaskFieldTitle:
			add("title", t.Title)
		case taskdom.TaskFieldDescription:
			add("description", t.Description)
		case taskdom.TaskFieldImportance:
			add("importance", t.Importance)
		case taskdom.TaskFieldStoryPoints:
			add("story_points", t.StoryPoints)
		case taskdom.TaskFieldReporter:
			add("reporter_id", uuidPtrToStrPtr(t.ReporterID))
		case taskdom.TaskFieldCustomFields:
			if customFieldsPatch == nil {
				customFieldsPatch = map[string]any{}
			}
			patch, err := json.Marshal(customFieldsPatch)
			if err != nil {
				return fmt.Errorf("task repo: marshal custom_fields: %w", err)
			}
			// Merged in SQL (jsonb ||) so keys this save didn't touch keep
			// whatever a concurrent save wrote.
			args = append(args, patch)
			sets = append(sets, fmt.Sprintf("custom_fields=COALESCE(custom_fields, '{}'::jsonb) || $%d::jsonb", len(args)))
		case taskdom.TaskFieldStartDate:
			add("start_date", t.StartDate)
		case taskdom.TaskFieldDueDate:
			add("due_date", t.DueDate)
		case taskdom.TaskFieldTags:
			tags := t.Tags
			if tags == nil {
				tags = []string{}
			}
			tagsJSON, err := json.Marshal(tags)
			if err != nil {
				return fmt.Errorf("task repo: marshal tags: %w", err)
			}
			add("tags", tagsJSON)
		case taskdom.TaskFieldAssignmentMode:
			add("assignment_mode", assignmentModeOrDefault(t.AssignmentMode))
		case taskdom.TaskFieldAssignees:
			syncAssignees = true
		default:
			return fmt.Errorf("task repo: unknown task field %q", f)
		}
	}
	args = append(args, t.ID.String())
	query := "UPDATE tasks SET " + strings.Join(sets, ", ") + fmt.Sprintf(" WHERE id=$%d AND deleted_at IS NULL", len(args))
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		// A save racing a soft-delete matches no live row.
		err := tx.QueryRowxContext(ctx, query+" RETURNING version", args...).Scan(&t.Version)
		if errors.Is(err, sql.ErrNoRows) {
			return taskdom.ErrTaskNotFound
		}
		if err != nil {
			return fmt.Errorf("task repo: update fields: %w", err)
		}
		if syncAssignees {
			return syncTaskAssignees(ctx, tx, t.ID, t.AssigneeIDs)
		}
		return nil
	})
}

// updateTaskTx performs UpdateTask's write against an already-open
// transaction — shared by UpdateTask (which opens its own, single-purpose
// transaction) and UpdateTaskAtomic (which reuses the transaction already
// holding its row lock, so the lock-acquiring read and this write commit
// together atomically).
func updateTaskTx(ctx context.Context, tx *sqlx.Tx, t *taskdom.Task) error {
	cf, err := json.Marshal(t.CustomFields)
	if err != nil {
		return fmt.Errorf("task repo: marshal custom_fields: %w", err)
	}
	tags := t.Tags
	if tags == nil {
		tags = []string{}
	}
	tagsJSON, err := json.Marshal(tags)
	if err != nil {
		return fmt.Errorf("task repo: marshal tags: %w", err)
	}
	// RETURNING version: the database bumps it, and the caller's task must
	// carry the new one (it becomes the snapshot realtime clients patch with).
	err = tx.QueryRowxContext(ctx, `
		UPDATE tasks SET
		  task_type_id=$1, status_id=$2, sprint_id=$3, parent_task_id=$4,
		  title=$5, description=$6, importance=$7, story_points=$8,
		  reporter_id=$9, custom_fields=$10,
		  start_date=$11, due_date=$12, tags=$13, updated_at=$14, assignment_mode=$15
		WHERE id=$16
		RETURNING version`,
		uuidPtrToStrPtr(t.TaskTypeID), uuidPtrToStrPtr(t.StatusID),
		uuidPtrToStrPtr(t.SprintID), uuidPtrToStrPtr(t.ParentTaskID),
		t.Title, t.Description, t.Importance, t.StoryPoints,
		uuidPtrToStrPtr(t.ReporterID),
		cf, t.StartDate, t.DueDate, tagsJSON, t.UpdatedAt,
		assignmentModeOrDefault(t.AssignmentMode), t.ID.String(),
	).Scan(&t.Version)
	if err != nil {
		return fmt.Errorf("task repo: update: %w", err)
	}
	return syncTaskAssignees(ctx, tx, t.ID, t.AssigneeIDs)
}

// UpdateTaskAtomic implements taskdom.Repository — see its doc comment. The
// SELECT ... FOR UPDATE locks id's row for the rest of the transaction, so
// any concurrent UpdateTask/UpdateTaskAtomic call for the same id blocks
// until this one commits or rolls back, instead of racing decide's read.
func (r *TaskRepository) UpdateTaskAtomic(ctx context.Context, id uuid.UUID, decide func(current *taskdom.Task) (*taskdom.Task, error)) (*taskdom.Task, error) {
	var result *taskdom.Task
	err := WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		var rec taskRecord
		err := tx.GetContext(ctx, &rec, `SELECT `+taskCols+` FROM tasks WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id.String())
		if errors.Is(err, sql.ErrNoRows) {
			return taskdom.ErrTaskNotFound
		}
		if err != nil {
			return fmt.Errorf("task repo: find by id for update: %w", err)
		}
		current, err := toTaskEntity(&rec)
		if err != nil {
			return err
		}
		// Reads r.db (its own connection, outside tx) rather than tx — safe
		// here specifically because every writer of task_assignees for this
		// task goes through UpdateTask/UpdateTaskAtomic, both of which touch
		// the now-locked tasks row in the same transaction as their
		// syncTaskAssignees call; nothing can have changed task_assignees
		// for this id without first taking the lock we're already holding.
		if err := r.attachAssigneeIDs(ctx, []*taskdom.Task{current}); err != nil {
			return err
		}

		next, err := decide(current)
		if err != nil {
			return err
		}
		if next == nil {
			result = current
			return nil
		}
		if err := updateTaskTx(ctx, tx, next); err != nil {
			return err
		}
		result = next
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// syncTaskAssignees reconciles task_assignees with wantIDs by removing only
// members no longer present and inserting only members newly present,
// leaving unchanged members' rows (and their assigned_at) untouched. A naive
// delete-all-then-reinsert would reset assigned_at for every assignee on
// every task update — including ones that don't touch assignees at all —
// which both loses assignment history and makes the assigned_at-ordered
// assignee list (used for e.g. "first assignee" swimlane grouping) shuffle
// nondeterministically after unrelated edits, since a bulk reinsert gives
// every row the same NOW() timestamp.
func syncTaskAssignees(ctx context.Context, tx *sqlx.Tx, taskID uuid.UUID, wantIDs []uuid.UUID) error {
	var currentIDStrs []string
	if err := tx.SelectContext(ctx, &currentIDStrs, `SELECT member_id FROM task_assignees WHERE task_id=$1`, taskID.String()); err != nil {
		return fmt.Errorf("task repo: update: read current assignees: %w", err)
	}
	current := make(map[string]struct{}, len(currentIDStrs))
	for _, id := range currentIDStrs {
		current[id] = struct{}{}
	}
	want := make(map[string]struct{}, len(wantIDs))
	for _, id := range wantIDs {
		want[id.String()] = struct{}{}
	}

	var toRemove []string
	for id := range current {
		if _, ok := want[id]; !ok {
			toRemove = append(toRemove, id)
		}
	}
	if len(toRemove) > 0 {
		placeholders := make([]string, len(toRemove))
		args := make([]interface{}, 0, len(toRemove)+1)
		args = append(args, taskID.String())
		for i, id := range toRemove {
			placeholders[i] = fmt.Sprintf("$%d", i+2)
			args = append(args, id)
		}
		query := `DELETE FROM task_assignees WHERE task_id=$1 AND member_id IN (` + strings.Join(placeholders, ",") + `)`
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("task repo: update: remove assignees: %w", err)
		}
	}

	var toAdd []uuid.UUID
	for _, id := range wantIDs {
		if _, ok := current[id.String()]; !ok {
			toAdd = append(toAdd, id)
		}
	}
	return insertTaskAssignees(ctx, tx, taskID, toAdd)
}

// insertTaskAssignees bulk-inserts task_assignees rows for taskID. No-op when
// memberIDs is empty. ON CONFLICT DO NOTHING guards against duplicate member
// IDs in the input (the PK is (task_id, member_id)).
func insertTaskAssignees(ctx context.Context, tx *sqlx.Tx, taskID uuid.UUID, memberIDs []uuid.UUID) error {
	if len(memberIDs) == 0 {
		return nil
	}
	valuePlaceholders := make([]string, len(memberIDs))
	args := make([]interface{}, 0, len(memberIDs)*2)
	for i, mid := range memberIDs {
		valuePlaceholders[i] = fmt.Sprintf("($%d,$%d)", i*2+1, i*2+2)
		args = append(args, taskID.String(), mid.String())
	}
	query := `INSERT INTO task_assignees (task_id, member_id) VALUES ` + strings.Join(valuePlaceholders, ",") + ` ON CONFLICT DO NOTHING`
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("task repo: insert assignees: %w", err)
	}
	return nil
}

// attachAssigneeIDs batch-loads task_assignees for tasks and sets each
// Task.AssigneeIDs in place, avoiding an N+1 query per task. tasks with no
// assignees get an empty (non-nil) slice.
func (r *TaskRepository) attachAssigneeIDs(ctx context.Context, tasks []*taskdom.Task) error {
	if len(tasks) == 0 {
		return nil
	}
	byID := make(map[string]*taskdom.Task, len(tasks))
	placeholders := make([]string, len(tasks))
	args := make([]interface{}, len(tasks))
	for i, t := range tasks {
		t.AssigneeIDs = []uuid.UUID{}
		id := t.ID.String()
		byID[id] = t
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}

	type assigneeRow struct {
		TaskID   string `db:"task_id"`
		MemberID string `db:"member_id"`
	}
	var rows []assigneeRow
	query := `SELECT task_id, member_id FROM task_assignees WHERE task_id IN (` +
		strings.Join(placeholders, ",") + `) ORDER BY assigned_at ASC, member_id ASC`
	if err := r.db.SelectContext(ctx, &rows, query, args...); err != nil {
		return fmt.Errorf("task repo: attach assignees: %w", err)
	}
	for _, row := range rows {
		t, ok := byID[row.TaskID]
		if !ok {
			continue
		}
		memberID, err := uuid.Parse(row.MemberID)
		if err != nil {
			continue
		}
		t.AssigneeIDs = append(t.AssigneeIDs, memberID)
	}
	return nil
}

// attachSubtaskCounts batch-loads the direct-child count and the done-child
// count (children whose status category is "done") for each task. Epics are
// included: the Timeline lists Epics and nests their children under them.
func (r *TaskRepository) attachSubtaskCounts(ctx context.Context, tasks []*taskdom.Task) error {
	if len(tasks) == 0 {
		return nil
	}
	byID := make(map[string]*taskdom.Task, len(tasks))
	placeholders := make([]string, len(tasks))
	args := make([]interface{}, len(tasks))
	for i, t := range tasks {
		id := t.ID.String()
		byID[id] = t
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}

	type countRow struct {
		ParentID string `db:"parent_task_id"`
		Total    int    `db:"total"`
		Done     int    `db:"done"`
	}
	var rows []countRow
	query := `SELECT c.parent_task_id AS parent_task_id, COUNT(*) AS total,
		COUNT(*) FILTER (WHERE s.category = 'done') AS done
		FROM tasks c
		JOIN tasks p ON p.id = c.parent_task_id AND p.project_id = c.project_id
		LEFT JOIN task_statuses s ON s.id = c.status_id
		WHERE c.deleted_at IS NULL AND c.parent_task_id IN (` + strings.Join(placeholders, ",") + `)
		GROUP BY c.parent_task_id`
	if err := r.db.SelectContext(ctx, &rows, query, args...); err != nil {
		return fmt.Errorf("task repo: attach subtask counts: %w", err)
	}
	for _, row := range rows {
		if t, ok := byID[row.ParentID]; ok {
			t.SubtaskCount = row.Total
			t.SubtaskDoneCount = row.Done
		}
	}
	return nil
}

// DeleteTask soft-deletes a task by setting deleted_at.
func (r *TaskRepository) DeleteTask(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `UPDATE tasks SET deleted_at=$1 WHERE id=$2 AND deleted_at IS NULL`, time.Now(), id.String())
	if err != nil {
		return fmt.Errorf("task repo: delete: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return taskdom.ErrTaskNotFound
	}
	return nil
}

// BulkMoveSprintTasks reassigns all non-done tasks that belong to sourceSprintID
// to targetSprintID (nil = backlog) in a single UPDATE statement, and returns
// those that are not deleted.
func (r *TaskRepository) BulkMoveSprintTasks(ctx context.Context, projectID, sourceSprintID uuid.UUID, targetSprintID *uuid.UUID) ([]*taskdom.Task, error) {
	var targetSprintStr *string
	if targetSprintID != nil {
		s := targetSprintID.String()
		targetSprintStr = &s
	}
	var moved []*taskdom.Task
	// In one transaction: were the tasks moved but not returned, nobody could
	// tell any more which ones they were.
	err := WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		var recs []taskRecord
		if err := tx.SelectContext(ctx, &recs, `
			WITH moved AS (
			  UPDATE tasks SET sprint_id=$1, updated_at=$2
			  WHERE project_id=$3 AND sprint_id=$4
			    AND (status_id IS NULL OR status_id NOT IN (
			      SELECT id FROM task_statuses WHERE project_id=$3 AND category=$5
			    ))
			  RETURNING *
			)
			SELECT `+taskCols+` FROM moved WHERE deleted_at IS NULL ORDER BY task_number`,
			targetSprintStr, time.Now(), projectID.String(), sourceSprintID.String(), string(taskdom.StatusCategoryDone),
		); err != nil {
			return err
		}
		var err error
		moved, err = r.toMovedTasks(ctx, recs)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("task repo: bulk move sprint tasks: %w", err)
	}
	return moved, nil
}

// toMovedTasks turns the rows that a transaction just took out of a sprint into
// tasks with their assignees. It reads those outside the transaction, as
// UpdateTaskAtomic does: the row locks keep them stable.
func (r *TaskRepository) toMovedTasks(ctx context.Context, recs []taskRecord) ([]*taskdom.Task, error) {
	tasks := make([]*taskdom.Task, 0, len(recs))
	for i := range recs {
		t, err := toTaskEntity(&recs[i])
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, r.attachAssigneeIDs(ctx, tasks)
}

// --- Entity converters ------------------------------------------------------

func toTaskTypeEntity(r *taskTypeRecord) *taskdom.TaskType {
	id, _ := uuid.Parse(r.ID)
	pid, _ := uuid.Parse(r.ProjectID)
	return &taskdom.TaskType{
		ID:          id,
		ProjectID:   pid,
		Name:        r.Name,
		Icon:        r.Icon,
		Color:       r.Color,
		Description: r.Description,
		IsDefault:   r.IsDefault,
		IsSystem:    r.IsSystem,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}

func toTaskStatusEntity(r *taskStatusRecord) *taskdom.TaskStatus {
	id, _ := uuid.Parse(r.ID)
	pid, _ := uuid.Parse(r.ProjectID)
	return &taskdom.TaskStatus{
		ID:        id,
		ProjectID: pid,
		Name:      r.Name,
		Color:     r.Color,
		Position:  r.Position,
		Category:  taskdom.StatusCategory(r.Category),
		IsDefault: r.IsDefault,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
}

// assignmentModeOrDefault defaults an empty AssignmentMode to "manual" —
// mirrors assignment_mode's own column-level DEFAULT 'manual' (migration
// 000062), so a Task built without explicitly setting AssignmentMode (e.g.
// existing service-layer code that predates this field) still round-trips a
// value satisfying the column's CHECK constraint instead of an empty string.
func assignmentModeOrDefault(mode string) string {
	if mode == "" {
		return "manual"
	}
	return mode
}

func toTaskEntity(r *taskRecord) (*taskdom.Task, error) {
	id, _ := uuid.Parse(r.ID)
	pid, _ := uuid.Parse(r.ProjectID)

	var cf map[string]any
	if len(r.CustomFields) > 0 {
		if err := json.Unmarshal(r.CustomFields, &cf); err != nil {
			return nil, fmt.Errorf("task repo: unmarshal custom_fields: %w", err)
		}
	}
	if cf == nil {
		cf = map[string]any{}
	}

	var tags []string
	if len(r.Tags) > 0 {
		if err := json.Unmarshal(r.Tags, &tags); err != nil {
			return nil, fmt.Errorf("task repo: unmarshal tags: %w", err)
		}
	}
	if tags == nil {
		tags = []string{}
	}

	var desc json.RawMessage
	if r.Description != nil {
		desc = *r.Description
	}

	return &taskdom.Task{
		ID:             id,
		ProjectID:      pid,
		TaskNumber:     r.TaskNumber,
		TaskTypeID:     strPtrToUUIDPtr(r.TaskTypeID),
		StatusID:       strPtrToUUIDPtr(r.StatusID),
		SprintID:       strPtrToUUIDPtr(r.SprintID),
		ParentTaskID:   strPtrToUUIDPtr(r.ParentTaskID),
		Title:          r.Title,
		Description:    desc,
		Importance:     r.Importance,
		StoryPoints:    r.StoryPoints,
		ReporterID:     strPtrToUUIDPtr(r.ReporterID),
		CustomFields:   cf,
		StartDate:      r.StartDate,
		DueDate:        r.DueDate,
		Tags:           tags,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
		DeletedAt:      r.DeletedAt,
		AssignmentMode: r.AssignmentMode,
		Version:        r.Version,
	}, nil
}

// --- Custom Field Definitions -----------------------------------------------

type customFieldDefinitionRecord struct {
	ID          string    `db:"id"`
	ProjectID   string    `db:"project_id"`
	FieldKey    string    `db:"field_key"`
	DisplayName string    `db:"display_name"`
	FieldType   string    `db:"field_type"`
	Options     []byte    `db:"options"`
	IsRequired  bool      `db:"is_required"`
	UseInSearch bool      `db:"use_in_search"`
	Rows        int       `db:"rows"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
}

const customFieldCols = `id, project_id, field_key, display_name, field_type, options, is_required, use_in_search, rows, created_at, updated_at`

// ListCustomFieldDefinitions returns all custom field definitions for a project ordered by display_name.
func (r *TaskRepository) ListCustomFieldDefinitions(ctx context.Context, projectID uuid.UUID) ([]*taskdom.CustomFieldDefinition, error) {
	var records []customFieldDefinitionRecord
	if err := r.db.SelectContext(ctx, &records, `SELECT `+customFieldCols+` FROM custom_field_definitions WHERE project_id = $1 ORDER BY display_name ASC`, projectID.String()); err != nil {
		return nil, fmt.Errorf("custom field repo: list: %w", err)
	}
	out := make([]*taskdom.CustomFieldDefinition, 0, len(records))
	for i := range records {
		f, err := toCustomFieldEntity(&records[i])
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// FindCustomFieldDefinitionByID returns the custom field definition with the given ID.
func (r *TaskRepository) FindCustomFieldDefinitionByID(ctx context.Context, id uuid.UUID) (*taskdom.CustomFieldDefinition, error) {
	var rec customFieldDefinitionRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+customFieldCols+` FROM custom_field_definitions WHERE id = $1`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, taskdom.ErrCustomFieldNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("custom field repo: find by id: %w", err)
	}
	return toCustomFieldEntity(&rec)
}

// CreateCustomFieldDefinition persists a new custom field definition.
func (r *TaskRepository) CreateCustomFieldDefinition(ctx context.Context, f *taskdom.CustomFieldDefinition) error {
	opts, err := marshalOptions(f.Options)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO custom_field_definitions (id, project_id, field_key, display_name, field_type, options, is_required, use_in_search, rows, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		f.ID.String(), f.ProjectID.String(), f.FieldKey, f.DisplayName,
		string(f.FieldType), opts, f.IsRequired, f.UseInSearch, f.Rows, f.CreatedAt, f.UpdatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return taskdom.ErrCustomFieldKeyTaken
		}
		return fmt.Errorf("custom field repo: create: %w", err)
	}
	return nil
}

// UpdateCustomFieldDefinition persists changes to an existing custom field definition.
func (r *TaskRepository) UpdateCustomFieldDefinition(ctx context.Context, f *taskdom.CustomFieldDefinition) error {
	opts, err := marshalOptions(f.Options)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		UPDATE custom_field_definitions SET display_name=$1, field_type=$2, options=$3, is_required=$4, use_in_search=$5, rows=$6, updated_at=$7
		WHERE id=$8`,
		f.DisplayName, string(f.FieldType), opts, f.IsRequired, f.UseInSearch, f.Rows, f.UpdatedAt, f.ID.String(),
	)
	if err != nil {
		return fmt.Errorf("custom field repo: update: %w", err)
	}
	return nil
}

// DeleteCustomFieldDefinition removes a custom field definition by ID and
// purges its value from every task in the project's custom_fields JSONB
// column. Without this, a deleted field's stray/stale values remain attached
// to tasks forever; if a new field is later created reusing the same
// field_key (e.g. because the display name is unchanged), it silently
// inherits data from the old, possibly incompatible, field type.
func (r *TaskRepository) DeleteCustomFieldDefinition(ctx context.Context, id uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		var deleted struct {
			ProjectID string `db:"project_id"`
			FieldKey  string `db:"field_key"`
		}
		err := tx.GetContext(ctx, &deleted,
			`DELETE FROM custom_field_definitions WHERE id = $1 RETURNING project_id, field_key`,
			id.String(),
		)
		if errors.Is(err, sql.ErrNoRows) {
			return taskdom.ErrCustomFieldNotFound
		}
		if err != nil {
			return fmt.Errorf("custom field repo: delete: %w", err)
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET custom_fields = custom_fields - $1 WHERE project_id = $2`,
			deleted.FieldKey, deleted.ProjectID,
		); err != nil {
			return fmt.Errorf("custom field repo: delete: purge task values: %w", err)
		}
		return nil
	})
}

// --- Jev autofill bookkeeping (taskdom.AutofillRepository) ------------------

// RecordUserSetFields records that fieldKeys were explicitly provided by a
// human on taskID — see taskdom.AutofillRepository's doc comment.
func (r *TaskRepository) RecordUserSetFields(ctx context.Context, taskID uuid.UUID, fieldKeys []string) error {
	if len(fieldKeys) == 0 {
		return nil
	}
	placeholders := make([]string, len(fieldKeys))
	args := make([]any, 0, len(fieldKeys)*2)
	for i, key := range fieldKeys {
		placeholders[i] = fmt.Sprintf("($%d,$%d)", i*2+1, i*2+2)
		args = append(args, taskID.String(), key)
	}
	query := `INSERT INTO task_field_sources (task_id, field_key) VALUES ` + strings.Join(placeholders, ",") + ` ON CONFLICT DO NOTHING`
	if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("task repo: record user set fields: %w", err)
	}
	return nil
}

// ListUserSetFields returns the set of field keys previously recorded via
// RecordUserSetFields for taskID.
func (r *TaskRepository) ListUserSetFields(ctx context.Context, taskID uuid.UUID) (map[string]bool, error) {
	var keys []string
	if err := r.db.SelectContext(ctx, &keys, `SELECT field_key FROM task_field_sources WHERE task_id = $1`, taskID.String()); err != nil {
		return nil, fmt.Errorf("task repo: list user set fields: %w", err)
	}
	out := make(map[string]bool, len(keys))
	for _, k := range keys {
		out[k] = true
	}
	return out, nil
}

// IsTaskAutofilled reports whether the autofill pass has already run for taskID.
func (r *TaskRepository) IsTaskAutofilled(ctx context.Context, taskID uuid.UUID) (bool, error) {
	var autofilled bool
	err := r.db.GetContext(ctx, &autofilled, `SELECT jev_autofilled_at IS NOT NULL FROM tasks WHERE id = $1`, taskID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return false, taskdom.ErrTaskNotFound
	}
	if err != nil {
		return false, fmt.Errorf("task repo: is task autofilled: %w", err)
	}
	return autofilled, nil
}

// MarkTaskAutofilled records that the autofill pass has run for taskID —
// idempotent, and a no-op (0 rows affected, no error) if already marked.
func (r *TaskRepository) MarkTaskAutofilled(ctx context.Context, taskID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE tasks SET jev_autofilled_at = now() WHERE id = $1 AND jev_autofilled_at IS NULL`, taskID.String()); err != nil {
		return fmt.Errorf("task repo: mark task autofilled: %w", err)
	}
	return nil
}

func toCustomFieldEntity(r *customFieldDefinitionRecord) (*taskdom.CustomFieldDefinition, error) {
	id, _ := uuid.Parse(r.ID)
	pid, _ := uuid.Parse(r.ProjectID)

	opts, err := unmarshalCustomFieldOptions(r.Options)
	if err != nil {
		return nil, fmt.Errorf("custom field repo: unmarshal options: %w", err)
	}

	return &taskdom.CustomFieldDefinition{
		ID:          id,
		ProjectID:   pid,
		FieldKey:    r.FieldKey,
		DisplayName: r.DisplayName,
		FieldType:   taskdom.FieldType(r.FieldType),
		Options:     opts,
		IsRequired:  r.IsRequired,
		UseInSearch: r.UseInSearch,
		Rows:        r.Rows,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}, nil
}

// unmarshalCustomFieldOptions parses the options JSONB column into
// CustomFieldOption structs, tolerating rows still holding the pre-000050
// plain-string element shape (e.g. ["Web","iOS"]) rather than the current
// {"value":...,"color":...} objects. 000050 backfills every row at boot,
// but during a rolling deploy an old-code replica can still write the
// legacy shape after a new-code replica has already migrated the table —
// unmarshaling straight into []CustomFieldOption would then fail on that
// row's plain string elements. Each element that isn't already a
// {value,color} object is coerced to CustomFieldOption{Value: <string>}.
func unmarshalCustomFieldOptions(raw []byte) ([]taskdom.CustomFieldOption, error) {
	if len(raw) == 0 {
		return []taskdom.CustomFieldOption{}, nil
	}
	var rawElems []json.RawMessage
	if err := json.Unmarshal(raw, &rawElems); err != nil {
		return nil, err
	}
	opts := make([]taskdom.CustomFieldOption, len(rawElems))
	for i, elem := range rawElems {
		var opt taskdom.CustomFieldOption
		if err := json.Unmarshal(elem, &opt); err == nil {
			opts[i] = opt
			continue
		}
		var legacyValue string
		if err := json.Unmarshal(elem, &legacyValue); err != nil {
			return nil, err
		}
		opts[i] = taskdom.CustomFieldOption{Value: legacyValue}
	}
	return opts, nil
}

func marshalOptions(opts []taskdom.CustomFieldOption) ([]byte, error) {
	if opts == nil {
		opts = []taskdom.CustomFieldOption{}
	}
	b, err := json.Marshal(opts)
	if err != nil {
		return nil, fmt.Errorf("custom field repo: marshal options: %w", err)
	}
	return b, nil
}

// --- helpers ----------------------------------------------------------------

func uuidSliceToStrSlice(ids []uuid.UUID) []string {
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = id.String()
	}
	return s
}

func uuidPtrToStrPtr(u *uuid.UUID) *string {
	if u == nil {
		return nil
	}
	s := u.String()
	return &s
}

func strPtrToUUIDPtr(s *string) *uuid.UUID {
	if s == nil {
		return nil
	}
	u, err := uuid.Parse(*s)
	if err != nil {
		return nil
	}
	return &u
}
