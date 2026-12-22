package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	initiativedom "github.com/Paca-AI/api/internal/domain/initiative"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// InitiativeRepository implements initiativedom.Repository.
type InitiativeRepository struct {
	db    *sqlx.DB
	tasks *TaskRepository
}

var _ initiativedom.Repository = (*InitiativeRepository)(nil)

// NewInitiativeRepository returns a repository over db.
func NewInitiativeRepository(db *sqlx.DB) *InitiativeRepository {
	return &InitiativeRepository{db: db, tasks: NewTaskRepository(db)}
}

type initiativeRecord struct {
	ID              string           `db:"id"`
	Title           string           `db:"title"`
	Description     *json.RawMessage `db:"description"`
	Status          string           `db:"status"`
	Importance      int              `db:"importance"`
	OwnerID         *string          `db:"owner_id"`
	OwnerName       *string          `db:"owner_name"`
	StartDate       *time.Time       `db:"start_date"`
	TargetDate      *time.Time       `db:"target_date"`
	MetricName      *string          `db:"metric_name"`
	MetricUnit      *string          `db:"metric_unit"`
	MetricBaseline  *float64         `db:"metric_baseline"`
	MetricTarget    *float64         `db:"metric_target"`
	MetricCurrent   *float64         `db:"metric_current"`
	MetricUpdatedAt *time.Time       `db:"metric_updated_at"`
	CreatedBy       *string          `db:"created_by"`
	CreatedAt       time.Time        `db:"created_at"`
	UpdatedAt       time.Time        `db:"updated_at"`
}

const initiativeSelect = `SELECT i.id, i.title, i.description, i.status, i.importance,
	i.owner_id, a.name AS owner_name, i.start_date, i.target_date,
	i.metric_name, i.metric_unit, i.metric_baseline, i.metric_target,
	i.metric_current, i.metric_updated_at, i.created_by, i.created_at, i.updated_at
	FROM initiatives i LEFT JOIN accounts a ON a.id = i.owner_id
	WHERE i.deleted_at IS NULL`

