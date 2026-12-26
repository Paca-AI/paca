package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	importdom "github.com/Paca-AI/api/internal/domain/importer"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

type projectImportRecord struct {
	ID           string     `db:"id"`
	ProjectID    string     `db:"project_id"`
	RequestedBy  *string    `db:"requested_by"`
	Source       string     `db:"source"`
	SourceSite   string     `db:"source_site"`
	SourceKey    string     `db:"source_key"`
	Status       string     `db:"status"`
	Phase        string     `db:"phase"`
	Options      []byte     `db:"options"`
	Progress     []byte     `db:"progress"`
	Report       []byte     `db:"report"`
	ErrorMessage *string    `db:"error_message"`
	CreatedAt    time.Time  `db:"created_at"`
	UpdatedAt    time.Time  `db:"updated_at"`
	CompletedAt  *time.Time `db:"completed_at"`
}

const projectImportColumns = `id, project_id, requested_by, source, source_site, source_key, status, phase,
	options, progress, report, error_message, created_at, updated_at, completed_at`

func (r *projectImportRecord) toEntity() (*importdom.ProjectImport, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("project import repo: parse id: %w", err)
	}
	projectID, err := uuid.Parse(r.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("project import repo: parse project id: %w", err)
	}
	imp := &importdom.ProjectImport{
		ID:           id,
		ProjectID:    projectID,
		RequestedBy:  parseUUIDPtr(r.RequestedBy),
		Source:       importdom.Source(r.Source),
		SourceSite:   r.SourceSite,
		SourceKey:    r.SourceKey,
		Status:       importdom.Status(r.Status),
		Phase:        importdom.Phase(r.Phase),
		ErrorMessage: r.ErrorMessage,
		CreatedAt:    r.CreatedAt,
		UpdatedAt:    r.UpdatedAt,
		CompletedAt:  r.CompletedAt,
	}
	for _, f := range []struct {
		raw []byte
		out any
	}{{r.Options, &imp.Options}, {r.Progress, &imp.Progress}, {r.Report, &imp.Report}} {
		if len(f.raw) == 0 {
			continue
		}
		if err := json.Unmarshal(f.raw, f.out); err != nil {
			return nil, fmt.Errorf("project import repo: decode: %w", err)
		}
	}
	return imp, nil
}

// ProjectImportRepository is the PostgreSQL implementation of
// importdom.Repository.
type ProjectImportRepository struct {
	db *sqlx.DB
}

// NewProjectImportRepository returns a ProjectImportRepository backed by db.
func NewProjectImportRepository(db *sqlx.DB) *ProjectImportRepository {
	return &ProjectImportRepository{db: db}
}

var _ importdom.Repository = (*ProjectImportRepository)(nil)

