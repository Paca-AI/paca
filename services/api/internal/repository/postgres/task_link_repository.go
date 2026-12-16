package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// taskLinkRecord mirrors a row in the task_links table.
type taskLinkRecord struct {
	ID           string    `db:"id"`
	SourceTaskID string    `db:"source_task_id"`
	TargetTaskID string    `db:"target_task_id"`
	LinkType     string    `db:"link_type"`
	CreatedBy    *string   `db:"created_by"`
	CreatedAt    time.Time `db:"created_at"`
}

// taskLinkWithTaskRow is used for the join query that fetches linked task info.
type taskLinkWithTaskRow struct {
	// link columns
	ID           string    `db:"id"`
	SourceTaskID string    `db:"source_task_id"`
	TargetTaskID string    `db:"target_task_id"`
	LinkType     string    `db:"link_type"`
	CreatedBy    *string   `db:"created_by"`
	CreatedAt    time.Time `db:"created_at"`
	// linked task columns (the "other" side of the link)
	LinkedTaskID         string  `db:"linked_task_id"`
	LinkedTaskNumber     int64   `db:"linked_task_number"`
	LinkedTaskTitle      string  `db:"linked_task_title"`
	LinkedTaskStatusID   *string `db:"linked_task_status_id"`
	LinkedTaskTypeID     *string `db:"linked_task_type_id"`
	LinkedTaskImportance int     `db:"linked_task_importance"`
	// LinkedReadable is false when the caller's task scope hides the linked task;
	// the row then carries only the link and the task id.
	LinkedReadable bool `db:"linked_readable"`
	// perspective: "source" means the queried task is the source, "target" means it's the target
	Perspective string `db:"perspective"`
}

// TaskLinkRepository is the sqlx implementation of taskdom.TaskLinkRepository.
type TaskLinkRepository struct {
	db *sqlx.DB
}

// NewTaskLinkRepository returns a new TaskLinkRepository.
func NewTaskLinkRepository(db *sqlx.DB) *TaskLinkRepository {
	return &TaskLinkRepository{db: db}
}

// taskLinkSelect lists a task's links with the other task's summary. Every
// linked task is readable, so it suits callers outside the HTTP scope.
const taskLinkReadableAll = "TRUE"

const taskLinkSelect = `
		SELECT
		    ` + taskLinkReadableAll + ` AS linked_readable,
		    tl.id,
		    tl.source_task_id,
		    tl.target_task_id,
		    tl.link_type,
		    tl.created_by,
		    tl.created_at,
		    linked.id           AS linked_task_id,
		    linked.task_number  AS linked_task_number,
		    linked.title        AS linked_task_title,
		    linked.status_id    AS linked_task_status_id,
		    linked.task_type_id AS linked_task_type_id,
		    linked.importance   AS linked_task_importance,
		    CASE WHEN tl.source_task_id = $1 THEN 'source' ELSE 'target' END AS perspective
		FROM task_links tl
		JOIN tasks linked ON linked.id = CASE
		    WHEN tl.source_task_id = $1 THEN tl.target_task_id
		    ELSE tl.source_task_id
		END
		WHERE (tl.source_task_id = $1 OR tl.target_task_id = $1)
		  AND linked.deleted_at IS NULL`

func taskLinksFromRows(rows []taskLinkWithTaskRow) ([]*taskdom.TaskLink, error) {
	links := make([]*taskdom.TaskLink, 0, len(rows))
	for i := range rows {
		link, err := rows[i].toDomain()
		if err != nil {
			return nil, err
		}
		links = append(links, link)
	}
	return links, nil
}