func (r *initiativeRecord) entity() *initiativedom.Initiative {
	id, _ := uuid.Parse(r.ID)
	out := &initiativedom.Initiative{
		ID:         id,
		Title:      r.Title,
		Status:     initiativedom.Status(r.Status),
		Importance: r.Importance,
		StartDate:  r.StartDate,
		TargetDate: r.TargetDate,
		Metric: initiativedom.Metric{
			Name: r.MetricName, Unit: r.MetricUnit, Baseline: r.MetricBaseline,
			Target: r.MetricTarget, Current: r.MetricCurrent, UpdatedAt: r.MetricUpdatedAt,
		},
		CreatedBy: strPtrToUUIDPtr(r.CreatedBy),
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
	if r.Description != nil {
		out.Description = *r.Description
	}
	if ownerID := strPtrToUUIDPtr(r.OwnerID); ownerID != nil {
		out.Owner = &initiativedom.Owner{ID: *ownerID}
		if r.OwnerName != nil {
			out.Owner.Name = *r.OwnerName
		}
	}
	return out
}

// ListForTask walks up the readable part of the task tree. UNION ends a
// parent cycle. Keeping the task row even when no link is visible lets us
// distinguish an empty list from a missing task in the same snapshot.
func (r *InitiativeRepository) ListForTask(ctx context.Context, projectID, taskID uuid.UUID) ([]initiativedom.TaskInitiative, error) {
	args := &argList{}
	task := args.addArg(taskID.String())
	project := args.addArg(projectID.String())
	visible, err := visibleTaskSQL(ctx, args)
	if err != nil {
		return nil, err
	}
	scope, none, err := scopeSQL(ctx, "initiative", initiativeScopeColumns, args)
	if err != nil {
		return nil, err
	}
	if none {
		scope = "FALSE"
	} else if scope == "" {
		scope = "TRUE"
	}
	live := "tasks.project_id = " + project + " AND tasks.deleted_at IS NULL AND (" + visible + ")"
	query := `WITH RECURSIVE lineage(id, parent_task_id) AS (
			SELECT tasks.id, tasks.parent_task_id FROM tasks
			  JOIN projects p ON p.id = tasks.project_id AND p.deleted_at IS NULL
			 WHERE tasks.id = ` + task + ` AND ` + live + `
			UNION
			SELECT tasks.id, tasks.parent_task_id FROM tasks
			  JOIN lineage l ON tasks.id = l.parent_task_id
			 WHERE ` + live + `
		)
		SELECT i.id, i.title, bool_and(l.id <> ` + task + `) AS inherited
		  FROM lineage l
		  LEFT JOIN initiative_tasks it ON it.task_id = l.id
		  LEFT JOIN initiatives i ON i.id = it.initiative_id AND i.deleted_at IS NULL AND (` + scope + `)
		 GROUP BY i.id
		 ORDER BY inherited, i.title, i.id`
	var rows []struct {
		ID        *uuid.UUID
		Title     *string
		Inherited bool
	}
	if err := r.db.SelectContext(ctx, &rows, query, args.args...); err != nil {
		return nil, fmt.Errorf("initiative repo: list for task: %w", err)
	}
	if len(rows) == 0 {
		return nil, taskdom.ErrTaskNotFound
	}
	items := make([]initiativedom.TaskInitiative, 0, len(rows))
	for _, row := range rows {
		if row.ID != nil {
			items = append(items, initiativedom.TaskInitiative{ID: *row.ID, Title: *row.Title, Inherited: row.Inherited})
		}
	}
	return items, nil
}

// List returns live initiatives, newest first.
func (r *InitiativeRepository) List(ctx context.Context, filter initiativedom.Filter, after *initiativedom.Cursor, limit int) ([]*initiativedom.Initiative, bool, error) {
	args := &argList{}
	query := initiativeSelect
	scope, none, err := scopeSQL(ctx, "initiative", initiativeScopeColumns, args)
	if err != nil {
		return nil, false, fmt.Errorf("initiative repo: list: %w", err)
	}
	if none {
		return []*initiativedom.Initiative{}, false, nil
	}
	if scope != "" {
		query += " AND " + scope
	}
	if len(filter.Statuses) > 0 {
		ph := make([]string, len(filter.Statuses))
		for i, s := range filter.Statuses {
			ph[i] = args.addArg(string(s))
		}
		query += " AND i.status IN (" + strings.Join(ph, ",") + ")"
	}
	if filter.OwnerID != nil {
		query += " AND i.owner_id = " + args.addArg(filter.OwnerID.String())
	}
	if after != nil {
		at := args.addArg(after.At)
		query += " AND (i.created_at, i.id) < (" + at + ", " + args.addArg(after.ID.String()) + ")"
	}
	query += " ORDER BY i.created_at DESC, i.id DESC LIMIT " + args.addArg(limit+1)

	var records []initiativeRecord
	if err := r.db.SelectContext(ctx, &records, query, args.args...); err != nil {
		return nil, false, fmt.Errorf("initiative repo: list: %w", err)
	}
	hasMore := len(records) > limit
	if hasMore {
		records = records[:limit]
	}
	out := make([]*initiativedom.Initiative, len(records))
	for i := range records {
		out[i] = records[i].entity()
	}
	return out, hasMore, nil
}

// FindByID returns one live initiative.
func (r *InitiativeRepository) FindByID(ctx context.Context, id uuid.UUID) (*initiativedom.Initiative, error) {
	var rec initiativeRecord
	err := r.db.GetContext(ctx, &rec, initiativeSelect+" AND i.id = $1", id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, initiativedom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("initiative repo: find: %w", err)
	}
	return rec.entity(), nil
}

func initiativeValues(in *initiativedom.Initiative) []any {
	var description, ownerID *string
	if len(in.Description) > 0 && string(in.Description) != "null" {
		s := string(in.Description)
		description = &s
	}
	if in.Owner != nil {
		ownerID = uuidPtrToStrPtr(&in.Owner.ID)
	}
	return []any{
		in.ID.String(), in.Title, description, string(in.Status), in.Importance, ownerID,
		in.StartDate, in.TargetDate, in.Metric.Name, in.Metric.Unit, in.Metric.Baseline,
		in.Metric.Target, in.Metric.Current, in.Metric.UpdatedAt, in.UpdatedAt,
	}
}

// Create inserts a new initiative.
func (r *InitiativeRepository) Create(ctx context.Context, in *initiativedom.Initiative) error {
	args := append(initiativeValues(in), uuidPtrToStrPtr(in.CreatedBy), in.CreatedAt)
	_, err := r.db.ExecContext(ctx, `INSERT INTO initiatives
		(id, title, description, status, importance, owner_id, start_date, target_date,
		 metric_name, metric_unit, metric_baseline, metric_target, metric_current,
		 metric_updated_at, updated_at, created_by, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, args...)
	if err != nil {
		return fmt.Errorf("initiative repo: create: %w", err)
	}
	return nil
}

// Update applies a change to a live initiative while holding its row lock.
func (r *InitiativeRepository) Update(ctx context.Context, id uuid.UUID, apply func(*initiativedom.Initiative) error) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		var rec initiativeRecord
		err := tx.GetContext(ctx, &rec, initiativeSelect+" AND i.id = $1 FOR UPDATE OF i", id.String())
		if errors.Is(err, sql.ErrNoRows) {
			return initiativedom.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("initiative repo: lock: %w", err)
		}
		in := rec.entity()
		if err := apply(in); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE initiatives SET
			title=$2, description=$3, status=$4, importance=$5, owner_id=$6, start_date=$7,
			target_date=$8, metric_name=$9, metric_unit=$10, metric_baseline=$11,
			metric_target=$12, metric_current=$13, metric_updated_at=$14, updated_at=$15
			WHERE id=$1`, initiativeValues(in)...); err != nil {
			return fmt.Errorf("initiative repo: update: %w", err)
		}
		return nil
	})
}

