package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
)

// --- sqlx models -----------------------------------------------------------

type fileRecord struct {
	ID                string    `db:"id"`
	StorageKey        string    `db:"storage_key"`
	Bucket            string    `db:"bucket"`
	FileName          string    `db:"file_name"`
	ContentType       string    `db:"content_type"`
	FileSize          int64     `db:"file_size"`
	UploadStatus      string    `db:"upload_status"`
	MultipartUploadID *string   `db:"multipart_upload_id"`
	UploadedBy        *string   `db:"uploaded_by"`
	ProjectID         *string   `db:"project_id"`
	FolderID          *string   `db:"folder_id"`
	CreatedAt         time.Time `db:"created_at"`
	UpdatedAt         time.Time `db:"updated_at"`
}

// taskAttachmentWithFileRow is the flat join result for task attachment + file.
type taskAttachmentWithFileRow struct {
	// task_attachments columns
	ID        string    `db:"id"`
	TaskID    string    `db:"task_id"`
	FileID    string    `db:"file_id"`
	CreatedBy *string   `db:"created_by"`
	CreatedAt time.Time `db:"created_at"`
	// files columns (prefixed)
	FileIDJoin          string    `db:"file_id_join"`
	FileStorageKey      string    `db:"file_storage_key"`
	FileBucket          string    `db:"file_bucket"`
	FileFileName        string    `db:"file_file_name"`
	FileContentType     string    `db:"file_content_type"`
	FileFileSize        int64     `db:"file_file_size"`
	FileUploadStatus    string    `db:"file_upload_status"`
	FileMultipartUpload *string   `db:"file_multipart_upload_id"`
	FileUploadedBy      *string   `db:"file_uploaded_by"`
	FileCreatedAt       time.Time `db:"file_created_at"`
	FileUpdatedAt       time.Time `db:"file_updated_at"`
}

// --- Repository ------------------------------------------------------------

// AttachmentRepository is the sqlx implementation of attachmentdom.Repository.
type AttachmentRepository struct {
	db *sqlx.DB
}

// NewAttachmentRepository returns a new AttachmentRepository.
func NewAttachmentRepository(db *sqlx.DB) *AttachmentRepository {
	return &AttachmentRepository{db: db}
}

// --- File ------------------------------------------------------------------

const fileSelectCols = `id, storage_key, bucket, file_name, content_type, file_size, upload_status, multipart_upload_id, uploaded_by, project_id, folder_id, created_at, updated_at`

// CreateFile inserts a new file metadata record.
func (r *AttachmentRepository) CreateFile(ctx context.Context, f *attachmentdom.File) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO files (id, storage_key, bucket, file_name, content_type, file_size, upload_status, multipart_upload_id, uploaded_by, project_id, folder_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		f.ID.String(), f.StorageKey, f.Bucket, f.FileName, f.ContentType,
		f.FileSize, string(f.UploadStatus), f.MultipartUploadID,
		uuidPtrToStringPtr(f.UploadedBy), uuidPtrToStringPtr(f.ProjectID), uuidPtrToStringPtr(f.FolderID), f.CreatedAt, f.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("attachment repo: create file: %w", err)
	}
	return nil
}

// FindFileByID returns the file with the given ID.
func (r *AttachmentRepository) FindFileByID(ctx context.Context, id uuid.UUID) (*attachmentdom.File, error) {
	var rec fileRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+fileSelectCols+` FROM files WHERE id = $1`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, attachmentdom.ErrFileNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("attachment repo: find file: %w", err)
	}
	return fileRecordToEntity(&rec), nil
}

// UpdateFileStatus updates the upload_status and multipart_upload_id of a file.
func (r *AttachmentRepository) UpdateFileStatus(ctx context.Context, id uuid.UUID, status attachmentdom.UploadStatus, multipartUploadID *string) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE files SET upload_status = $1, multipart_upload_id = $2, updated_at = $3 WHERE id = $4`,
		string(status), multipartUploadID, time.Now(), id.String(),
	)
	if err != nil {
		return fmt.Errorf("attachment repo: update file status: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return attachmentdom.ErrFileNotFound
	}
	return nil
}

// DeleteFile removes a file record permanently.
func (r *AttachmentRepository) DeleteFile(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM files WHERE id = $1`, id.String())
	if err != nil {
		return fmt.Errorf("attachment repo: delete file: %w", err)
	}
	return nil
}

