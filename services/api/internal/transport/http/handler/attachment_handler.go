package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	filedom "github.com/Paca-AI/api/internal/domain/file"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// AttachmentHandler handles task-attachment endpoints.
type AttachmentHandler struct {
	svc      attachmentdom.Service
	folders  taskFolders
	activity taskdom.ActivityRecorder
}

// taskFolders is the part of the file manager that keeps the folders a task's
// attachments are sorted into.
type taskFolders interface {
	TaskFolders(ctx context.Context, projectID, taskID uuid.UUID) (*filedom.TaskFolders, error)
	CreateTaskFolder(ctx context.Context, projectID, taskID, actor uuid.UUID, parentID *uuid.UUID, name string) (*filedom.Node, error)
}

// NewAttachmentHandler returns an AttachmentHandler wired to the attachment
// service, to the file manager for the folders, and to the task activity log,
// which gets an entry for every attachment added or removed.
func NewAttachmentHandler(svc attachmentdom.Service, folders taskFolders, activity taskdom.ActivityRecorder) *AttachmentHandler {
	return &AttachmentHandler{svc: svc, folders: folders, activity: activity}
}

// InitiateUpload handles POST /projects/:projectId/tasks/:taskId/attachments/initiate-upload.
// It creates a pending file record and returns either a single presigned PUT URL
// (for files < 5 MiB) or a multipart upload session with per-part URLs.
func (h *AttachmentHandler) InitiateUpload(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.InitiateAttachmentUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.FileName == "" || req.ContentType == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "file_name and content_type are required"))
		return
	}
	if req.FileSize <= 0 {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "file_size must be greater than 0"))
		return
	}

	uploaderID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	session, err := h.svc.InitiateUpload(r.Context(), projectID, attachmentdom.InitiateUploadInput{
		TaskID:      taskID,
		FileName:    req.FileName,
		ContentType: req.ContentType,
		FileSize:    req.FileSize,
		UploadedBy:  uploaderID,
		FolderID:    req.FolderID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	presenter.Created(w, r, dto.UploadSessionFromDomain(session))
}

// CompleteUpload handles POST /projects/:projectId/tasks/:taskId/attachments/complete-upload.
// The client calls this after successfully uploading the file (or all parts) to
// the object store.  For multipart uploads the completed parts (with ETags) must
// be supplied so the server can reassemble the object.
func (h *AttachmentHandler) CompleteUpload(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.CompleteUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.FileID == uuid.Nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "file_id is required"))
		return
	}

	parts := make([]attachmentdom.CompletedPart, 0, len(req.Parts))
	for _, p := range req.Parts {
		parts = append(parts, attachmentdom.CompletedPart{
			PartNumber: p.PartNumber,
			ETag:       p.ETag,
		})
	}

	attachment, err := h.svc.CompleteUpload(r.Context(), projectID, attachmentdom.CompleteUploadInput{
		FileID:   req.FileID,
		TaskID:   taskID,
		UploadID: req.UploadID,
		Parts:    parts,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	h.recordActivity(r, projectID, taskID, taskdom.ActivityTypeAttachmentAdded, attachment)

	presenter.Created(w, r, dto.TaskAttachmentFromEntity(attachment))
}

// ListFolders handles GET /projects/:projectId/tasks/:taskId/attachments/folders:
// every folder the task's attachments are sorted into, as a flat list.
func (h *AttachmentHandler) ListFolders(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	folders, err := h.folders.TaskFolders(r.Context(), projectID, taskID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.TaskFoldersFromEntity(folders))
}

// CreateFolder handles POST /projects/:projectId/tasks/:taskId/attachments/folders.
// Without a parent_id the folder goes into the task's own folder.
func (h *AttachmentHandler) CreateFolder(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.CreateFileFolderRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	actorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	folder, err := h.folders.CreateTaskFolder(r.Context(), projectID, taskID, actorID, req.ParentID, req.Name)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.TaskFolderResponse{ID: folder.ID, ParentID: *folder.ParentID, Name: folder.Name})
}