// lockInitiative takes the row lock of a live initiative for the rest of tx.
// Every change to its links takes it, so that adding a task and removing its
// project cannot interleave.
func lockInitiative(ctx context.Context, tx *sqlx.Tx, id uuid.UUID) error {
	var locked string
	err := tx.GetContext(ctx, &locked,
		`SELECT id FROM initiatives WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return initiativedom.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("initiative repo: lock: %w", err)
	}
	return nil
}

// Delete soft-deletes a live initiative.
func (r *InitiativeRepository) Delete(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE initiatives SET deleted_at = NOW(), updated_at = NOW() WHERE id = $1 AND deleted_at IS NULL`, id.String())
	if err != nil {
		return fmt.Errorf("initiative repo: delete: %w", err)
	}
	return requireRow(res, initiativedom.ErrNotFound)
}

func requireRow(res sql.Result, missing error) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("initiative repo: rows affected: %w", err)
	}
	if n == 0 {
		return missing
	}
	return nil
}

// OwnerExists reports whether id is a live account.
func (r *InitiativeRepository) OwnerExists(ctx context.Context, id uuid.UUID) (bool, error) {
	var ok bool
	err := r.db.GetContext(ctx, &ok,
		`SELECT EXISTS (SELECT 1 FROM accounts WHERE id = $1 AND deleted_at IS NULL)`, id.String())
	if err != nil {
		return false, fmt.Errorf("initiative repo: owner: %w", err)
	}
	return ok, nil
}

// inList binds ids and returns their placeholders, comma-separated.
func inList(args *argList, ids []uuid.UUID) string {
	ph := make([]string, len(ids))
	for i, id := range ids {
		ph[i] = args.addArg(id.String())
	}
	return strings.Join(ph, ",")
}

// ProjectIDs returns the live participating projects of the initiatives.
func (r *InitiativeRepository) ProjectIDs(ctx context.Context, initiativeIDs []uuid.UUID) ([]uuid.UUID, error) {
	if len(initiativeIDs) == 0 {
		return nil, nil
	}
	args := &argList{}
	query := `SELECT DISTINCT ip.project_id FROM initiative_projects ip
		JOIN projects p ON p.id = ip.project_id AND p.deleted_at IS NULL
		WHERE ip.initiative_id IN (` + inList(args, initiativeIDs) + `)`
	var raw []string
	if err := r.db.SelectContext(ctx, &raw, query, args.args...); err != nil {
		return nil, fmt.Errorf("initiative repo: project ids: %w", err)
	}
	out := make([]uuid.UUID, 0, len(raw))
	for _, s := range raw {
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("initiative repo: project id: %w", err)
		}
		out = append(out, id)
	}
	return out, nil
}