// Create implements importdom.Repository.
func (r *ProjectImportRepository) Create(ctx context.Context, imp *importdom.ProjectImport, credentials string) error {
	options, err := json.Marshal(imp.Options)
	if err != nil {
		return fmt.Errorf("project import repo: encode options: %w", err)
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO project_imports
			(id, project_id, requested_by, source, source_site, source_key, status, phase, credentials, options, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)`,
		imp.ID.String(), imp.ProjectID.String(), uuidPtrString(imp.RequestedBy), string(imp.Source),
		imp.SourceSite, imp.SourceKey, string(imp.Status), string(imp.Phase), credentials, options, imp.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("project import repo: create: %w", err)
	}
	return nil
}

// FindByID implements importdom.Repository.
func (r *ProjectImportRepository) FindByID(ctx context.Context, id uuid.UUID) (*importdom.ProjectImport, error) {
	var rec projectImportRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+projectImportColumns+` FROM project_imports WHERE id = $1`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, importdom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("project import repo: find: %w", err)
	}
	return rec.toEntity()
}

// ListByProject implements importdom.Repository.
func (r *ProjectImportRepository) ListByProject(ctx context.Context, projectID uuid.UUID) ([]*importdom.ProjectImport, error) {
	var recs []projectImportRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+projectImportColumns+` FROM project_imports
		WHERE project_id = $1 ORDER BY created_at DESC, id DESC`, projectID.String()); err != nil {
		return nil, fmt.Errorf("project import repo: list: %w", err)
	}
	out := make([]*importdom.ProjectImport, 0, len(recs))
	for i := range recs {
		imp, err := recs[i].toEntity()
		if err != nil {
			return nil, err
		}
		out = append(out, imp)
	}
	return out, nil
}

// Claim implements importdom.Repository.
func (r *ProjectImportRepository) Claim(ctx context.Context, id uuid.UUID) (bool, error) {
	return r.transition(ctx, `
		UPDATE project_imports SET status = 'processing', updated_at = now()
		WHERE id = $1 AND status = 'pending'`, id)
}

// Touch implements importdom.Repository.
func (r *ProjectImportRepository) Touch(ctx context.Context, id uuid.UUID) (bool, error) {
	return r.transition(ctx, `
		UPDATE project_imports SET updated_at = now()
		WHERE id = $1 AND status = 'processing'`, id)
}

// Release implements importdom.Repository.
func (r *ProjectImportRepository) Release(ctx context.Context, id uuid.UUID) error {
	_, err := r.transition(ctx, `
		UPDATE project_imports SET status = 'pending', updated_at = now()
		WHERE id = $1 AND status = 'processing'`, id)
	return err
}

// Retry implements importdom.Repository.
func (r *ProjectImportRepository) Retry(ctx context.Context, id uuid.UUID) (bool, error) {
	return r.transition(ctx, `
		UPDATE project_imports SET status = 'pending', error_message = NULL, updated_at = now()
		WHERE id = $1 AND status = 'failed' AND credentials IS NOT NULL`, id)
}

func (r *ProjectImportRepository) transition(ctx context.Context, q string, id uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx, q, id.String())
	if err != nil {
		return false, fmt.Errorf("project import repo: update status: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("project import repo: update status: %w", err)
	}
	return n == 1, nil
}

// Credentials implements importdom.Repository.
func (r *ProjectImportRepository) Credentials(ctx context.Context, id uuid.UUID) (string, error) {
	var creds *string
	err := r.db.GetContext(ctx, &creds, `SELECT credentials FROM project_imports WHERE id = $1`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return "", importdom.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("project import repo: credentials: %w", err)
	}
	if creds == nil {
		return "", nil
	}
	return *creds, nil
}

// SaveProgress implements importdom.Repository.
func (r *ProjectImportRepository) SaveProgress(ctx context.Context, id uuid.UUID, phase importdom.Phase, progress importdom.Progress, report importdom.Report) error {
	return saveProgress(ctx, r.db, id, phase, progress, report)
}

func saveProgress(ctx context.Context, db sqlx.ExecerContext, id uuid.UUID, phase importdom.Phase, progress importdom.Progress, report importdom.Report) error {
	p, err := json.Marshal(progress)
	if err != nil {
		return fmt.Errorf("project import repo: encode progress: %w", err)
	}
	rep, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("project import repo: encode report: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		UPDATE project_imports SET phase = $2, progress = $3, report = $4, updated_at = now()
		WHERE id = $1`, id.String(), string(phase), p, rep); err != nil {
		return fmt.Errorf("project import repo: save progress: %w", err)
	}
	return nil
}