// ListTaskAttachments handles GET /projects/:projectId/tasks/:taskId/attachments.
// With ?folder_id= only the files directly in that folder of the task are listed.
func (h *AttachmentHandler) ListTaskAttachments(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	pageSize, err := parsePageSize(r, 30, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var folderID *uuid.UUID
	if raw := r.URL.Query().Get("folder_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid folder_id"))
			return
		}
		folderID = &id
	}
	cursor := parseCursorParam(r)
	attachments, hasMore, total, err := h.svc.ListTaskAttachments(r.Context(), projectID, taskID, folderID, cursor, pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	resp := make([]dto.TaskAttachmentResponse, 0, len(attachments))
	for _, a := range attachments {
		resp = append(resp, dto.TaskAttachmentFromEntity(a))
	}
	var nextCursor *string
	if hasMore && len(attachments) > 0 {
		c := attachmentdom.EncodeCursor(attachments[len(attachments)-1])
		nextCursor = &c
	}
	presenter.OK(w, r, map[string]any{"items": resp, "page_size": pageSize, "next_cursor": nextCursor, "total_count": total})
}

// GetTaskAttachment handles GET /projects/:projectId/tasks/:taskId/attachments/:attachmentId.
func (h *AttachmentHandler) GetTaskAttachment(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	attachmentID, err := parseAttachmentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	a, err := h.svc.GetTaskAttachment(r.Context(), projectID, taskID, attachmentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.TaskAttachmentFromEntity(a))
}

// GetDownloadURL handles GET /projects/:projectId/tasks/:taskId/attachments/:attachmentId/download-url.
// Returns a short-lived presigned URL valid for 15 minutes.
// Add ?download=true to receive a URL with Content-Disposition: attachment
// so the browser forces a file download instead of inline preview.
func (h *AttachmentHandler) GetDownloadURL(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	attachmentID, err := parseAttachmentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	forceDownload := r.URL.Query().Get("download") == "true"

	url, err := h.svc.GetDownloadURL(r.Context(), projectID, taskID, attachmentID, 15*time.Minute, forceDownload)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	presenter.OK(w, r, dto.DownloadURLResponse{URL: url})
}

// GetAttachmentContent handles GET /projects/:projectId/tasks/:taskId/attachments/:attachmentId/content.
// Unlike GetDownloadURL, this streams the file's bytes directly through the
// API rather than handing back a presigned object-store URL — the right path
// for server-side callers (e.g. the MCP server) that may not have network
// access to the object store's public-facing endpoint.
//
// contentType comes from attacker-controlled upload metadata, so the response
// always forces X-Content-Type-Options: nosniff and Content-Disposition:
// attachment — unlike GetDownloadURL, this endpoint has no forceDownload=false
// inline-preview mode, since nothing here is meant to be rendered by a browser.
func (h *AttachmentHandler) GetAttachmentContent(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	attachmentID, err := parseAttachmentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	data, contentType, err := h.svc.GetAttachmentContent(r.Context(), projectID, taskID, attachmentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", "attachment")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// DeleteTaskAttachment handles DELETE /projects/:projectId/tasks/:taskId/attachments/:attachmentId.
func (h *AttachmentHandler) DeleteTaskAttachment(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseTaskID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	attachmentID, err := parseAttachmentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	// Read first: the activity entry names the file.
	attachment, err := h.svc.GetTaskAttachment(r.Context(), projectID, taskID, attachmentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteTaskAttachment(r.Context(), projectID, taskID, attachmentID); err != nil {
		presenter.Error(w, r, err)
		return
	}

	h.recordActivity(r, projectID, taskID, taskdom.ActivityTypeAttachmentRemoved, attachment)

	presenter.NoContent(w)
}

// --- helpers ---------------------------------------------------------------

// recordActivity adds an entry to the task's activity log (best-effort). The
// same entry starts "attachment added" automations and refreshes open clients.
func (h *AttachmentHandler) recordActivity(r *http.Request, projectID, taskID uuid.UUID, activityType taskdom.ActivityType, a *attachmentdom.TaskAttachment) {
	actorID, ok := middleware.ActorIDFromContext(r.Context())
	if !ok {
		return
	}
	var content json.RawMessage
	if a.File != nil {
		content = taskdom.AttachmentContent(a.File.FileName, a.File.FileSize)
	}
	_ = h.activity.RecordActivity(r.Context(), taskdom.RecordActivityInput{
		TaskID:       taskID,
		ProjectID:    projectID,
		ActorID:      &actorID,
		ActivityType: activityType,
		Content:      content,
	})
}

func parseAttachmentID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "attachmentId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid attachment id")
	}
	return id, nil
}
