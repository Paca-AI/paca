package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// The bulk forms of the task reads and writes: a fixed number of statements
// whatever the number of tasks. Ids travel as uuid[] parameters, rows to write
// as one JSON document.

// FindTaskProjectIDs implements taskdom.Repository.
func (r *TaskRepository) FindTaskProjectIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	var rows []struct {
		ID        uuid.UUID `db:"id"`
		ProjectID uuid.UUID `db:"project_id"`
	}
	if err := r.db.SelectContext(ctx, &rows,
		`SELECT id, project_id FROM tasks WHERE id = ANY($1::uuid[]) AND deleted_at IS NULL`, uuidStrings(ids)); err != nil {
		return nil, fmt.Errorf("task repo: find project ids: %w", err)
	}
	out := make(map[uuid.UUID]uuid.UUID, len(rows))
	for _, row := range rows {
		out[row.ID] = row.ProjectID
	}
	return out, nil
}

// DeleteTasks implements taskdom.Repository.
func (r *TaskRepository) DeleteTasks(ctx context.Context, projectID uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	var deleted []uuid.UUID
	if err := r.db.SelectContext(ctx, &deleted,
		`UPDATE tasks SET deleted_at = $1 WHERE id = ANY($2::uuid[]) AND project_id = $3 AND deleted_at IS NULL RETURNING id`,
		time.Now(), uuidStrings(ids), projectID.String()); err != nil {
		return nil, fmt.Errorf("task repo: delete many: %w", err)
	}
	return deleted, nil
}

// UpdateTasksAtomic implements taskdom.Repository.
func (r *TaskRepository) UpdateTasksAtomic(ctx context.Context, ids []uuid.UUID, decide func(current *taskdom.Task) (*taskdom.Task, error)) (map[uuid.UUID]error, error) {
	failed := map[uuid.UUID]error{}
	err := WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		var recs []taskRecord
		// Locked in id order, so two overlapping bulk saves cannot deadlock.
		if err := tx.SelectContext(ctx, &recs, `SELECT `+taskCols+` FROM tasks
			WHERE id = ANY($1::uuid[]) AND deleted_at IS NULL ORDER BY id FOR UPDATE`, uuidStrings(ids)); err != nil {
			return fmt.Errorf("task repo: lock tasks: %w", err)
		}
		current := make(map[uuid.UUID]*taskdom.Task, len(recs))
		tasks := make([]*taskdom.Task, 0, len(recs))
		for i := range recs {
			t, err := toTaskEntity(&recs[i])
			if err != nil {
				return err
			}
			current[t.ID] = t
			tasks = append(tasks, t)
		}
		// Outside tx, as in UpdateTaskAtomic: the row locks keep it stable.
		if err := r.attachAssigneeIDs(ctx, tasks); err != nil {
			return err
		}

		var writes []*taskdom.Task
		for _, id := range ids {
			t, ok := current[id]
			if !ok {
				failed[id] = taskdom.ErrTaskNotFound
				continue
			}
			next, err := decide(t)
			if err != nil {
				failed[id] = err
				continue
			}
			if next != nil {
				writes = append(writes, next)
			}
		}
		return updateTasksTx(ctx, tx, writes)
	})
	if err != nil {
		return nil, err
	}
	return failed, nil
}

