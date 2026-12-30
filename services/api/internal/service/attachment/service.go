// Package attachmentsvc implements the attachment application service.
package attachmentsvc

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	docdom "github.com/Paca-AI/api/internal/domain/doc"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/storage"
)

// presignedUploadTTL is how long a presigned upload URL remains valid.
const presignedUploadTTL = 1 * time.Hour

// Service is the concrete implementation of attachmentdom.Service.
type Service struct {
	repo        attachmentdom.Repository
	taskChecker attachmentdom.TaskOwnerChecker
	docChecker  attachmentdom.DocOwnerChecker
	store       storage.Client
	bucket      string
}

// New returns a configured attachment service.
func New(repo attachmentdom.Repository, taskChecker attachmentdom.TaskOwnerChecker, docChecker attachmentdom.DocOwnerChecker, store storage.Client, bucket string) *Service {
	return &Service{
		repo:        repo,
		taskChecker: taskChecker,
		docChecker:  docChecker,
		store:       store,
		bucket:      bucket,
	}
}

// InitiateUpload creates a pending File record and returns a presigned upload
// session.  For files >= MultipartThreshold a multipart upload is initiated
// with pre-signed URLs for each part; otherwise a single-part presigned PUT
// URL is returned.
func (s *Service) InitiateUpload(ctx context.Context, projectID uuid.UUID, in attachmentdom.InitiateUploadInput) (*attachmentdom.UploadSession, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, in.TaskID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.FileName) == "" {
		return nil, attachmentdom.ErrFileNameEmpty
	}
	if strings.TrimSpace(in.ContentType) == "" {
		return nil, attachmentdom.ErrContentTypeEmpty
	}
	if in.FileSize <= 0 {
		return nil, attachmentdom.ErrFileSizeZero
	}
	if in.FileSize > attachmentdom.MaxUploadSize {
		return nil, attachmentdom.ErrFileTooLarge
	}
	if err := s.requireFolder(ctx, in.TaskID, in.FolderID); err != nil {
		return nil, err
	}

	fileID := uuid.New()
	// Build a storage key that is unique per file and organised by task.
	safeFileName := sanitizeFileName(in.FileName)
	storageKey := fmt.Sprintf("tasks/%s/%s/%s", in.TaskID.String(), fileID.String(), safeFileName)

	now := time.Now()
	f := &attachmentdom.File{
		ID:           fileID,
		StorageKey:   storageKey,
		Bucket:       s.bucket,
		FileName:     in.FileName,
		ContentType:  in.ContentType,
		FileSize:     in.FileSize,
		UploadStatus: attachmentdom.UploadStatusPending,
		UploadedBy:   &in.UploadedBy,
		FolderID:     in.FolderID,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	if err := s.repo.CreateFile(ctx, f); err != nil {
		return nil, fmt.Errorf("attachment svc: create file: %w", err)
	}

	session := &attachmentdom.UploadSession{FileID: fileID}

	if in.FileSize >= storage.MultipartThreshold {
		// Multipart upload path.
		mu, err := s.store.InitiateMultipartUpload(ctx, s.bucket, storageKey, in.ContentType, in.FileSize, storage.DefaultPartSize, presignedUploadTTL)
		if err != nil {
			return nil, fmt.Errorf("attachment svc: initiate multipart: %w", err)
		}
		// Persist the S3 upload ID so CompleteUpload can reference it.
		if err := s.repo.UpdateFileStatus(ctx, fileID, attachmentdom.UploadStatusPending, &mu.UploadID); err != nil {
			return nil, fmt.Errorf("attachment svc: save upload id: %w", err)
		}
		session.IsMultipart = true
		session.Multipart = mu
	} else {
		// Single-part upload path.
		uploadURL, err := s.store.PresignPutObject(ctx, s.bucket, storageKey, in.ContentType, presignedUploadTTL)
		if err != nil {
			return nil, fmt.Errorf("attachment svc: presign put: %w", err)
		}
		session.UploadURL = uploadURL
	}

	return session, nil
}

// requireFolder refuses a folder that is not in the task's folder: the caller may
// see or change this task's attachments, not another's or the project's files.
func (s *Service) requireFolder(ctx context.Context, taskID uuid.UUID, folderID *uuid.UUID) error {
	if folderID == nil {
		return nil
	}
	ok, err := s.repo.TaskHasFolder(ctx, taskID, *folderID)
	if err != nil {
		return err
	}
	if !ok {
		return attachmentdom.ErrFolderNotInTask
	}
	return nil
}

