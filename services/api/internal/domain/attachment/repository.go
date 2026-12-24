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
	// of its folder, and the annotation screenshots linked to it) with their file
	// metadata, ordered by created_at then id ascending. cursorAfter is the
	// cursor from EncodeCursor (nil for the first page); hasMore reports whether
	// more follow and total counts every attachment of the task.
	ListTaskAttachments(ctx context.Context, taskID uuid.UUID, cursorAfter *string, limit int) (attachments []*TaskAttachment, hasMore bool, total int, err error)
	// FindTaskAttachment returns ErrAttachmentNotFound for an attachment of
	// another task.
	FindTaskAttachment(ctx context.Context, taskID, id uuid.UUID) (*TaskAttachment, error)
	// LinkFileToTask attaches a file that lives outside the task's folder. A file
	// uploaded to the task needs no link: its folder makes it an attachment. The
	// newest link wins: retrying to make a task from an annotation can leave the
	// screenshot on a first task that the annotation does not point to.
	LinkFileToTask(ctx context.Context, taskID, fileID uuid.UUID) error
	// DeleteTaskAttachment trashes a file of the task's folder and unlinks any
	// other. Returns ErrAttachmentNotFound for an attachment of another task.
	DeleteTaskAttachment(ctx context.Context, taskID, id uuid.UUID) error
}
