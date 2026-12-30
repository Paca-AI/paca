package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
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
	FileFolderID        *string   `db:"file_folder_id"`
	FolderPath          []byte    `db:"folder_path"`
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
	// The trigger on files puts an upload for a task in the task's own folder.
	if err == nil && f.FolderID != nil {
		_, err = r.db.ExecContext(ctx, `UPDATE files SET folder_id = $2 WHERE id = $1 AND source = 'task_attachment'`, f.ID, *f.FolderID)
	}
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
// An upload whose folder was trashed meanwhile is not found.
func (r *AttachmentRepository) UpdateFileStatus(ctx context.Context, id uuid.UUID, status attachmentdom.UploadStatus, multipartUploadID *string) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE files SET upload_status = $1, multipart_upload_id = $2, updated_at = $3 WHERE id = $4 AND deleted_at IS NULL`,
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

// taskFilesCTE defines dirs, the folder of task $1 and its subfolders with the
// path to each, and task_files, the ids of the files in them: the task's
// attachments. The deleted_at conditions
// and ANY (ARRAY(...)) let Postgres use the partial indexes on parent_id and
// folder_id; an IN over the CTE reads all of files.
const taskFilesCTE = `
	WITH RECURSIVE dirs AS (
		SELECT id, '[]'::jsonb AS path FROM file_folders WHERE task_id = $1
		UNION ALL
		SELECT c.id, dirs.path || jsonb_build_object('id', c.id, 'name', c.name) FROM file_folders c JOIN dirs ON c.parent_id = dirs.id WHERE c.deleted_at IS NULL
	), task_files AS (
		SELECT id FROM files WHERE folder_id = ANY (ARRAY(SELECT id FROM dirs)) AND deleted_at IS NULL
	)`

// taskAttachmentFromSQL selects the attachments of task $1.
const taskAttachmentFromSQL = `
	FROM task_files
	JOIN files f ON f.id = task_files.id AND f.upload_status = 'uploaded' AND f.deleted_at IS NULL`

// taskAttachmentIDSQL is the id an attachment is known by: the one it had before
// 000115 when there is one, because saved links use it, else its file's.
const taskAttachmentIDSQL = `COALESCE(f.attachment_id, f.id)`

const taskAttachmentSelectSQL = taskFilesCTE + `
	SELECT
		` + taskAttachmentIDSQL + ` AS id, $1::uuid AS task_id, f.id AS file_id,
		f.uploaded_by AS created_by, f.created_at AS created_at,
		f.id AS file_id_join, f.storage_key AS file_storage_key, f.bucket AS file_bucket,
		f.file_name AS file_file_name, f.content_type AS file_content_type,
		f.file_size AS file_file_size, f.upload_status AS file_upload_status,
		f.multipart_upload_id AS file_multipart_upload_id, f.uploaded_by AS file_uploaded_by,
		f.created_at AS file_created_at, f.updated_at AS file_updated_at,
		f.folder_id AS file_folder_id, (SELECT path FROM dirs WHERE dirs.id = f.folder_id) AS folder_path` + taskAttachmentFromSQL

// ListTaskAttachments returns one page of the task's attachments, with the
// associated file metadata eagerly loaded, ordered by (created_at, id)
// ascending. With folderID only the files directly in that folder of the task are
// listed. The total counts every attachment of the task, or of the folder.
func (r *AttachmentRepository) ListTaskAttachments(ctx context.Context, taskID uuid.UUID, folderID *uuid.UUID, cursorAfter *string, limit int) ([]*attachmentdom.TaskAttachment, bool, int, error) {
	if limit <= 0 {
		limit = 30
	}
	sink := &argList{args: []any{taskID.String()}}
	inFolder := ` WHERE TRUE`
	if folderID != nil {
		inFolder = ` WHERE f.folder_id = ` + sink.addArg(*folderID)
	}
	var total int
	if err := r.db.GetContext(ctx, &total, taskFilesCTE+` SELECT COUNT(*)`+taskAttachmentFromSQL+inFolder, sink.args...); err != nil {
		return nil, false, 0, fmt.Errorf("attachment repo: count task attachments: %w", err)
	}
	q := taskAttachmentSelectSQL + inFolder
	if cursorAfter != nil {
		at, id, err := attachmentdom.DecodeCursor(*cursorAfter)
		if err != nil {
			return nil, false, 0, err
		}
		q += ` AND (f.created_at, ` + taskAttachmentIDSQL + `) > (` + sink.addArg(at) + `, ` + sink.addArg(id.String()) + `::uuid)`
	}
	q += ` ORDER BY f.created_at, ` + taskAttachmentIDSQL + ` LIMIT ` + sink.addArg(limit+1)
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
	err := r.db.GetContext(ctx, &row, taskAttachmentSelectSQL+` WHERE `+taskAttachmentIDSQL+` = $2`, taskID.String(), id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("attachment repo: find task attachment: %w", err)
	}
	return taskAttachmentWithFileRowToEntity(&row), nil
}

// TaskHasFolder reports whether the folder is the task's folder or lies in it,
// and is not in the trash.
func (r *AttachmentRepository) TaskHasFolder(ctx context.Context, taskID, folderID uuid.UUID) (bool, error) {
	var ok bool
	if err := r.db.GetContext(ctx, &ok, taskFilesCTE+` SELECT EXISTS (SELECT 1 FROM dirs WHERE id = $2)`, taskID, folderID); err != nil {
		return false, fmt.Errorf("attachment repo: task has folder: %w", err)
	}
	return ok, nil
}

// MoveFileToTaskFolder attaches an existing file to the task by moving it into
// the task's folder, which is created if the task has none yet. It takes a
// screenshot that is on no task: one that a task has stays there, also when
// another annotation uses it, and is ErrFileNotFound.
func (r *AttachmentRepository) MoveFileToTaskFolder(ctx context.Context, taskID, fileID uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE files f
		   SET folder_id = file_ensure_task_folder(t.id), project_id = t.project_id, updated_at = NOW()
		  FROM tasks t
		 WHERE t.id = $1 AND f.id = $2
		   AND (f.folder_id IS NULL OR EXISTS (SELECT 1 FROM file_folders d WHERE d.id = f.folder_id AND d.system_key = 'annotations'))`, taskID.String(), fileID.String())
	if err != nil {
		return fmt.Errorf("attachment repo: move file to task folder: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return attachmentdom.ErrFileNotFound
	}
	return nil
}

