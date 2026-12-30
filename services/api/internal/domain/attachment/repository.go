package attachmentdom

import (
	"context"

	"github.com/google/uuid"
)

// Repository is the persistence contract for the attachment aggregate.
type Repository interface {
	FileRepository
	TaskAttachmentRepository
}

// FileRepository defines persistence operations for file metadata.
type FileRepository interface {
	CreateFile(ctx context.Context, f *File) error
	FindFileByID(ctx context.Context, id uuid.UUID) (*File, error)
	UpdateFileStatus(ctx context.Context, id uuid.UUID, status UploadStatus, multipartUploadID *string) error
	DeleteFile(ctx context.Context, id uuid.UUID) error
}

// TaskAttachmentRepository defines persistence operations for task attachments.
type TaskAttachmentRepository interface {
	// ListTaskAttachments returns one page of the task's attachments (the files
	// of its folder and subfolders) with their file metadata, ordered by
	// created_at then id ascending. cursorAfter is the
	// cursor from EncodeCursor (nil for the first page); hasMore reports whether
	// more follow and total counts every attachment of the task. With folderID
	// both cover only the files directly in that folder.
	ListTaskAttachments(ctx context.Context, taskID uuid.UUID, folderID *uuid.UUID, cursorAfter *string, limit int) (attachments []*TaskAttachment, hasMore bool, total int, err error)
	// FindTaskAttachment returns ErrAttachmentNotFound for an attachment of
	// another task.
	FindTaskAttachment(ctx context.Context, taskID, id uuid.UUID) (*TaskAttachment, error)
	// TaskHasFolder reports whether the folder is the task's folder or lies in it,
	// and is not in the trash.
	TaskHasFolder(ctx context.Context, taskID, folderID uuid.UUID) (bool, error)
	// MoveFileToTaskFolder attaches an existing file to the task by moving it into
	// the task's folder. Returns ErrFileNotFound for an unknown file or task, and
	// for a file that is on a task already.
	MoveFileToTaskFolder(ctx context.Context, taskID, fileID uuid.UUID) error
	// DeleteTaskAttachment trashes the file; an annotation's screenshot goes back
	// to the project's screenshot folder instead. Returns ErrAttachmentNotFound
	// for an attachment of another task.
	DeleteTaskAttachment(ctx context.Context, taskID, id uuid.UUID) error
}