// visibleTaskSQL is the boolean expression, over the table "tasks", of the
// tasks the scopes on ctx let the caller read.
func visibleTaskSQL(ctx context.Context, args *argList) (string, error) {
	clause, none, err := projectScopesSQL(ctx, "task", taskScopeColumns, "tasks.project_id", args)
	switch {
	case err != nil:
		return "", err
	case none:
		return "FALSE", nil
	case clause == "":
		return "TRUE", nil
	}
	return clause, nil
}

// leafTaskSQL keeps the tasks with no live subtask. It is decided on the full
// tree, before any scope, so what a caller may see never turns an epic into a
// leaf. A subtask belongs to its parent's project here as everywhere else: a
// legacy cross-project parent link is ignored.
const leafTaskSQL = `NOT EXISTS (SELECT 1 FROM tasks child
	WHERE child.parent_task_id = tasks.id AND child.project_id = tasks.project_id
	  AND child.deleted_at IS NULL)`

const doneTaskSQL = `EXISTS (SELECT 1 FROM task_statuses ts
	WHERE ts.id = tasks.status_id AND ts.category = 'done')`

// Work returns the progress of each initiative's linked work.
func (r *InitiativeRepository) Work(ctx context.Context, initiativeIDs []uuid.UUID) (map[uuid.UUID]initiativedom.Work, error) {
	out := make(map[uuid.UUID]initiativedom.Work, len(initiativeIDs))
	if len(initiativeIDs) == 0 {
		return out, nil
	}
	counts, hidden, err := r.leafCounts(ctx, initiativeIDs)
	if err != nil {
		return nil, err
	}
	if err := r.hiddenLinks(ctx, initiativeIDs, hidden); err != nil {
		return nil, err
	}

	args := &argList{}
	query := `SELECT ip.initiative_id, p.id AS project_id, p.name, p.task_id_prefix
		FROM initiative_projects ip
		JOIN projects p ON p.id = ip.project_id AND p.deleted_at IS NULL
		WHERE ip.initiative_id IN (` + inList(args, initiativeIDs) + `)
		ORDER BY LOWER(p.name), p.id`
	var projects []struct {
		InitiativeID uuid.UUID `db:"initiative_id"`
		ProjectID    uuid.UUID `db:"project_id"`
		Name         string    `db:"name"`
		TaskIDPrefix string    `db:"task_id_prefix"`
	}
	if err := r.db.SelectContext(ctx, &projects, query, args.args...); err != nil {
		return nil, fmt.Errorf("initiative repo: participating projects: %w", err)
	}

	for _, id := range initiativeIDs {
		out[id] = initiativedom.Work{Projects: []initiativedom.ProjectWork{}, Partial: hidden[id]}
	}
	// A project the caller may read no task of is left out: not even its name
	// is returned.
	scopes, scoped := iam.ProjectScopesFrom(ctx, "task")
	for _, p := range projects {
		if scoped {
			if n, ok := scopes[p.ProjectID.String()]; !ok || n.DeniesAll() {
				continue
			}
		}
		work := out[p.InitiativeID]
		c := counts[[2]uuid.UUID{p.InitiativeID, p.ProjectID}]
		work.Projects = append(work.Projects, initiativedom.ProjectWork{
			ProjectID: p.ProjectID, Name: p.Name, TaskIDPrefix: p.TaskIDPrefix,
			Total: c.total, Done: c.done,
		})
		work.Total += c.total
		work.Done += c.done
		out[p.InitiativeID] = work
	}
	return out, nil
}

type taskCount struct{ total, done int }

