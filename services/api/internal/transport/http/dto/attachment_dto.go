package dto

import (
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	filedom "github.com/Paca-AI/api/internal/domain/file"
	"github.com/Paca-AI/api/internal/platform/storage"
)

// --- Requests ---------------------------------------------------------------

// InitiateUploadRequest is the body for POST .../attachments/initiate-upload.
type InitiateUploadRequest struct {
	FileName    string `json:"file_name"    binding:"required"`
	ContentType string `json:"content_type" binding:"required"`
	FileSize    int64  `json:"file_size"    binding:"required,min=1"`
}

// InitiateAttachmentUploadRequest is the body for POST .../tasks/{id}/attachments/initiate-upload.
type InitiateAttachmentUploadRequest struct {
	InitiateUploadRequest
	// FolderID is a folder inside the task's folder; absent means the task's
	// folder itself.
	FolderID *uuid.UUID `json:"folder_id"`
}

// CompleteUploadRequest is the body for POST .../attachments/complete-upload.
type CompleteUploadRequest struct {
	FileID uuid.UUID `json:"file_id"   binding:"required"`
	// UploadID and Parts are required only for multipart uploads.
	UploadID *string                `json:"upload_id"`
	Parts    []CompletedPartRequest `json:"parts"`
}

// CompletedPartRequest represents one completed multipart upload part.
type CompletedPartRequest struct {
	PartNumber int    `json:"part_number" binding:"required,min=1"`
	ETag       string `json:"etag"        binding:"required"`
}

// --- Responses --------------------------------------------------------------

// PresignedPartResponse represents one presigned part URL.
type PresignedPartResponse struct {
	PartNumber int    `json:"part_number"`
	UploadURL  string `json:"upload_url"`
}

// MultipartUploadResponse carries the session details for a multipart upload.
type MultipartUploadResponse struct {
	UploadID string                  `json:"upload_id"`
	Parts    []PresignedPartResponse `json:"parts"`
}

// UploadSessionResponse is returned by POST .../initiate-upload.
type UploadSessionResponse struct {
	FileID      uuid.UUID                `json:"file_id"`
	IsMultipart bool                     `json:"is_multipart"`
	UploadURL   string                   `json:"upload_url,omitempty"`
	Multipart   *MultipartUploadResponse `json:"multipart,omitempty"`
}

// FileResponse carries file metadata in attachment responses.
type FileResponse struct {
	ID          uuid.UUID `json:"id"`
	FileName    string    `json:"file_name"`
	ContentType string    `json:"content_type"`
	FileSize    int64     `json:"file_size"`
	CreatedAt   time.Time `json:"created_at"`
}

// TaskAttachmentResponse is the list/create response for a task attachment.
type TaskAttachmentResponse struct {
	ID        uuid.UUID     `json:"id"`
	TaskID    uuid.UUID     `json:"task_id"`
	FileID    uuid.UUID     `json:"file_id"`
	CreatedBy *uuid.UUID    `json:"created_by,omitempty"`
	CreatedAt time.Time     `json:"created_at"`
	File      *FileResponse `json:"file,omitempty"`
	// FolderID is the folder the file is in, and FolderPath the folders from the
	// task's own folder (not included) down to it.
	FolderID   *uuid.UUID             `json:"folder_id,omitempty"`
	FolderPath []attachmentdom.Folder `json:"folder_path"`
}

// TaskFolderResponse is one folder inside a task's folder.
type TaskFolderResponse struct {
	ID       uuid.UUID `json:"id"`
	ParentID uuid.UUID `json:"parent_id"`
	Name     string    `json:"name"`
	// FileCount counts the files directly in the folder.
	FileCount int `json:"file_count"`
}

// TaskFoldersResponse is the answer of GET .../attachments/folders. RootID is
// the task's own folder, null while the task has none.
type TaskFoldersResponse struct {
	RootID  *uuid.UUID           `json:"root_id"`
	Folders []TaskFolderResponse `json:"folders"`
}

// DownloadURLResponse wraps a short-lived presigned download URL.
type DownloadURLResponse struct {
	URL string `json:"url"`
}

// --- Converters -------------------------------------------------------------

// UploadSessionFromDomain maps an attachmentdom.UploadSession to a response DTO.
func UploadSessionFromDomain(s *attachmentdom.UploadSession) UploadSessionResponse {
	resp := UploadSessionResponse{
		FileID:      s.FileID,
		IsMultipart: s.IsMultipart,
		UploadURL:   s.UploadURL,
	}
	if s.Multipart != nil {
		resp.Multipart = multipartFromDomain(s.Multipart)
	}
	return resp
}

func multipartFromDomain(mu *storage.MultipartUpload) *MultipartUploadResponse {
	parts := make([]PresignedPartResponse, 0, len(mu.Parts))
	for _, p := range mu.Parts {
		parts = append(parts, PresignedPartResponse{
			PartNumber: p.PartNumber,
			UploadURL:  p.UploadURL,
		})
	}
	return &MultipartUploadResponse{UploadID: mu.UploadID, Parts: parts}
}

// TaskAttachmentFromEntity maps an attachmentdom.TaskAttachment to a response DTO.
func TaskAttachmentFromEntity(a *attachmentdom.TaskAttachment) TaskAttachmentResponse {
	resp := TaskAttachmentResponse{
		ID:        a.ID,
		TaskID:    a.TaskID,
		FileID:    a.FileID,
		CreatedBy: a.CreatedBy,
		CreatedAt: a.CreatedAt,
		// Never null: a file directly in the task's folder has an empty path.
		FolderPath: append([]attachmentdom.Folder{}, a.FolderPath...),
	}
	if a.File != nil {
		f := fileFromEntity(a.File)
		resp.File = &f
		resp.FolderID = a.File.FolderID
	}
	return resp
}

// TaskFoldersFromEntity maps a task's folders to a response, whose list is never
// null.
func TaskFoldersFromEntity(f *filedom.TaskFolders) TaskFoldersResponse {
	out := TaskFoldersResponse{RootID: f.RootID, Folders: make([]TaskFolderResponse, 0, len(f.Folders))}
	for _, d := range f.Folders {
		out.Folders = append(out.Folders, TaskFolderResponse(d))
	}
	return out
}

// FileFromEntity maps an attachmentdom.File to a FileResponse DTO.
func FileFromEntity(f *attachmentdom.File) FileResponse {
	return fileFromEntity(f)
}

func fileFromEntity(f *attachmentdom.File) FileResponse {
	return FileResponse{
		ID:          f.ID,
		FileName:    f.FileName,
		ContentType: f.ContentType,
		FileSize:    f.FileSize,
		CreatedAt:   f.CreatedAt,
	}
}
