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

// MaxUploadSize is the largest file that can be uploaded: task attachments,
// document files, annotation screenshots and the file manager. Avatars and
// logos have the smaller MaxAvatarUploadSize.
const MaxUploadSize int64 = 5 * 1024 * 1024 * 1024 // 5 GiB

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

// TaskAttachment is a File of a Task: one in the task's folder or a subfolder.
type TaskAttachment struct {
	// ID is the file's id, or for an attachment from before migration 000115 the
	// id it had then, which saved links use.
	ID        uuid.UUID
	TaskID    uuid.UUID
	FileID    uuid.UUID
	CreatedBy *uuid.UUID
	CreatedAt time.Time
	// Eagerly-loaded file details (populated by ListTaskAttachments).
	File *File
	// FolderPath leads from the task's folder down to File.FolderID, and is empty
	// for a file directly in the task's folder.
	FolderPath []Folder
}

// Folder names a folder inside a task's folder.
type Folder struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}