// leafCounts counts, per initiative and project, the readable leaf tasks under
// the directly linked ones, and reports which initiatives have unreadable ones.
func (r *InitiativeRepository) leafCounts(ctx context.Context, initiativeIDs []uuid.UUID) (map[[2]uuid.UUID]taskCount, map[uuid.UUID]bool, error) {
	args := &argList{}
	ids := inList(args, initiativeIDs)
	visible, err := visibleTaskSQL(ctx, args)
	if err != nil {
		return nil, nil, err
	}
	// UNION removes a task linked both directly and through its parent, and
	// ends parent cycles.
	query := `WITH RECURSIVE linked(initiative_id, id, pid) AS (
			SELECT it.initiative_id, t.id, t.project_id FROM initiative_tasks it
			  JOIN tasks t ON t.id = it.task_id AND t.deleted_at IS NULL
			 WHERE it.initiative_id IN (` + ids + `)
			UNION
			SELECT linked.initiative_id, c.id, c.project_id FROM tasks c
			  JOIN linked ON c.parent_task_id = linked.id AND c.project_id = linked.pid
			 WHERE c.deleted_at IS NULL
		), leaves AS (
			SELECT linked.initiative_id, tasks.project_id,
			       ` + doneTaskSQL + ` AS done, COALESCE(` + visible + `, FALSE) AS visible
			  FROM linked
			  JOIN tasks ON tasks.id = linked.id
			  JOIN projects p ON p.id = tasks.project_id AND p.deleted_at IS NULL
			 WHERE ` + leafTaskSQL + `
		)
		SELECT initiative_id, project_id,
		       COUNT(*) FILTER (WHERE visible)          AS total,
		       COUNT(*) FILTER (WHERE visible AND done) AS done,
		       BOOL_OR(NOT visible)                     AS hidden
		  FROM leaves GROUP BY initiative_id, project_id`
	var rows []struct {
		InitiativeID uuid.UUID `db:"initiative_id"`
		ProjectID    uuid.UUID `db:"project_id"`
		Total        int       `db:"total"`
		Done         int       `db:"done"`
		Hidden       bool      `db:"hidden"`
	}
	if err := r.db.SelectContext(ctx, &rows, query, args.args...); err != nil {
		return nil, nil, fmt.Errorf("initiative repo: work: %w", err)
	}
	counts := make(map[[2]uuid.UUID]taskCount, len(rows))
	hidden := map[uuid.UUID]bool{}
	for _, row := range rows {
		counts[[2]uuid.UUID{row.InitiativeID, row.ProjectID}] = taskCount{row.Total, row.Done}
		if row.Hidden {
			hidden[row.InitiativeID] = true
		}
	}
	return counts, hidden, nil
}

// hiddenLinks marks the initiatives with a directly linked task the caller may
// not read (an epic can be hidden while its subtasks are not).
func (r *InitiativeRepository) hiddenLinks(ctx context.Context, initiativeIDs []uuid.UUID, hidden map[uuid.UUID]bool) error {
	args := &argList{}
	ids := inList(args, initiativeIDs)
	visible, err := visibleTaskSQL(ctx, args)
	if err != nil {
		return err
	}
	query := `SELECT DISTINCT it.initiative_id FROM initiative_tasks it
		JOIN tasks ON tasks.id = it.task_id AND tasks.deleted_at IS NULL
		JOIN projects p ON p.id = tasks.project_id AND p.deleted_at IS NULL
		WHERE it.initiative_id IN (` + ids + `) AND NOT COALESCE(` + visible + `, FALSE)`
	var raw []uuid.UUID
	if err := r.db.SelectContext(ctx, &raw, query, args.args...); err != nil {
		return fmt.Errorf("initiative repo: hidden links: %w", err)
	}
	for _, id := range raw {
		hidden[id] = true
	}
	return nil
}

// AddProject makes a live project participate.
func (r *InitiativeRepository) AddProject(ctx context.Context, initiativeID, projectID uuid.UUID, by *uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := lockInitiative(ctx, tx, initiativeID); err != nil {
			return err
		}
		var ok bool
		if err := tx.GetContext(ctx, &ok,
			`SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1 AND deleted_at IS NULL)`, projectID.String()); err != nil {
			return fmt.Errorf("initiative repo: project: %w", err)
		}
		if !ok {
			return projectdom.ErrNotFound
		}
		return insertInitiativeProject(ctx, tx, initiativeID, projectID, by)
	})
}