// --- Task attachments ------------------------------------------------------

// taskFilesCTE defines task_files, the ids of the files attached to task $1:
// everything in the task's folder and its subfolders, plus the files that live
// elsewhere and are linked to it (annotation screenshots). The deleted_at
// conditions and ANY (ARRAY(...)) let Postgres use the partial indexes on
// parent_id and folder_id; an IN over the CTE reads all of files.
const taskFilesCTE = `
	WITH RECURSIVE dirs AS (
		SELECT id FROM file_folders WHERE task_id = $1
		UNION ALL
		SELECT c.id FROM file_folders c JOIN dirs ON c.parent_id = dirs.id WHERE c.deleted_at IS NULL
	), task_files AS (
		SELECT id FROM files WHERE folder_id = ANY (ARRAY(SELECT id FROM dirs)) AND deleted_at IS NULL
		UNION
		SELECT file_id FROM task_attachments WHERE task_id = $1
	)`

// taskAttachmentFromSQL selects the attachments of task $1. An attachment is
// known by its task_attachments id when it has one (saved links use it), and by
// its file id otherwise.
const taskAttachmentFromSQL = `
	FROM task_files
	JOIN files f ON f.id = task_files.id AND f.upload_status = 'uploaded' AND f.deleted_at IS NULL
	LEFT JOIN task_attachments ta ON ta.file_id = f.id AND ta.task_id = $1`

const taskAttachmentSelectSQL = taskFilesCTE + `
	SELECT
		COALESCE(ta.id, f.id) AS id, $1::uuid AS task_id, f.id AS file_id,
		COALESCE(ta.created_by, f.uploaded_by) AS created_by, COALESCE(ta.created_at, f.created_at) AS created_at,
		f.id AS file_id_join, f.storage_key AS file_storage_key, f.bucket AS file_bucket,
		f.file_name AS file_file_name, f.content_type AS file_content_type,
		f.file_size AS file_file_size, f.upload_status AS file_upload_status,
		f.multipart_upload_id AS file_multipart_upload_id, f.uploaded_by AS file_uploaded_by,
		f.created_at AS file_created_at, f.updated_at AS file_updated_at` + taskAttachmentFromSQL