// ListTaskLinks returns one page of the links where taskID is either source or
// target, ordered by (created_at, id) ascending. The total counts every link
// of the task whose other side is not deleted, readable or not.
func (r *TaskLinkRepository) ListTaskLinks(ctx context.Context, taskID uuid.UUID, cursorAfter *string, limit int) ([]*taskdom.TaskLink, bool, int, error) {
	if limit <= 0 {
		limit = 30
	}
	sink := &argList{args: []any{taskID.String()}}
	// The caller sees every link of a task it reads, but only the tasks its
	// scope allows; the other end of a link it may not read comes back as a
	// bare reference (see toDomain).
	readable := taskLinkReadableAll
	clause, none, err := scopeSQL(ctx, "task", taskScopeColumns, sink)
	if err != nil {
		return nil, false, 0, fmt.Errorf("task link repo: list links: %w", err)
	}
	if none {
		readable = "FALSE"
	} else if clause != "" {
		readable = `linked.id IN (SELECT tasks.id FROM tasks WHERE ` + clause + `)`
	}
	q := strings.Replace(taskLinkSelect, taskLinkReadableAll+" AS linked_readable", readable+" AS linked_readable", 1)
	var total int
	if err := r.db.GetContext(ctx, &total, `SELECT COUNT(*) FROM (`+q+`) l`, sink.args...); err != nil {
		return nil, false, 0, err
	}
	if cursorAfter != nil {
		at, id, err := taskdom.DecodeLinkCursor(*cursorAfter)
		if err != nil {
			return nil, false, 0, err
		}
		q += ` AND (tl.created_at, tl.id) > (` + sink.addArg(at) + `, ` + sink.addArg(id.String()) + `::uuid)`
	}
	q += ` ORDER BY tl.created_at ASC, tl.id ASC LIMIT ` + sink.addArg(limit+1)
	var rows []taskLinkWithTaskRow
	if err := r.db.SelectContext(ctx, &rows, q, sink.args...); err != nil {
		return nil, false, 0, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	links, err := taskLinksFromRows(rows)
	if err != nil {
		return nil, false, 0, err
	}
	if err := r.attachLinkedAssigneeIDs(ctx, links); err != nil {
		return nil, false, 0, err
	}
	return links, hasMore, total, nil
}

// ListAllTaskLinks returns every link where taskID is either source or target,
// oldest first. Not exposed over the API, so the linked tasks' assignees are
// not loaded.
func (r *TaskLinkRepository) ListAllTaskLinks(ctx context.Context, taskID uuid.UUID) ([]*taskdom.TaskLink, error) {
	var rows []taskLinkWithTaskRow
	if err := r.db.SelectContext(ctx, &rows, taskLinkSelect+` ORDER BY tl.created_at ASC, tl.id ASC`, taskID.String()); err != nil {
		return nil, err
	}
	return taskLinksFromRows(rows)
}

// attachLinkedAssigneeIDs batch-loads the assignees of the linked tasks.
func (r *TaskLinkRepository) attachLinkedAssigneeIDs(ctx context.Context, links []*taskdom.TaskLink) error {
	// Two links may point at the same task, so load each id once.
	unique := make(map[uuid.UUID]*taskdom.Task, len(links))
	list := make([]*taskdom.Task, 0, len(links))
	for _, l := range links {
		if l.LinkedTask.Restricted {
			continue
		}
		if _, ok := unique[l.LinkedTask.ID]; !ok {
			t := &taskdom.Task{ID: l.LinkedTask.ID}
			unique[t.ID] = t
			list = append(list, t)
		}
	}
	if err := NewTaskRepository(r.db).attachAssigneeIDs(ctx, list); err != nil {
		return err
	}
	for _, l := range links {
		if t, ok := unique[l.LinkedTask.ID]; ok && !l.LinkedTask.Restricted {
			l.LinkedTask.AssigneeIDs = t.AssigneeIDs
		}
	}
	return nil
}

// ListProjectTaskLinks returns one page of the project's links of linkType
// whose source and target are both live tasks, ordered by (created_at, id)
// ascending. When the context carries a task scope (see iam.WithScope), a link
// is listed only when the caller may read both of its tasks, filtered in the
// query, so the page never reveals a task the caller cannot see.
func (r *TaskLinkRepository) ListProjectTaskLinks(ctx context.Context, projectID uuid.UUID, linkType taskdom.LinkType, cursorAfter *string, limit int) ([]*taskdom.TaskLink, bool, error) {
	if limit <= 0 {
		limit = 100
	}
	sink := &argList{args: []any{projectID.String(), string(linkType)}}
	clause, none, err := scopeSQL(ctx, "task", taskScopeColumns, sink)
	if err != nil {
		return nil, false, fmt.Errorf("task link repo: list project links: %w", err)
	}
	if none {
		return []*taskdom.TaskLink{}, false, nil
	}
	scopeAnd := ""
	if clause != "" {
		scopeAnd = " AND " + clause
	}
	q := `
		WITH visible AS (
		    SELECT tasks.id FROM tasks
		    WHERE tasks.project_id = $1 AND tasks.deleted_at IS NULL` + scopeAnd + `
		)
		SELECT tl.id, tl.source_task_id, tl.target_task_id, tl.link_type, tl.created_by, tl.created_at
		FROM task_links tl
		JOIN visible src ON src.id = tl.source_task_id
		JOIN visible dst ON dst.id = tl.target_task_id
		WHERE tl.link_type = $2`
	if cursorAfter != nil {
		at, id, err := taskdom.DecodeLinkCursor(*cursorAfter)
		if err != nil {
			return nil, false, err
		}
		q += ` AND (tl.created_at, tl.id) > (` + sink.addArg(at) + `, ` + sink.addArg(id.String()) + `::uuid)`
	}
	q += ` ORDER BY tl.created_at ASC, tl.id ASC LIMIT ` + sink.addArg(limit+1)
	var records []taskLinkRecord
	if err := r.db.SelectContext(ctx, &records, q, sink.args...); err != nil {
		return nil, false, fmt.Errorf("task link repo: list project links: %w", err)
	}
	hasMore := len(records) > limit
	if hasMore {
		records = records[:limit]
	}
	links := make([]*taskdom.TaskLink, 0, len(records))
	for i := range records {
		link, err := records[i].toDomain()
		if err != nil {
			return nil, false, err
		}
		links = append(links, link)
	}
	return links, hasMore, nil
}

// FindTaskLinkByID returns a single link by primary key (no task join).
func (r *TaskLinkRepository) FindTaskLinkByID(ctx context.Context, id uuid.UUID) (*taskdom.TaskLink, error) {
	const q = `
		SELECT id, source_task_id, target_task_id, link_type, created_by, created_at
		FROM task_links WHERE id = $1`

	var rec taskLinkRecord
	if err := r.db.GetContext(ctx, &rec, q, id.String()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, taskdom.ErrTaskLinkNotFound
		}
		return nil, err
	}
	return rec.toDomain()
}