func insertInitiativeProject(ctx context.Context, db sqlx.ExecerContext, initiativeID, projectID uuid.UUID, by *uuid.UUID) error {
	_, err := db.ExecContext(ctx, `INSERT INTO initiative_projects (initiative_id, project_id, created_by)
		VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, initiativeID.String(), projectID.String(), uuidPtrToStrPtr(by))
	if err != nil {
		return fmt.Errorf("initiative repo: add project: %w", err)
	}
	return nil
}

// RemoveProject drops the project and the links to its tasks.
func (r *InitiativeRepository) RemoveProject(ctx context.Context, initiativeID, projectID uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := lockInitiative(ctx, tx, initiativeID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM initiative_tasks
			WHERE initiative_id = $1 AND task_id IN (SELECT id FROM tasks WHERE project_id = $2)`,
			initiativeID.String(), projectID.String()); err != nil {
			return fmt.Errorf("initiative repo: remove project tasks: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM initiative_projects WHERE initiative_id = $1 AND project_id = $2`,
			initiativeID.String(), projectID.String()); err != nil {
			return fmt.Errorf("initiative repo: remove project: %w", err)
		}
		return nil
	})
}

// AddTask links a live task of projectID and adds the project.
func (r *InitiativeRepository) AddTask(ctx context.Context, initiativeID, projectID, taskID uuid.UUID, by *uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := lockInitiative(ctx, tx, initiativeID); err != nil {
			return err
		}
		var ok bool
		if err := tx.GetContext(ctx, &ok, `SELECT EXISTS (SELECT 1 FROM tasks t
			JOIN projects p ON p.id = t.project_id AND p.deleted_at IS NULL
			WHERE t.id = $1 AND t.project_id = $2 AND t.deleted_at IS NULL)`,
			taskID.String(), projectID.String()); err != nil {
			return fmt.Errorf("initiative repo: task: %w", err)
		}
		if !ok {
			return taskdom.ErrTaskNotFound
		}
		if err := insertInitiativeProject(ctx, tx, initiativeID, projectID, by); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO initiative_tasks (initiative_id, task_id, created_by)
			VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
			initiativeID.String(), taskID.String(), uuidPtrToStrPtr(by)); err != nil {
			return fmt.Errorf("initiative repo: add task: %w", err)
		}
		return nil
	})
}