// CompleteUpload marks the file as uploaded, which makes it an attachment: it is
// already in the task's folder.  For multipart uploads the caller must supply
// the completed parts so the service can call CompleteMultipartUpload on the
// object store.
func (s *Service) CompleteUpload(ctx context.Context, projectID uuid.UUID, in attachmentdom.CompleteUploadInput) (*attachmentdom.TaskAttachment, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, in.TaskID); err != nil {
		return nil, err
	}
	f, err := s.repo.FindFileByID(ctx, in.FileID)
	if err != nil {
		return nil, err
	}
	if !taskFileKeyHasTaskPrefix(f.StorageKey, in.TaskID) {
		return nil, attachmentdom.ErrFileNotFound
	}
	if f.UploadStatus != attachmentdom.UploadStatusPending {
		return nil, attachmentdom.ErrUploadNotPending
	}
	// The folder may have been trashed while the bytes uploaded.
	if err := s.requireFolder(ctx, in.TaskID, f.FolderID); err != nil {
		return nil, err
	}

	switch {
	case f.MultipartUploadID != nil && in.UploadID == nil:
		// File was initiated as multipart but caller did not provide an upload ID.
		return nil, attachmentdom.ErrMultipartUploadIDRequired
	case f.MultipartUploadID == nil && in.UploadID != nil:
		// Caller supplied an upload ID but the file is not a multipart upload.
		return nil, attachmentdom.ErrNotMultipartUpload
	case f.MultipartUploadID != nil && in.UploadID != nil && *in.UploadID != *f.MultipartUploadID:
		// Upload IDs present but refer to different sessions.
		return nil, attachmentdom.ErrUploadIDMismatch
	case f.MultipartUploadID != nil && in.UploadID != nil && len(in.Parts) == 0:
		// Multipart upload requires at least one completed part.
		return nil, attachmentdom.ErrMultipartPartsEmpty
	}

	if in.UploadID != nil {
		// Complete the multipart upload with the storage provider.
		parts := make([]storage.CompletedPart, 0, len(in.Parts))
		for _, p := range in.Parts {
			parts = append(parts, storage.CompletedPart{
				PartNumber: p.PartNumber,
				ETag:       p.ETag,
			})
		}
		if err := s.store.CompleteMultipartUpload(ctx, s.bucket, f.StorageKey, *in.UploadID, parts); err != nil {
			return nil, fmt.Errorf("attachment svc: complete multipart: %w", err)
		}
	}

	// Mark the file as uploaded and clear the multipart upload ID.
	if err := s.repo.UpdateFileStatus(ctx, in.FileID, attachmentdom.UploadStatusUploaded, nil); err != nil {
		return nil, fmt.Errorf("attachment svc: update file status: %w", err)
	}

	a, err := s.repo.FindTaskAttachment(ctx, in.TaskID, in.FileID)
	if err != nil {
		return nil, fmt.Errorf("attachment svc: load task attachment: %w", err)
	}
	return a, nil
}

func taskFileKeyHasTaskPrefix(storageKey string, taskID uuid.UUID) bool {
	return strings.HasPrefix(storageKey, fmt.Sprintf("tasks/%s/", taskID.String()))
}

// GetDownloadURL returns a presigned GET URL for the given attachment's file.
// When forceDownload is true the URL includes a Content-Disposition: attachment
// header so the browser downloads the file rather than previewing it inline.
// Verifies the attachment belongs to taskID before generating the URL.
func (s *Service) GetDownloadURL(ctx context.Context, projectID, taskID, attachmentID uuid.UUID, ttl time.Duration, forceDownload bool) (string, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return "", err
	}
	a, err := s.repo.FindTaskAttachment(ctx, taskID, attachmentID)
	if err != nil {
		return "", err
	}

	f, err := s.repo.FindFileByID(ctx, a.FileID)
	if err != nil {
		return "", err
	}

	// Active content (HTML/SVG/XML/JS/CSS) is always a download, whatever the
	// caller asked for: the content type is uploader-chosen and the storage
	// origin is shared with the app.
	contentDisposition := storage.DownloadDisposition(f.ContentType, f.FileName, forceDownload)

	bucket := f.Bucket
	if bucket == "" {
		bucket = s.bucket
	}

	url, err := s.store.PresignGetObject(ctx, bucket, f.StorageKey, ttl, contentDisposition)
	if err != nil {
		return "", fmt.Errorf("attachment svc: presign get: %w", err)
	}
	return url, nil
}