// DeleteTaskAttachment moves the attachment's file to the trash; restoring it
// brings the attachment back. A screenshot goes back to the project's screenshot
// folder instead: its annotation still uses it, and the trash is emptied.
func (r *AttachmentRepository) DeleteTaskAttachment(ctx context.Context, taskID, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, taskFilesCTE+`
		UPDATE files f
		   SET updated_at = NOW(),
		       deleted_at = CASE WHEN f.source <> 'annotation' THEN NOW() END,
		       folder_id  = CASE WHEN f.source <> 'annotation' THEN f.folder_id
		                         ELSE file_ensure_system_folder(f.project_id, 'annotations', 'Annotation screenshots') END
		 WHERE f.id IN (SELECT id FROM task_files) AND `+taskAttachmentIDSQL+` = $2
		   AND f.upload_status = 'uploaded' AND f.deleted_at IS NULL`, taskID.String(), id.String())
	if err != nil {
		return fmt.Errorf("attachment repo: delete task attachment: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return attachmentdom.ErrAttachmentNotFound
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
		FolderID:          stringPtrToUUIDPtr(row.FileFolderID),
		CreatedAt:         row.FileCreatedAt,
		UpdatedAt:         row.FileUpdatedAt,
	}
	a.File = f
	// Built by the query itself (taskFilesCTE).
	_ = json.Unmarshal(row.FolderPath, &a.FolderPath)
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