// RemoveTask drops the link.
func (r *InitiativeRepository) RemoveTask(ctx context.Context, initiativeID, taskID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM initiative_tasks WHERE initiative_id = $1 AND task_id = $2`,
		initiativeID.String(), taskID.String())
	if err != nil {
		return fmt.Errorf("initiative repo: remove task: %w", err)
	}
	return nil
}

type linkedTaskRecord struct {
	taskRecord
	LinkedAt     time.Time `db:"linked_at"`
	TaskIDPrefix string    `db:"task_id_prefix"`
}

// ListTasks returns the readable directly linked tasks, oldest link first.
func (r *InitiativeRepository) ListTasks(ctx context.Context, initiativeID uuid.UUID, after *initiativedom.Cursor, limit int) ([]*initiativedom.LinkedTask, bool, error) {
	args := &argList{}
	where := "it.initiative_id = " + args.addArg(initiativeID.String())
	visible, err := visibleTaskSQL(ctx, args)
	if err != nil {
		return nil, false, err
	}
	where += " AND " + visible
	if after != nil {
		at := args.addArg(after.At)
		where += " AND (it.linked_at, tasks.id) > (" + at + ", " + args.addArg(after.ID.String()) + ")"
	}
	// The joined subqueries expose only names that no task column has, so
	// taskCols needs no qualifying.
	query := `SELECT ` + taskCols + `, linked_at, task_id_prefix
		FROM (SELECT initiative_id, task_id, created_at AS linked_at FROM initiative_tasks) it
		JOIN tasks ON tasks.id = it.task_id AND tasks.deleted_at IS NULL
		JOIN (SELECT id AS pid, task_id_prefix FROM projects WHERE deleted_at IS NULL) p ON p.pid = tasks.project_id
		WHERE ` + where + `
		ORDER BY it.linked_at, tasks.id LIMIT ` + args.addArg(limit+1)

	var records []linkedTaskRecord
	if err := r.db.SelectContext(ctx, &records, query, args.args...); err != nil {
		return nil, false, fmt.Errorf("initiative repo: list tasks: %w", err)
	}
	hasMore := len(records) > limit
	if hasMore {
		records = records[:limit]
	}
	out := make([]*initiativedom.LinkedTask, 0, len(records))
	tasks := make([]*taskdom.Task, 0, len(records))
	for i := range records {
		t, err := toTaskEntity(&records[i].taskRecord)
		if err != nil {
			return nil, false, err
		}
		tasks = append(tasks, t)
		out = append(out, &initiativedom.LinkedTask{Task: t, LinkedAt: records[i].LinkedAt, TaskIDPrefix: records[i].TaskIDPrefix})
	}
	if err := r.tasks.attachAssigneeIDs(ctx, tasks); err != nil {
		return nil, false, err
	}
	if err := r.attachSubtaskCounts(ctx, tasks); err != nil {
		return nil, false, err
	}
	if err := r.attachProgress(ctx, out); err != nil {
		return nil, false, err
	}
	return out, hasMore, nil
}

// attachSubtaskCounts fills each task's direct subtask counts. Unlike the task
// repository's, it counts only the subtasks the caller may read.
func (r *InitiativeRepository) attachSubtaskCounts(ctx context.Context, tasks []*taskdom.Task) error {
	if len(tasks) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(tasks))
	byID := make(map[uuid.UUID]*taskdom.Task, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
		byID[t.ID] = t
	}
	args := &argList{}
	parents := inList(args, ids)
	visible, err := visibleTaskSQL(ctx, args)
	if err != nil {
		return err
	}
	query := `SELECT tasks.parent_task_id AS parent_id,
		       COUNT(*) AS total,
		       COUNT(*) FILTER (WHERE ` + doneTaskSQL + `) AS done
		  FROM tasks
		  JOIN (SELECT id AS pid, project_id AS ppid FROM tasks) parent
		    ON parent.pid = tasks.parent_task_id AND parent.ppid = tasks.project_id
		 WHERE tasks.parent_task_id IN (` + parents + `) AND tasks.deleted_at IS NULL AND ` + visible + `
		 GROUP BY tasks.parent_task_id`
	var rows []struct {
		ParentID uuid.UUID `db:"parent_id"`
		Total    int       `db:"total"`
		Done     int       `db:"done"`
	}
	if err := r.db.SelectContext(ctx, &rows, query, args.args...); err != nil {
		return fmt.Errorf("initiative repo: subtask counts: %w", err)
	}
	for _, row := range rows {
		if t := byID[row.ParentID]; t != nil {
			t.SubtaskCount, t.SubtaskDoneCount = row.Total, row.Done
		}
	}
	return nil
}

// attachProgress fills each linked task's done/total over the readable leaf
// tasks under it.
func (r *InitiativeRepository) attachProgress(ctx context.Context, items []*initiativedom.LinkedTask) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(items))
	for i, it := range items {
		ids[i] = it.Task.ID
	}
	args := &argList{}
	roots := inList(args, ids)
	visible, err := visibleTaskSQL(ctx, args)
	if err != nil {
		return err
	}
	query := `WITH RECURSIVE tree(root_id, id, pid) AS (
			SELECT id, id, project_id FROM tasks WHERE id IN (` + roots + `)
			UNION
			SELECT tree.root_id, c.id, c.project_id FROM tasks c
			  JOIN tree ON c.parent_task_id = tree.id AND c.project_id = tree.pid
			 WHERE c.deleted_at IS NULL
		)
		SELECT tree.root_id,
		       COUNT(*) AS total,
		       COUNT(*) FILTER (WHERE ` + doneTaskSQL + `) AS done
		  FROM tree JOIN tasks ON tasks.id = tree.id
		 WHERE ` + leafTaskSQL + ` AND ` + visible + `
		 GROUP BY tree.root_id`
	var rows []struct {
		RootID uuid.UUID `db:"root_id"`
		Total  int       `db:"total"`
		Done   int       `db:"done"`
	}
	if err := r.db.SelectContext(ctx, &rows, query, args.args...); err != nil {
		return fmt.Errorf("initiative repo: task progress: %w", err)
	}
	byID := make(map[uuid.UUID]*initiativedom.LinkedTask, len(items))
	for _, it := range items {
		byID[it.Task.ID] = it
	}
	for _, row := range rows {
		if it := byID[row.RootID]; it != nil {
			it.Total, it.Done = row.Total, row.Done
		}
	}
	return nil
}