// updateTasksTx is updateTaskTx for many tasks. It sets each task's new
// version on it.
func updateTasksTx(ctx context.Context, tx *sqlx.Tx, tasks []*taskdom.Task) error {
	if len(tasks) == 0 {
		return nil
	}
	rows := make([]map[string]any, len(tasks))
	ids := make([]string, len(tasks))
	type assignee struct {
		TaskID   string `json:"task_id"`
		MemberID string `json:"member_id"`
	}
	assignees := []assignee{}
	byID := make(map[uuid.UUID]*taskdom.Task, len(tasks))
	for i, t := range tasks {
		tags := t.Tags
		if tags == nil {
			tags = []string{}
		}
		custom := t.CustomFields
		if custom == nil {
			custom = map[string]any{} // the column is NOT NULL
		}
		description := t.Description
		if len(description) == 0 {
			description = nil
		}
		ids[i] = t.ID.String()
		byID[t.ID] = t
		rows[i] = map[string]any{
			"id":              t.ID.String(),
			"task_type_id":    uuidPtrToStrPtr(t.TaskTypeID),
			"status_id":       uuidPtrToStrPtr(t.StatusID),
			"sprint_id":       uuidPtrToStrPtr(t.SprintID),
			"parent_task_id":  uuidPtrToStrPtr(t.ParentTaskID),
			"title":           t.Title,
			"description":     description,
			"importance":      t.Importance,
			"story_points":    t.StoryPoints,
			"reporter_id":     uuidPtrToStrPtr(t.ReporterID),
			"custom_fields":   custom,
			"start_date":      t.StartDate,
			"due_date":        t.DueDate,
			"tags":            tags,
			"updated_at":      t.UpdatedAt,
			"assignment_mode": assignmentModeOrDefault(t.AssignmentMode),
		}
		for _, m := range t.AssigneeIDs {
			assignees = append(assignees, assignee{TaskID: t.ID.String(), MemberID: m.String()})
		}
	}
	doc, err := json.Marshal(rows)
	if err != nil {
		return fmt.Errorf("task repo: marshal tasks: %w", err)
	}
	// jsonb_populate_recordset gives every value its column's type.
	var versions []struct {
		ID      uuid.UUID `db:"id"`
		Version int64     `db:"version"`
	}
	if err := tx.SelectContext(ctx, &versions, `
		UPDATE tasks t SET
		  task_type_id=v.task_type_id, status_id=v.status_id, sprint_id=v.sprint_id, parent_task_id=v.parent_task_id,
		  title=v.title, description=v.description, importance=v.importance, story_points=v.story_points,
		  reporter_id=v.reporter_id, custom_fields=v.custom_fields,
		  start_date=v.start_date, due_date=v.due_date, tags=v.tags, updated_at=v.updated_at,
		  assignment_mode=v.assignment_mode
		FROM jsonb_populate_recordset(NULL::tasks, $1::jsonb) v
		WHERE t.id = v.id
		RETURNING t.id, t.version`, string(doc)); err != nil {
		return fmt.Errorf("task repo: update many: %w", err)
	}
	for _, v := range versions {
		if t := byID[v.ID]; t != nil {
			t.Version = v.Version
		}
	}

	links, err := json.Marshal(assignees)
	if err != nil {
		return fmt.Errorf("task repo: marshal assignees: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM task_assignees ta WHERE ta.task_id = ANY($1::uuid[]) AND NOT EXISTS (
			SELECT 1 FROM jsonb_populate_recordset(NULL::task_assignees, $2::jsonb) v
			WHERE v.task_id = ta.task_id AND v.member_id = ta.member_id)`, ids, string(links)); err != nil {
		return fmt.Errorf("task repo: remove assignees: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_assignees (task_id, member_id)
		SELECT task_id, member_id FROM jsonb_populate_recordset(NULL::task_assignees, $1::jsonb)
		ON CONFLICT DO NOTHING`, string(links)); err != nil {
		return fmt.Errorf("task repo: insert assignees: %w", err)
	}
	return nil
}

// RecordUserSetFieldsForTasks is RecordUserSetFields for many tasks.
func (r *TaskRepository) RecordUserSetFieldsForTasks(ctx context.Context, taskIDs []uuid.UUID, fieldKeys []string) error {
	if len(taskIDs) == 0 || len(fieldKeys) == 0 {
		return nil
	}
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO task_field_sources (task_id, field_key)
		SELECT t, k FROM unnest($1::uuid[]) t CROSS JOIN unnest($2::text[]) k
		ON CONFLICT DO NOTHING`, uuidStrings(taskIDs), fieldKeys); err != nil {
		return fmt.Errorf("task repo: record user set fields: %w", err)
	}
	return nil
}

// ListOpenBlockerNumbersByTask is ListOpenBlockerNumbers for many tasks. A
// task with no open blocker has no entry.
func (r *TaskLinkRepository) ListOpenBlockerNumbersByTask(ctx context.Context, taskIDs []uuid.UUID) (map[uuid.UUID][]int64, error) {
	var rows []struct {
		TaskID uuid.UUID `db:"target_task_id"`
		Number int64     `db:"task_number"`
	}
	if err := r.db.SelectContext(ctx, &rows, `
		SELECT l.target_task_id, t.task_number
		FROM task_links l
		JOIN tasks t ON t.id = l.source_task_id AND t.deleted_at IS NULL
		LEFT JOIN task_statuses s ON s.id = t.status_id
		WHERE l.target_task_id = ANY($1::uuid[])
		  AND l.link_type = 'blocks'
		  AND (s.category IS NULL OR s.category <> 'done')
		ORDER BY t.task_number`, uuidStrings(taskIDs)); err != nil {
		return nil, fmt.Errorf("task link repo: list open blockers: %w", err)
	}
	out := map[uuid.UUID][]int64{}
	for _, row := range rows {
		out[row.TaskID] = append(out[row.TaskID], row.Number)
	}
	return out, nil
}