// CreateTaskLinkIfNotExists creates l unless an equivalent link already
// exists (checked in both directions for relates_to). Both task rows are
// locked (in a stable, id-ascending order to avoid deadlocks) for the
// duration of the transaction, so two concurrent requests linking the same
// pair of tasks - including the two row-orderings possible for the
// symmetric relates_to type, which the unique index alone cannot catch -
// serialize instead of both passing the existence check.
func (r *TaskLinkRepository) CreateTaskLinkIfNotExists(ctx context.Context, l *taskdom.TaskLink) (bool, error) {
	created := false
	err := WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		var locked []string
		if err := tx.SelectContext(ctx, &locked,
			`SELECT id FROM tasks WHERE id IN ($1, $2) ORDER BY id FOR UPDATE`,
			l.SourceTaskID.String(), l.TargetTaskID.String(),
		); err != nil {
			return fmt.Errorf("task link repo: lock tasks: %w", err)
		}

		exists, err := linkExistsTx(ctx, tx, l.SourceTaskID, l.TargetTaskID, l.LinkType)
		if err != nil {
			return fmt.Errorf("task link repo: check exists: %w", err)
		}
		if exists {
			return nil
		}

		if l.LinkType == taskdom.LinkTypeBlocks {
			cycle, err := blocksCycleTx(ctx, tx, l.SourceTaskID, l.TargetTaskID)
			if err != nil {
				return fmt.Errorf("task link repo: check cycle: %w", err)
			}
			if cycle {
				return taskdom.ErrTaskLinkCycle
			}
		}

		var createdBy *string
		if l.CreatedBy != nil {
			s := l.CreatedBy.String()
			createdBy = &s
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO task_links (id, source_task_id, target_task_id, link_type, created_by, created_at)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			l.ID.String(), l.SourceTaskID.String(), l.TargetTaskID.String(),
			string(l.LinkType), createdBy, l.CreatedAt,
		)
		if err != nil {
			if isUniqueViolation(err) {
				// Lost a race to a concurrent insert outside this lock's scope
				// (e.g. a differently-ordered id pair); treat as already-exists.
				return nil
			}
			return fmt.Errorf("task link repo: create: %w", err)
		}
		created = true
		return nil
	})
	return created, err
}

