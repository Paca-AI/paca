package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	importdom "github.com/Paca-AI/api/internal/domain/importer"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// ProjectImportHandler serves project imports. Permission checks live in the
// router (projects:import and projects:create to start one, project access to
// follow it); this handler only parses, calls the service and renders.
type ProjectImportHandler struct {
	svc importdom.Service
}

// NewProjectImportHandler returns a handler over svc.
func NewProjectImportHandler(svc importdom.Service) *ProjectImportHandler {
	return &ProjectImportHandler{svc: svc}
}

func jiraConnection(req dto.JiraConnectionRequest) importdom.JiraConnection {
	return importdom.JiraConnection{Site: req.Site, Email: req.Email, Token: req.APIToken}
}

// PreviewJira handles POST /imports/jira/preview: it connects to Jira and
// describes the project, so the person importing can check it is the right
// one before starting.
func (h *ProjectImportHandler) PreviewJira(w http.ResponseWriter, r *http.Request) {
	var req dto.JiraPreviewRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	p, err := h.svc.PreviewJira(r.Context(), jiraConnection(req.JiraConnectionRequest), req.ProjectKey)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.JiraPreviewFromDomain(p))
}

// StartJira handles POST /imports/jira: it creates the project and queues the
// import into it, answering 202 with the import for the client to follow.
func (h *ProjectImportHandler) StartJira(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.StartJiraImportRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	imp, err := h.svc.StartJira(r.Context(), importdom.StartJiraInput{
		Connection:   jiraConnection(req.JiraConnectionRequest),
		ProjectKey:   req.ProjectKey,
		Name:         req.Name,
		TaskIDPrefix: req.TaskIDPrefix,
		Options:      importdom.Options{People: req.People},
		RequestedBy:  accountID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Accepted(w, r, dto.ProjectImportFromEntity(imp))
}

// ListImports handles GET /projects/:projectId/imports, newest first.
func (h *ProjectImportHandler) ListImports(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items, err := h.svc.List(r.Context(), projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.ProjectImportResponse, 0, len(items))
	for _, imp := range items {
		resp = append(resp, dto.ProjectImportFromEntity(imp))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// GetImport handles GET /projects/:projectId/imports/:importId.
func (h *ProjectImportHandler) GetImport(w http.ResponseWriter, r *http.Request) {
	projectID, importID, err := parseImportIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	imp, err := h.svc.Get(r.Context(), projectID, importID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.ProjectImportFromEntity(imp))
}

// RetryImport handles POST /projects/:projectId/imports/:importId/retry: a
// failed import continues where it stopped.
func (h *ProjectImportHandler) RetryImport(w http.ResponseWriter, r *http.Request) {
	projectID, importID, err := parseImportIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	imp, err := h.svc.Retry(r.Context(), projectID, importID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Accepted(w, r, dto.ProjectImportFromEntity(imp))
}

func parseImportIDs(r *http.Request) (projectID, importID uuid.UUID, err error) {
	if projectID, err = parseProjectID(r); err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	importID, err = uuid.Parse(chi.URLParam(r, "importId"))
	if err != nil {
		return uuid.Nil, uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid import id")
	}
	return projectID, importID, nil
}
