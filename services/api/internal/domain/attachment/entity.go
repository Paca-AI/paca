// Package attachmentdom defines the file/attachment aggregate and its domain contracts.
package attachmentdom

import (
	"time"

	"github.com/google/uuid"
)

// UploadStatus represents the lifecycle of a file upload.
type UploadStatus string

// Upload status values for the File lifecycle.
const (
	UploadStatusPending  UploadStatus = "pending"
	UploadStatusUploaded UploadStatus = "uploaded"
	UploadStatusFailed   UploadStatus = "failed"
)

// MaxAttachmentContentSize bounds how large a file GetAttachmentContent will
// read into memory. This is a hard backend ceiling, set comfortably above
// the MCP server's own inline-read limits (2 MiB text / 5 MiB images) so
// those remain the binding constraint in practice.
const MaxAttachmentContentSize = 10 * 1024 * 1024 // 10 MiB

// File is the central metadata record for every object stored in the
// object store.  It is shared across all entities that can hold attachments.
type File struct {
	ID                uuid.UUID
	StorageKey        string
	Bucket            string
	FileName          string
	ContentType       string
	FileSize          int64
	UploadStatus      UploadStatus
	MultipartUploadID *string
	UploadedBy        *uuid.UUID
	// ProjectID and FolderID place the file in the file manager at creation:
	// only the file manager's own uploads set them (the database derives them
	// for task attachments, doc images and annotation screenshots).
	ProjectID *uuid.UUID
	FolderID  *uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TaskAttachment is a File of a Task: one in the task's folder, or an annotation
// screenshot linked to the task.
type TaskAttachment struct {
	// ID is the id of the task_attachments row when there is one (uploads from
	// before the folder became the source, and screenshots), else the file's id.
	ID        uuid.UUID
	TaskID    uuid.UUID
	FileID    uuid.UUID
	CreatedBy *uuid.UUID
	CreatedAt time.Time
	// Eagerly-loaded file details (populated by ListTaskAttachments).
	File *File
}