// MarkCompleted implements importdom.Repository.
func (r *ProjectImportRepository) MarkCompleted(ctx context.Context, id uuid.UUID, progress importdom.Progress, report importdom.Report) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := saveProgress(ctx, tx, id, importdom.PhaseDone, progress, report); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE project_imports
			SET status = 'completed', credentials = NULL, error_message = NULL, completed_at = now()
			WHERE id = $1`, id.String())
		if err != nil {
			return fmt.Errorf("project import repo: mark completed: %w", err)
		}
		return nil
	})
}

// MarkFailed implements importdom.Repository.
func (r *ProjectImportRepository) MarkFailed(ctx context.Context, id uuid.UUID, message string) error {
	if _, err := r.db.ExecContext(ctx, `
		UPDATE project_imports SET status = 'failed', error_message = $2, updated_at = now()
		WHERE id = $1 AND status <> 'completed'`, id.String(), message); err != nil {
		return fmt.Errorf("project import repo: mark failed: %w", err)
	}
	return nil
}

// RequeueStale implements importdom.Repository.
func (r *ProjectImportRepository) RequeueStale(ctx context.Context, notAfter time.Time) ([]uuid.UUID, error) {
	var ids []string
	if err := r.db.SelectContext(ctx, &ids, `
		UPDATE project_imports SET status = 'pending', updated_at = now()
		WHERE status IN ('pending', 'processing') AND updated_at < $1
		RETURNING id`, notAfter); err != nil {
		return nil, fmt.Errorf("project import repo: requeue stale: %w", err)
	}
	out := make([]uuid.UUID, 0, len(ids))
	for _, s := range ids {
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("project import repo: parse id: %w", err)
		}
		out = append(out, id)
	}
	return out, nil
}

type importItemRecord struct {
	Kind      string  `db:"kind"`
	SourceID  string  `db:"source_id"`
	TargetID  *string `db:"target_id"`
	SourceKey *string `db:"source_key"`
	Position  int64   `db:"position"`
	Done      bool    `db:"done"`
	Data      []byte  `db:"data"`
}

func (r importItemRecord) toItem() importdom.Item {
	it := importdom.Item{
		Kind:     importdom.ItemKind(r.Kind),
		SourceID: r.SourceID,
		TargetID: parseUUIDPtr(r.TargetID),
		Position: r.Position,
		Done:     r.Done,
		Data:     r.Data,
	}
	if r.SourceKey != nil {
		it.SourceKey = *r.SourceKey
	}
	return it
}

const importItemColumns = `kind, source_id, target_id, source_key, position, done, data`

// Items implements importdom.Repository.
func (r *ProjectImportRepository) Items(ctx context.Context, importID uuid.UUID, kind importdom.ItemKind) (map[string]importdom.Item, error) {
	var recs []importItemRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+importItemColumns+` FROM project_import_items
		WHERE import_id = $1 AND kind = $2`, importID.String(), string(kind)); err != nil {
		return nil, fmt.Errorf("project import repo: items: %w", err)
	}
	out := make(map[string]importdom.Item, len(recs))
	for _, rec := range recs {
		out[rec.SourceID] = rec.toItem()
	}
	return out, nil
}

// PutItems implements importdom.Repository.
func (r *ProjectImportRepository) PutItems(ctx context.Context, importID uuid.UUID, items []importdom.Item) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		return putItems(ctx, tx, importID, items, ` ON CONFLICT (import_id, kind, source_id) DO NOTHING`)
	})
}

func putItems(ctx context.Context, tx *sqlx.Tx, importID uuid.UUID, items []importdom.Item, tail string) error {
	rows := make([][]any, 0, len(items))
	for _, it := range items {
		var key *string
		if it.SourceKey != "" {
			key = &it.SourceKey
		}
		var data any
		if len(it.Data) > 0 {
			data = []byte(it.Data)
		}
		rows = append(rows, []any{importID.String(), string(it.Kind), it.SourceID, uuidPtrString(it.TargetID), key, it.Position, it.Done, data})
	}
	if err := insertRows(ctx, tx, `INSERT INTO project_import_items
		(import_id, kind, source_id, target_id, source_key, position, done, data) VALUES `, tail, rows); err != nil {
		return fmt.Errorf("project import repo: put items: %w", err)
	}
	return nil
}

// PendingIssues implements importdom.Repository.
func (r *ProjectImportRepository) PendingIssues(ctx context.Context, importID uuid.UUID, limit int) ([]importdom.Item, error) {
	var recs []importItemRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+importItemColumns+` FROM project_import_items
		WHERE import_id = $1 AND kind = 'issue' AND NOT done
		ORDER BY position, source_id LIMIT $2`, importID.String(), limit); err != nil {
		return nil, fmt.Errorf("project import repo: pending issues: %w", err)
	}
	out := make([]importdom.Item, 0, len(recs))
	for _, rec := range recs {
		out = append(out, rec.toItem())
	}
	return out, nil
}

// CountIssues implements importdom.Repository.
func (r *ProjectImportRepository) CountIssues(ctx context.Context, importID uuid.UUID) (int, int, error) {
	var counts struct {
		Total int `db:"total"`
		Done  int `db:"done"`
	}
	if err := r.db.GetContext(ctx, &counts, `
		SELECT COUNT(*) AS total, COUNT(*) FILTER (WHERE done) AS done
		FROM project_import_items WHERE import_id = $1 AND kind = 'issue'`, importID.String()); err != nil {
		return 0, 0, fmt.Errorf("project import repo: count issues: %w", err)
	}
	return counts.Total, counts.Done, nil
}

// CreateStatus implements importdom.Repository.
func (r *ProjectImportRepository) CreateStatus(ctx context.Context, importID uuid.UUID, s *taskdom.TaskStatus, item importdom.Item) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_statuses (id, project_id, name, color, position, category, is_default, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			s.ID.String(), s.ProjectID.String(), s.Name, s.Color, s.Position,
			string(s.Category), s.IsDefault, s.CreatedAt, s.UpdatedAt); err != nil {
			return fmt.Errorf("project import repo: create status: %w", err)
		}
		return putItems(ctx, tx, importID, []importdom.Item{item}, "")
	})
}

// CreateType implements importdom.Repository.
func (r *ProjectImportRepository) CreateType(ctx context.Context, importID uuid.UUID, t *taskdom.TaskType, item importdom.Item) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_types (id, project_id, name, icon, color, description, is_default, is_system, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			t.ID.String(), t.ProjectID.String(), t.Name, t.Icon, t.Color,
			t.Description, t.IsDefault, t.IsSystem, t.CreatedAt, t.UpdatedAt); err != nil {
			return fmt.Errorf("project import repo: create type: %w", err)
		}
		return putItems(ctx, tx, importID, []importdom.Item{item}, "")
	})
}

// WriteBatch implements importdom.Repository. Tasks and comments are written
// as they are, with their own times: this skips the task service, so no
// notification, plugin event or automation fires for them. Realtime clients
// still hear of the tasks and sprints, through the change outbox their
// triggers write to.
func (r *ProjectImportRepository) WriteBatch(ctx context.Context, importID, projectID uuid.UUID, b *importdom.Batch) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		sprints := make([][]any, 0, len(b.Sprints))
		for _, s := range b.Sprints {
			sprints = append(sprints, []any{s.ID.String(), projectID.String(), s.Name, s.StartDate, s.EndDate, s.Goal, string(s.Status), s.CreatedAt, s.UpdatedAt})
		}
		if err := insertRows(ctx, tx, `INSERT INTO sprints
			(id, project_id, name, start_date, end_date, goal, status, created_at, updated_at) VALUES `,
			` ON CONFLICT (id) DO NOTHING`, sprints); err != nil {
			return fmt.Errorf("project import repo: sprints: %w", err)
		}
		if err := putItems(ctx, tx, importID, b.SprintItems, ` ON CONFLICT (import_id, kind, source_id) DO UPDATE
			SET target_id = EXCLUDED.target_id`); err != nil {
			return err
		}

		if err := writeFields(ctx, tx, importID, projectID, b); err != nil {
			return err
		}

		tasks := make([][]any, 0, len(b.Tasks))
		var assignees [][]any
		for _, t := range b.Tasks {
			cf, err := json.Marshal(t.CustomFields)
			if err != nil {
				return fmt.Errorf("project import repo: encode custom fields: %w", err)
			}
			tags := t.Tags
			if tags == nil {
				tags = []string{}
			}
			tagsJSON, err := json.Marshal(tags)
			if err != nil {
				return fmt.Errorf("project import repo: encode tags: %w", err)
			}
			var description any
			if len(t.Description) > 0 {
				description = []byte(t.Description)
			}
			tasks = append(tasks, []any{
				t.ID.String(), projectID.String(), t.TaskNumber,
				uuidPtrString(t.TaskTypeID), uuidPtrString(t.StatusID), uuidPtrString(t.SprintID),
				t.Title, description, t.Importance, t.StoryPoints, uuidPtrString(t.ReporterID),
				cf, t.StartDate, t.DueDate, tagsJSON, t.CreatedAt, t.UpdatedAt, assignmentModeOrDefault(t.AssignmentMode),
			})
			for _, m := range t.AssigneeIDs {
				assignees = append(assignees, []any{t.ID.String(), m.String()})
			}
		}
		if err := insertRows(ctx, tx, `INSERT INTO tasks
			(id, project_id, task_number, task_type_id, status_id, sprint_id, title, description, importance,
			 story_points, reporter_id, custom_fields, start_date, due_date, tags, created_at, updated_at, assignment_mode) VALUES `,
			` ON CONFLICT (id) DO NOTHING`, tasks); err != nil {
			return fmt.Errorf("project import repo: tasks: %w", err)
		}
		if err := insertRows(ctx, tx, `INSERT INTO task_assignees (task_id, member_id) VALUES `,
			` ON CONFLICT DO NOTHING`, assignees); err != nil {
			return fmt.Errorf("project import repo: assignees: %w", err)
		}

		// A file filed under tasks/{task}/ is placed in the task's folder by
		// the files trigger, so it goes in after the task.
		files := make([][]any, 0, len(b.Attachments))
		attachments := make([][]any, 0, len(b.Attachments))
		for _, a := range b.Attachments {
			files = append(files, []any{a.FileID.String(), a.StorageKey, a.Bucket, a.FileName, a.ContentType, a.Size,
				"uploaded", uuidPtrString(a.AddedBy), a.CreatedAt, a.CreatedAt})
			attachments = append(attachments, []any{a.ID.String(), a.TaskID.String(), a.FileID.String(), uuidPtrString(a.AddedBy), a.CreatedAt})
		}
		if err := insertRows(ctx, tx, `INSERT INTO files
			(id, storage_key, bucket, file_name, content_type, file_size, upload_status, uploaded_by, created_at, updated_at) VALUES `,
			` ON CONFLICT (id) DO NOTHING`, files); err != nil {
			return fmt.Errorf("project import repo: files: %w", err)
		}
		if err := insertRows(ctx, tx, `INSERT INTO task_attachments (id, task_id, file_id, created_by, created_at) VALUES `,
			` ON CONFLICT DO NOTHING`, attachments); err != nil {
			return fmt.Errorf("project import repo: attachments: %w", err)
		}

		comments := make([][]any, 0, len(b.Comments))
		for _, c := range b.Comments {
			comments = append(comments, []any{
				c.ID.String(), projectID.String(), "task", c.TaskID.String(), uuidPtrString(c.ActorID),
				string(taskdom.OriginUser), string(taskdom.ActivityTypeComment), []byte(c.Content), c.CreatedAt, c.UpdatedAt,
			})
		}
		if err := insertRows(ctx, tx, `INSERT INTO activities
			(id, project_id, entity_type, entity_id, actor_id, origin, activity_type, content, created_at, updated_at) VALUES `,
			` ON CONFLICT (id) DO NOTHING`, comments); err != nil {
			return fmt.Errorf("project import repo: comments: %w", err)
		}

		if err := putItems(ctx, tx, importID, b.Issues, ` ON CONFLICT (import_id, kind, source_id) DO UPDATE
			SET done = EXCLUDED.done, data = EXCLUDED.data, target_id = EXCLUDED.target_id`); err != nil {
			return err
		}
		return saveProgress(ctx, tx, importID, importdom.PhaseIssues, b.Progress, b.Report)
	})
}

// writeFields writes a batch's custom fields, and the options it adds to
// fields written before.
func writeFields(ctx context.Context, tx *sqlx.Tx, importID, projectID uuid.UUID, b *importdom.Batch) error {
	fields := make([][]any, 0, len(b.Fields))
	for _, f := range b.Fields {
		opts, err := marshalOptions(f.Options)
		if err != nil {
			return err
		}
		fields = append(fields, []any{f.ID.String(), projectID.String(), f.FieldKey, f.DisplayName, string(f.FieldType),
			opts, f.IsRequired, f.UseInSearch, f.Rows, f.CreatedAt, f.UpdatedAt})
	}
	if err := insertRows(ctx, tx, `INSERT INTO custom_field_definitions
		(id, project_id, field_key, display_name, field_type, options, is_required, use_in_search, rows, created_at, updated_at) VALUES `,
		` ON CONFLICT (id) DO NOTHING`, fields); err != nil {
		return fmt.Errorf("project import repo: custom fields: %w", err)
	}
	// A field deleted during the import is made again: its item then names
	// the new one.
	if err := putItems(ctx, tx, importID, b.FieldItems, ` ON CONFLICT (import_id, kind, source_id) DO UPDATE
		SET target_id = EXCLUDED.target_id`); err != nil {
		return err
	}
	for id, options := range b.FieldOptions {
		opts, err := marshalOptions(options)
		if err != nil {
			return err
		}
		// Added to what is there now, which someone may have edited since.
		if _, err := tx.ExecContext(ctx, `
			UPDATE custom_field_definitions d
			   SET options = COALESCE(d.options, '[]'::jsonb) || (
			           SELECT COALESCE(jsonb_agg(o ORDER BY ord), '[]'::jsonb)
			             FROM jsonb_array_elements($3::jsonb) WITH ORDINALITY AS n(o, ord)
			            WHERE NOT EXISTS (
			                SELECT 1 FROM jsonb_array_elements(COALESCE(d.options, '[]'::jsonb)) AS e
			                 WHERE e->>'value' = o->>'value')),
			       updated_at = now()
			 WHERE d.id = $1 AND d.project_id = $2`, id.String(), projectID.String(), string(opts)); err != nil {
			return fmt.Errorf("project import repo: custom field options: %w", err)
		}
	}
	return nil
}

// relationChunk bounds how many rows one relation statement writes.
const relationChunk = 1000

// SetParents implements importdom.Repository.
func (r *ProjectImportRepository) SetParents(ctx context.Context, projectID uuid.UUID, parents map[uuid.UUID]uuid.UUID) error {
	pairs := make([][2]string, 0, len(parents))
	for child, parent := range parents {
		pairs = append(pairs, [2]string{child.String(), parent.String()})
	}
	for start := 0; start < len(pairs); start += relationChunk {
		chunk := pairs[start:min(start+relationChunk, len(pairs))]
		var q strings.Builder
		args := []any{projectID.String()}
		q.WriteString(`UPDATE tasks t SET parent_task_id = v.parent::uuid FROM (VALUES `)
		for i, p := range chunk {
			if i > 0 {
				q.WriteByte(',')
			}
			args = append(args, p[0], p[1])
			q.WriteString("($" + strconv.Itoa(len(args)-1) + ",$" + strconv.Itoa(len(args)) + ")")
		}
		q.WriteString(`) AS v(id, parent)
			WHERE t.id = v.id::uuid AND t.project_id = $1
			  AND t.parent_task_id IS DISTINCT FROM v.parent::uuid`)
		if _, err := r.db.ExecContext(ctx, q.String(), args...); err != nil {
			return fmt.Errorf("project import repo: set parents: %w", err)
		}
	}
	return nil
}

// WriteLinks implements importdom.Repository.
func (r *ProjectImportRepository) WriteLinks(ctx context.Context, links []importdom.Link) error {
	rows := make([][]any, 0, len(links))
	for _, l := range links {
		rows = append(rows, []any{uuid.NewString(), l.SourceTaskID.String(), l.TargetTaskID.String(), string(l.Type), l.CreatedAt})
	}
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := insertRows(ctx, tx, `INSERT INTO task_links (id, source_task_id, target_task_id, link_type, created_at) VALUES `,
			` ON CONFLICT (source_task_id, target_task_id, link_type) DO NOTHING`, rows); err != nil {
			return fmt.Errorf("project import repo: links: %w", err)
		}
		return nil
	})
}

// ReserveNumbers implements importdom.Repository.
func (r *ProjectImportRepository) ReserveNumbers(ctx context.Context, importID, projectID uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		// This locks the counter, which creating a task does too: from here
		// on, every task with a number up to the last issue's is visible.
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_counters (project_id, last_value)
			SELECT $1, GREATEST(
			    (SELECT COALESCE(MAX(task_number), 0) FROM tasks WHERE project_id = $1),
			    (SELECT COALESCE(MAX(position), 0) FROM project_import_items WHERE import_id = $2 AND kind = 'issue'))
			ON CONFLICT (project_id) DO UPDATE
			  SET last_value = GREATEST(task_counters.last_value, EXCLUDED.last_value)`, projectID.String(), importID.String()); err != nil {
			return fmt.Errorf("project import repo: raise task counter: %w", err)
		}
		// The second EXISTS is for an issue that was given the number of
		// one created in Jira later.
		if _, err := tx.ExecContext(ctx, `
			WITH taken AS (
			    SELECT i.source_id, ROW_NUMBER() OVER (ORDER BY i.position, i.source_id) AS n
			      FROM project_import_items i
			     WHERE i.import_id = $2 AND i.kind = 'issue' AND NOT i.done
			       AND (EXISTS (SELECT 1 FROM tasks t
			                     WHERE t.project_id = $1 AND t.task_number = i.position AND t.id IS DISTINCT FROM i.target_id)
			         OR EXISTS (SELECT 1 FROM project_import_items o
			                     WHERE o.import_id = $2 AND o.kind = 'issue' AND NOT o.done
			                       AND o.position = i.position AND o.source_id < i.source_id))
			), moved AS (
			    UPDATE project_import_items i SET position = c.last_value + taken.n
			      FROM taken, task_counters c
			     WHERE i.import_id = $2 AND i.kind = 'issue' AND i.source_id = taken.source_id AND c.project_id = $1
			)
			UPDATE task_counters SET last_value = last_value + (SELECT COUNT(*) FROM taken)
			 WHERE project_id = $1`, projectID.String(), importID.String()); err != nil {
			return fmt.Errorf("project import repo: renumber issues: %w", err)
		}
		return nil
	})
}

// Sprints implements importdom.Repository.
func (r *ProjectImportRepository) Sprints(ctx context.Context, importID uuid.UUID) (map[string]uuid.UUID, error) {
	var recs []struct {
		SourceID string    `db:"source_id"`
		ID       uuid.UUID `db:"id"`
	}
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT i.source_id, s.id FROM project_import_items i JOIN sprints s ON s.id = i.target_id
		 WHERE i.import_id = $1 AND i.kind = 'sprint'`, importID.String()); err != nil {
		return nil, fmt.Errorf("project import repo: sprints: %w", err)
	}
	out := make(map[string]uuid.UUID, len(recs))
	for _, rec := range recs {
		out[rec.SourceID] = rec.ID
	}
	return out, nil
}

// ProjectRoleID implements importdom.Repository.
func (r *ProjectImportRepository) ProjectRoleID(ctx context.Context, projectID uuid.UUID, name string) (uuid.UUID, error) {
	var id string
	err := r.db.GetContext(ctx, &id, `SELECT id FROM roles WHERE project_id = $1 AND name = $2 ORDER BY created_at LIMIT 1`,
		projectID.String(), name)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("project import repo: project has no %q role", name)
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("project import repo: role: %w", err)
	}
	return uuid.Parse(id)
}