// GetAttachmentContent reads the attachment's bytes directly from the object
// store (bypassing the presigned-URL flow) and returns them along with the
// file's content type. See the interface doc for why this exists.
func (s *Service) GetAttachmentContent(ctx context.Context, projectID, taskID, attachmentID uuid.UUID) ([]byte, string, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return nil, "", err
	}
	a, err := s.repo.FindTaskAttachment(ctx, taskID, attachmentID)
	if err != nil {
		return nil, "", err
	}

	f, err := s.repo.FindFileByID(ctx, a.FileID)
	if err != nil {
		return nil, "", err
	}
	if f.FileSize > attachmentdom.MaxAttachmentContentSize {
		return nil, "", attachmentdom.ErrAttachmentContentTooLarge
	}

	bucket := f.Bucket
	if bucket == "" {
		bucket = s.bucket
	}

	// f.FileSize is declared by the client at upload-initiation time, but the
	// presigned PUT enforces nothing about the actual object it accepts — a
	// client can declare a small file_size and upload a larger object (see
	// CompleteUpload above, which never re-verifies actual size). Bound the
	// read itself by capping one byte over the limit: if the object is
	// larger, GetObject's io.LimitReader truncates the read at
	// MaxAttachmentContentSize+1 bytes with no error, so the post-read
	// length check below is what actually catches it. Mirrors
	// avatar_service.go's identical guard against the same presigned-PUT gap.
	data, err := s.store.GetObject(ctx, bucket, f.StorageKey, attachmentdom.MaxAttachmentContentSize+1)
	if err != nil {
		return nil, "", fmt.Errorf("attachment svc: get object: %w", err)
	}
	if int64(len(data)) > attachmentdom.MaxAttachmentContentSize {
		return nil, "", attachmentdom.ErrAttachmentContentTooLarge
	}
	return data, f.ContentType, nil
}

// GetTaskAttachment returns one attachment of the task, with its file metadata.
func (s *Service) GetTaskAttachment(ctx context.Context, projectID, taskID, attachmentID uuid.UUID) (*attachmentdom.TaskAttachment, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return nil, err
	}
	return s.repo.FindTaskAttachment(ctx, taskID, attachmentID)
}

// ListTaskAttachments returns one page of the attachments of the given task, or
// of one folder of it.
func (s *Service) ListTaskAttachments(ctx context.Context, projectID, taskID uuid.UUID, folderID *uuid.UUID, cursorAfter *string, limit int) ([]*attachmentdom.TaskAttachment, bool, int, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return nil, false, 0, err
	}
	if err := s.requireFolder(ctx, taskID, folderID); err != nil {
		return nil, false, 0, err
	}
	return s.repo.ListTaskAttachments(ctx, taskID, folderID, cursorAfter, limit)
}

// DeleteTaskAttachment moves the attachment's file to the Files trash, from
// where it can be restored onto the task. An annotation screenshot goes back to
// the project's screenshot folder instead.
func (s *Service) DeleteTaskAttachment(ctx context.Context, projectID, taskID, attachmentID uuid.UUID) error {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return err
	}
	return s.repo.DeleteTaskAttachment(ctx, taskID, attachmentID)
}

// sanitizeFileName strips directory components and replaces path-unsafe
// characters to produce a safe object-key segment.
func sanitizeFileName(name string) string {
	// Keep only the base name to prevent path traversal.
	name = path.Base(name)
	// Replace whitespace with underscores.
	name = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." {
		name = "file"
	}
	return name
}

// --- Task ownership checker --------------------------------------------------

type taskOwnerChecker struct {
	repo taskdom.TaskRepository
}

// NewTaskOwnerChecker returns a attachmentdom.TaskOwnerChecker that validates
// task→project ownership via the task repository.
func NewTaskOwnerChecker(repo taskdom.TaskRepository) attachmentdom.TaskOwnerChecker {
	return &taskOwnerChecker{repo: repo}
}

func (c *taskOwnerChecker) TaskBelongsToProject(ctx context.Context, projectID, taskID uuid.UUID) error {
	t, err := c.repo.FindTaskByID(ctx, taskID)
	if err != nil {
		if errors.Is(err, taskdom.ErrTaskNotFound) {
			return attachmentdom.ErrTaskNotInProject
		}
		return err
	}
	if t.ProjectID != projectID {
		return attachmentdom.ErrTaskNotInProject
	}
	return nil
}

// --- Doc ownership checker --------------------------------------------------

type docOwnerChecker struct {
	repo docdom.DocumentRepository
}

// NewDocOwnerChecker returns a attachmentdom.DocOwnerChecker that validates
// document→project ownership via the document repository.
func NewDocOwnerChecker(repo docdom.DocumentRepository) attachmentdom.DocOwnerChecker {
	return &docOwnerChecker{repo: repo}
}

func (c *docOwnerChecker) DocBelongsToProject(ctx context.Context, projectID, docID uuid.UUID) error {
	d, err := c.repo.FindDocumentByID(ctx, docID)
	if err != nil {
		if errors.Is(err, docdom.ErrDocNotFound) {
			return attachmentdom.ErrDocNotInProject
		}
		return err
	}
	if d.ProjectID != projectID {
		return attachmentdom.ErrDocNotInProject
	}
	return nil
}
