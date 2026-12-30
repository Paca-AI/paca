package handler

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// projectAccessRequests files and decides requests to be let into a project
// (see projectsvc.AccessRequests).
type projectAccessRequests interface {
	Request(ctx context.Context, projectID, accountID uuid.UUID, message string) error
	List(ctx context.Context, projectID uuid.UUID) ([]*projectdom.AccessRequest, error)
	Decline(ctx context.Context, projectID, accountID, actorID uuid.UUID) error
}

// WithProjectAccessRequests wires the access request endpoints.
func WithProjectAccessRequests(s projectAccessRequests) ProjectHandlerOption {
	return func(h *ProjectHandler) { h.accessRequests = s }
}

// RequestAccess handles POST /projects/:projectId/access-requests. The answer
// is the same whether or not the project exists.
func (h *ProjectHandler) RequestAccess(w http.ResponseWriter, r *http.Request) {
	accountID, projectID, ok := h.accessRequestTarget(w, r)
	if !ok {
		return
	}
	var req dto.CreateProjectAccessRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	message := strings.TrimSpace(req.Message)
	if utf8.RuneCountInString(message) > projectdom.MaxAccessRequestMessage {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, fmt.Sprintf("message must be at most %d characters", projectdom.MaxAccessRequestMessage)))
		return
	}
	if err := h.accessRequests.Request(r.Context(), projectID, accountID, message); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// ListAccessRequests handles GET /projects/:projectId/access-requests.
func (h *ProjectHandler) ListAccessRequests(w http.ResponseWriter, r *http.Request) {
	_, projectID, ok := h.accessRequestTarget(w, r)
	if !ok {
		return
	}
	requests, err := h.accessRequests.List(r.Context(), projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items := make([]dto.ProjectAccessRequestResponse, 0, len(requests))
	for _, q := range requests {
		items = append(items, dto.ProjectAccessRequestResponse{
			UserID: q.AccountID, Username: q.Username, FullName: q.FullName,
			AvatarThumbURL: h.resolveAvatar(r.Context(), q.AvatarThumbKey),
			Message:        q.Message, CreatedAt: q.CreatedAt,
		})
	}
	presenter.OK(w, r, dto.ProjectAccessRequestsResponse{Items: items})
}

// DeclineAccessRequest handles DELETE /projects/:projectId/access-requests/:userId.
func (h *ProjectHandler) DeclineAccessRequest(w http.ResponseWriter, r *http.Request) {
	actorID, projectID, ok := h.accessRequestTarget(w, r)
	if !ok {
		return
	}
	accountID, err := uuid.Parse(chi.URLParam(r, "userId"))
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid user id"))
		return
	}
	if err := h.accessRequests.Decline(r.Context(), projectID, accountID, actorID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// accessRequestTarget returns the caller and the project of an access request
// endpoint, or answers the request itself and returns false.
func (h *ProjectHandler) accessRequestTarget(w http.ResponseWriter, r *http.Request) (callerID, projectID uuid.UUID, ok bool) {
	callerID, ok = requireAccountID(w, r)
	if !ok {
		return uuid.Nil, uuid.Nil, false
	}
	projectID, err := parseProjectID(r)
	if err == nil && h.accessRequests == nil {
		err = apierr.New(apierr.CodeInternalError, "access requests are not available")
	}
	if err != nil {
		presenter.Error(w, r, err)
		return uuid.Nil, uuid.Nil, false
	}
	return callerID, projectID, true
}