// linkExistsTx reports whether a link of linkType between source and target
// already exists. For relates_to it checks both directions.
func linkExistsTx(ctx context.Context, tx *sqlx.Tx, sourceID, targetID uuid.UUID, linkType taskdom.LinkType) (bool, error) {
	var q string
	var args []interface{}

	if linkType == taskdom.LinkTypeRelatesTo {
		q = `SELECT EXISTS (
			SELECT 1 FROM task_links
			WHERE link_type = $1
			  AND ((source_task_id = $2 AND target_task_id = $3)
			    OR (source_task_id = $3 AND target_task_id = $2))
		)`
		args = []interface{}{string(linkType), sourceID.String(), targetID.String()}
	} else {
		q = `SELECT EXISTS (
			SELECT 1 FROM task_links
			WHERE source_task_id = $1 AND target_task_id = $2 AND link_type = $3
		)`
		args = []interface{}{sourceID.String(), targetID.String(), string(linkType)}
	}

	var exists bool
	if err := tx.GetContext(ctx, &exists, q, args...); err != nil {
		return false, err
	}
	return exists, nil
}

// DeleteTaskLink removes a task_links row by primary key.
func (r *TaskLinkRepository) DeleteTaskLink(ctx context.Context, id uuid.UUID) error {
	const q = `DELETE FROM task_links WHERE id = $1`
	res, err := r.db.ExecContext(ctx, q, id.String())
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return taskdom.ErrTaskLinkNotFound
	}
	return nil
}

// --- row-to-domain helpers --------------------------------------------------

func (rec *taskLinkRecord) toDomain() (*taskdom.TaskLink, error) {
	id, err := uuid.Parse(rec.ID)
	if err != nil {
		return nil, err
	}
	sourceID, err := uuid.Parse(rec.SourceTaskID)
	if err != nil {
		return nil, err
	}
	targetID, err := uuid.Parse(rec.TargetTaskID)
	if err != nil {
		return nil, err
	}
	var createdBy *uuid.UUID
	if rec.CreatedBy != nil {
		p, err := uuid.Parse(*rec.CreatedBy)
		if err != nil {
			return nil, err
		}
		createdBy = &p
	}
	return &taskdom.TaskLink{
		ID:           id,
		SourceTaskID: sourceID,
		TargetTaskID: targetID,
		LinkType:     taskdom.LinkType(rec.LinkType),
		CreatedBy:    createdBy,
		CreatedAt:    rec.CreatedAt,
	}, nil
}

func (row *taskLinkWithTaskRow) toDomain() (*taskdom.TaskLink, error) {
	rec := taskLinkRecord{
		ID:           row.ID,
		SourceTaskID: row.SourceTaskID,
		TargetTaskID: row.TargetTaskID,
		LinkType:     row.LinkType,
		CreatedBy:    row.CreatedBy,
		CreatedAt:    row.CreatedAt,
	}
	link, err := rec.toDomain()
	if err != nil {
		return nil, err
	}

	linkedID, err := uuid.Parse(row.LinkedTaskID)
	if err != nil {
		return nil, err
	}
	var linkedStatusID *uuid.UUID
	if row.LinkedTaskStatusID != nil {
		p, err := uuid.Parse(*row.LinkedTaskStatusID)
		if err != nil {
			return nil, err
		}
		linkedStatusID = &p
	}
	var linkedTypeID *uuid.UUID
	if row.LinkedTaskTypeID != nil {
		p, err := uuid.Parse(*row.LinkedTaskTypeID)
		if err != nil {
			return nil, err
		}
		linkedTypeID = &p
	}
	link.LinkedTask = &taskdom.LinkedTaskSummary{
		ID:         linkedID,
		TaskNumber: row.LinkedTaskNumber,
		Title:      row.LinkedTaskTitle,
		StatusID:   linkedStatusID,
		TaskTypeID: linkedTypeID,
		Importance: row.LinkedTaskImportance,
	}
	if !row.LinkedReadable {
		// Only that a link exists is shown; nothing about the task itself.
		link.LinkedTask = &taskdom.LinkedTaskSummary{ID: linkedID, Restricted: true}
	}

	// Compute the display label from the queried task's perspective.
	if row.Perspective == "source" {
		link.DisplayLinkType = row.LinkType
	} else {
		switch taskdom.LinkType(row.LinkType) {
		case taskdom.LinkTypeBlocks:
			link.DisplayLinkType = "is_blocked_by"
		case taskdom.LinkTypeRelatesTo:
			link.DisplayLinkType = row.LinkType
		case taskdom.LinkTypeDuplicates:
			link.DisplayLinkType = "is_duplicated_by"
		}
	}

	return link, nil
}

