package handler

import (
	"context"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// projectShortlist stores the caller's own shortcuts to projects (see
// postgres.ProjectShortlistRepository).
type projectShortlist interface {
	SetStarred(ctx context.Context, accountID, projectID uuid.UUID, starred bool) error
	RecordOpened(ctx context.Context, accountID, projectID uuid.UUID) error
	List(ctx context.Context, accountID uuid.UUID, allProjects bool) (starred, recent []*projectdom.Project, err error)
}

// WithProjectShortlist wires the star, opened and shortlist endpoints.
func WithProjectShortlist(s projectShortlist) ProjectHandlerOption {
	return func(h *ProjectHandler) { h.shortlist = s }
}

// StarProject handles PUT /projects/:projectId/star.
func (h *ProjectHandler) StarProject(w http.ResponseWriter, r *http.Request) {
	var req dto.StarProjectRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.Starred == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "starred is required"))
		return
	}
	h.changeShortlist(w, r, func(ctx context.Context, accountID, projectID uuid.UUID) error {
		return h.shortlist.SetStarred(ctx, accountID, projectID, *req.Starred)
	})
}

// RecordProjectOpened handles PUT /projects/:projectId/opened.
func (h *ProjectHandler) RecordProjectOpened(w http.ResponseWriter, r *http.Request) {
	h.changeShortlist(w, r, func(ctx context.Context, accountID, projectID uuid.UUID) error {
		return h.shortlist.RecordOpened(ctx, accountID, projectID)
	})
}

func (h *ProjectHandler) changeShortlist(w http.ResponseWriter, r *http.Request, change func(ctx context.Context, accountID, projectID uuid.UUID) error) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.requireShortlist(); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := change(r.Context(), accountID, id); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// GetMyProjectShortlist handles GET /users/me/project-shortlist. It holds only
// projects GET /projects would list for the caller.
func (h *ProjectHandler) GetMyProjectShortlist(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	if err := h.requireShortlist(); err != nil {
		presenter.Error(w, r, err)
		return
	}
	allProjects, err := h.hasPlatformProjectsRead(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	starred, recent, err := h.shortlist.List(r.Context(), accountID, allProjects)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// Counted together, so that both lists cost one query.
	projects := h.toProjectResponses(r.Context(), slices.Concat(starred, recent))
	if includesOpenTaskCount(r) {
		if err := h.addOpenTaskCounts(r, projects); err != nil {
			presenter.Error(w, r, err)
			return
		}
	}
	presenter.OK(w, r, dto.ProjectShortlistResponse{
		Starred: projects[:len(starred)],
		Recent:  projects[len(starred):],
	})
}

func (h *ProjectHandler) requireShortlist() error {
	if h.shortlist == nil {
		return apierr.New(apierr.CodeInternalError, "project shortlist is not available")
	}
	return nil
}