// ListTaskAttachments returns one page of the task's attachments, with the
// associated file metadata eagerly loaded, ordered by (created_at, id)
// ascending. The total counts every attachment of the task.
func (r *AttachmentRepository) ListTaskAttachments(ctx context.Context, taskID uuid.UUID, cursorAfter *string, limit int) ([]*attachmentdom.TaskAttachment, bool, int, error) {
	if limit <= 0 {
		limit = 30
	}
	var total int
	if err := r.db.GetContext(ctx, &total, taskFilesCTE+` SELECT COUNT(*)`+taskAttachmentFromSQL, taskID.String()); err != nil {
		return nil, false, 0, fmt.Errorf("attachment repo: count task attachments: %w", err)
	}
	q := taskAttachmentSelectSQL
	sink := &argList{args: []any{taskID.String()}}
	if cursorAfter != nil {
		at, id, err := attachmentdom.DecodeCursor(*cursorAfter)
		if err != nil {
			return nil, false, 0, err
		}
		q += ` WHERE (COALESCE(ta.created_at, f.created_at), COALESCE(ta.id, f.id)) > (` + sink.addArg(at) + `, ` + sink.addArg(id.String()) + `::uuid)`
	}
	q += ` ORDER BY COALESCE(ta.created_at, f.created_at), COALESCE(ta.id, f.id) LIMIT ` + sink.addArg(limit+1)
	var rows []taskAttachmentWithFileRow
	if err := r.db.SelectContext(ctx, &rows, q, sink.args...); err != nil {
		return nil, false, 0, fmt.Errorf("attachment repo: list task attachments: %w", err)
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	result := make([]*attachmentdom.TaskAttachment, 0, len(rows))
	for i := range rows {
		result = append(result, taskAttachmentWithFileRowToEntity(&rows[i]))
	}
	return result, hasMore, total, nil
}

// FindTaskAttachment returns one attachment of the task.
func (r *AttachmentRepository) FindTaskAttachment(ctx context.Context, taskID, id uuid.UUID) (*attachmentdom.TaskAttachment, error) {
	var row taskAttachmentWithFileRow
	err := r.db.GetContext(ctx, &row, taskAttachmentSelectSQL+` WHERE COALESCE(ta.id, f.id) = $2`, taskID.String(), id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("attachment repo: find task attachment: %w", err)
	}
	return taskAttachmentWithFileRowToEntity(&row), nil
}

// CreateTaskAttachment inserts a new task-attachment join record.
func (r *AttachmentRepository) CreateTaskAttachment(ctx context.Context, a *attachmentdom.TaskAttachment) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO task_attachments (id, task_id, file_id, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5)`,
		a.ID.String(), a.TaskID.String(), a.FileID.String(),
		uuidPtrToStringPtr(a.CreatedBy), a.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("attachment repo: create task attachment: %w", err)
	}
	return nil
}

// DeleteTaskAttachment moves the attachment's file to the trash. Its
// task_attachments row stays, so restoring the file brings the attachment back
// under the id that links use. A file that lives outside the task's folder (an
// annotation's screenshot) is only unlinked.
func (r *AttachmentRepository) DeleteTaskAttachment(ctx context.Context, taskID, id uuid.UUID) error {
	a, err := r.FindTaskAttachment(ctx, taskID, id)
	if err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, taskFilesCTE+`
		UPDATE files SET deleted_at = NOW(), updated_at = NOW()
		WHERE id = $2 AND deleted_at IS NULL AND folder_id IN (SELECT id FROM dirs)`, taskID.String(), a.FileID.String()); err != nil {
		return fmt.Errorf("attachment repo: trash attachment file: %w", err)
	}
	// Decided by where the file lives, not by whether the update found it live:
	// a concurrent delete may have trashed it first, and its row must stay.
	if _, err := r.db.ExecContext(ctx, taskFilesCTE+`
		DELETE FROM task_attachments
		WHERE task_id = $1 AND file_id = $2
		  AND NOT EXISTS (SELECT 1 FROM files WHERE id = $2 AND folder_id IN (SELECT id FROM dirs))`, taskID.String(), a.FileID.String()); err != nil {
		return fmt.Errorf("attachment repo: unlink task attachment: %w", err)
	}
	return nil
}

// --- helpers ---------------------------------------------------------------

func fileRecordToEntity(r *fileRecord) *attachmentdom.File {
	return &attachmentdom.File{
		ID:                mustParseUUID(r.ID),
		StorageKey:        r.StorageKey,
		Bucket:            r.Bucket,
		FileName:          r.FileName,
		ContentType:       r.ContentType,
		FileSize:          r.FileSize,
		UploadStatus:      attachmentdom.UploadStatus(r.UploadStatus),
		MultipartUploadID: r.MultipartUploadID,
		UploadedBy:        stringPtrToUUIDPtr(r.UploadedBy),
		ProjectID:         stringPtrToUUIDPtr(r.ProjectID),
		FolderID:          stringPtrToUUIDPtr(r.FolderID),
		CreatedAt:         r.CreatedAt,
		UpdatedAt:         r.UpdatedAt,
	}
}

func taskAttachmentWithFileRowToEntity(row *taskAttachmentWithFileRow) *attachmentdom.TaskAttachment {
	a := &attachmentdom.TaskAttachment{
		ID:        mustParseUUID(row.ID),
		TaskID:    mustParseUUID(row.TaskID),
		FileID:    mustParseUUID(row.FileID),
		CreatedBy: stringPtrToUUIDPtr(row.CreatedBy),
		CreatedAt: row.CreatedAt,
	}
	f := &attachmentdom.File{
		ID:                mustParseUUID(row.FileIDJoin),
		StorageKey:        row.FileStorageKey,
		Bucket:            row.FileBucket,
		FileName:          row.FileFileName,
		ContentType:       row.FileContentType,
		FileSize:          row.FileFileSize,
		UploadStatus:      attachmentdom.UploadStatus(row.FileUploadStatus),
		MultipartUploadID: row.FileMultipartUpload,
		UploadedBy:        stringPtrToUUIDPtr(row.FileUploadedBy),
		CreatedAt:         row.FileCreatedAt,
		UpdatedAt:         row.FileUpdatedAt,
	}
	a.File = f
	return a
}

func uuidPtrToStringPtr(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func stringPtrToUUIDPtr(s *string) *uuid.UUID {
	if s == nil {
		return nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return nil
	}
	return &id
}

func mustParseUUID(s string) uuid.UUID {
	id, _ := uuid.Parse(s)
	return id
}