// blocksCycleTx reports whether adding "source blocks target" would close a
// loop, i.e. source is already reachable from target along blocks links
// between live tasks. It first takes a transaction-scoped advisory lock keyed
// on the project, so two concurrent requests that would only form a cycle
// together (A blocks B, B blocks A, or a longer ring) serialize and the
// second one sees the first one's link. The row locks taken by the caller
// cover only the two tasks being linked, which is not enough for rings of
// three or more.
func blocksCycleTx(ctx context.Context, tx *sqlx.Tx, sourceID, targetID uuid.UUID) (bool, error) {
	if _, err := tx.ExecContext(ctx, `
		SELECT pg_advisory_xact_lock(hashtextextended('paca.task_links.blocks:' || project_id::text, 0))
		FROM tasks WHERE id = $1`, sourceID.String()); err != nil {
		return false, fmt.Errorf("lock project blocks links: %w", err)
	}
	var cycle bool
	err := tx.GetContext(ctx, &cycle, `
		WITH RECURSIVE reach(id) AS (
			SELECT $1::uuid
			UNION
			SELECT l.target_task_id
			FROM task_links l
			JOIN reach r ON l.source_task_id = r.id
			JOIN tasks t ON t.id = l.target_task_id AND t.deleted_at IS NULL
			WHERE l.link_type = 'blocks'
		)
		SELECT EXISTS (SELECT 1 FROM reach WHERE id = $2::uuid)`,
		targetID.String(), sourceID.String())
	if err != nil {
		return false, err
	}
	return cycle, nil
}

// ListOpenBlockerNumbers returns the task numbers of live tasks that block
// taskID and are not in a done-category status. A blocker with no status
// counts as open.
func (r *TaskLinkRepository) ListOpenBlockerNumbers(ctx context.Context, taskID uuid.UUID) ([]int64, error) {
	numbers := []int64{}
	err := r.db.SelectContext(ctx, &numbers, `
		SELECT t.task_number
		FROM task_links l
		JOIN tasks t ON t.id = l.source_task_id AND t.deleted_at IS NULL
		LEFT JOIN task_statuses s ON s.id = t.status_id
		WHERE l.target_task_id = $1
		  AND l.link_type = 'blocks'
		  AND (s.category IS NULL OR s.category <> 'done')
		ORDER BY t.task_number`, taskID.String())
	if err != nil {
		return nil, fmt.Errorf("task link repo: list open blockers: %w", err)
	}
	return numbers, nil
}

// ProjectEnforcesBlockingLinks reads projects.settings->'enforce_blocking_links'.
// Anything other than JSON true (missing key, false, a string) means off.
func (r *TaskLinkRepository) ProjectEnforcesBlockingLinks(ctx context.Context, projectID uuid.UUID) (bool, error) {
	var on bool
	err := r.db.GetContext(ctx, &on, `
		SELECT COALESCE(settings->'enforce_blocking_links' = 'true'::jsonb, false)
		FROM projects WHERE id = $1`, projectID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("task link repo: read project setting: %w", err)
	}
	return on, nil
}
