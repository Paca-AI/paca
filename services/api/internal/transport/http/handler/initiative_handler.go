package handler

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	initiativedom "github.com/Paca-AI/api/internal/domain/initiative"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// InitiativeScoper is the part of *iam.Authorizer this handler filters with.
type InitiativeScoper interface {
	ListScopes(ctx context.Context, p iam.Principal, action string, projectIDs []string, kind string) (map[string]*iam.Node, error)
	ListPlatformScope(ctx context.Context, p iam.Principal, action, kind string) (*iam.Node, error)
}

// InitiativeHandler serves /initiatives. Routes are gated in the router; what
// this handler adds is what a route gate cannot express: the list leaves out
// initiatives a Deny names, and linked work, which spans projects the route
// names none of, is filtered per project.
type InitiativeHandler struct {
	svc    initiativedom.Service
	scoper InitiativeScoper
}

// NewInitiativeHandler returns a handler over svc. Without a list scoper
// nothing is listed and no linked work is ever shown.
func NewInitiativeHandler(svc initiativedom.Service) *InitiativeHandler {
	return &InitiativeHandler{svc: svc}
}

// WithListScoper sets the authorizer that decides which tasks are readable.
func (h *InitiativeHandler) WithListScoper(s InitiativeScoper) *InitiativeHandler {
	h.scoper = s
	return h
}

// workContext returns r's context carrying the caller's tasks:read scope in
// every project behind the initiatives. The scopes are always attached (empty
// when nothing can be resolved): the repository treats a context without them
// as an internal, unrestricted caller.
func (h *InitiativeHandler) workContext(r *http.Request, initiativeIDs []uuid.UUID) (context.Context, error) {
	if h.scoper == nil {
		return h.taskContext(r, nil)
	}
	projectIDs, err := h.svc.ProjectIDs(r.Context(), initiativeIDs)
	if err != nil {
		return nil, err
	}
	return h.taskContext(r, projectIDs)
}

func (h *InitiativeHandler) taskContext(r *http.Request, projectIDs []uuid.UUID) (context.Context, error) {
	scopes := map[string]*iam.Node{}
	if h.scoper != nil && len(projectIDs) > 0 {
		principal, err := middleware.IAMPrincipalFrom(r)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(projectIDs))
		for i, id := range projectIDs {
			ids[i] = id.String()
		}
		scopes, err = h.scoper.ListScopes(r.Context(), principal, string(iam.ActionTasksRead), ids, "task")
		if err != nil {
			return nil, err
		}
	}
	return iam.WithProjectScopes(r.Context(), "task", scopes), nil
}

// listContext returns r's context carrying the caller's initiatives:read
// scope. One is always attached, for the reason workContext gives.
func (h *InitiativeHandler) listContext(r *http.Request) (context.Context, error) {
	scope := iam.False()
	if h.scoper != nil {
		principal, err := middleware.IAMPrincipalFrom(r)
		if err != nil {
			return nil, err
		}
		scope, err = h.scoper.ListPlatformScope(r.Context(), principal, string(iam.ActionInitiativesRead), "initiative")
		if err != nil {
			return nil, err
		}
	}
	return iam.WithScope(r.Context(), "initiative", scope), nil
}

// respond renders initiatives with the work the caller may see.
func (h *InitiativeHandler) respond(r *http.Request, items []*initiativedom.Initiative) ([]dto.InitiativeResponse, error) {
	ids := make([]uuid.UUID, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	ctx, err := h.workContext(r, ids)
	if err != nil {
		return nil, err
	}
	work, err := h.svc.Work(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]dto.InitiativeResponse, len(items))
	for i, it := range items {
		out[i] = dto.InitiativeFromEntity(it, work[it.ID])
	}
	return out, nil
}

func (h *InitiativeHandler) respondOne(w http.ResponseWriter, r *http.Request, item *initiativedom.Initiative, write func(http.ResponseWriter, *http.Request, any)) {
	out, err := h.respond(r, []*initiativedom.Initiative{item})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	write(w, r, out[0])
}

// List handles GET /initiatives.
func (h *InitiativeHandler) List(w http.ResponseWriter, r *http.Request) {
	pageSize, err := parsePageSize(r, 50, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var filter initiativedom.Filter
	for _, s := range splitCommaList(r.URL.Query().Get("status")) {
		filter.Statuses = append(filter.Statuses, initiativedom.Status(s))
	}
	if raw := r.URL.Query().Get("owner_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid owner_id"))
			return
		}
		filter.OwnerID = &id
	}
	ctx, err := h.listContext(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items, next, err := h.svc.List(ctx, filter, r.URL.Query().Get("cursor"), pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	out, err := h.respond(r, items)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, cursorPage(out, next, pageSize))
}

func cursorPage(items any, next string, pageSize int) map[string]any {
	out := map[string]any{"items": items, "page_size": pageSize, "has_more": next != ""}
	if next != "" {
		out["next_cursor"] = next
	}
	return out
}

// Get handles GET /initiatives/{initiativeId}.
func (h *InitiativeHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := parseInitiativeID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	item, err := h.svc.Get(r.Context(), id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.respondOne(w, r, item, presenter.OK)
}

// Create handles POST /initiatives.
func (h *InitiativeHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req dto.CreateInitiativeRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if err := dto.ValidateBlockNoteContent(req.Description.Value); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}
	item, err := h.svc.Create(r.Context(), initiativedom.CreateInput{
		Title:       req.Title,
		Description: req.Description.Value,
		Status:      req.Status,
		Importance:  req.Importance,
		OwnerID:     req.OwnerID,
		StartDate:   req.StartDate.Value,
		TargetDate:  req.TargetDate.Value,
		Metric:      req.Metric.Patch(),
		CreatedBy:   callerIDPtr(r),
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.respondOne(w, r, item, presenter.Created)
}

// Update handles PATCH /initiatives/{initiativeId}.
func (h *InitiativeHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := parseInitiativeID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateInitiativeRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	in := initiativedom.UpdateInput{
		Title:       req.Title,
		Status:      req.Status,
		Importance:  req.Importance,
		OwnerID:     req.OwnerID.Ptr(),
		StartDate:   req.StartDate.Ptr(),
		TargetDate:  req.TargetDate.Ptr(),
		Metric:      req.Metric.Patch(),
		ClearMetric: req.Metric.Set && req.Metric.Value == nil,
	}
	if req.Description.Set {
		if err := dto.ValidateBlockNoteContent(req.Description.Value); err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
			return
		}
		in.Description = &req.Description.Value
	}
	item, err := h.svc.Update(r.Context(), id, in)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.respondOne(w, r, item, presenter.OK)
}

// Delete handles DELETE /initiatives/{initiativeId}.
func (h *InitiativeHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := parseInitiativeID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.Delete(r.Context(), id); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// ListForTask handles GET /projects/{projectId}/tasks/{taskId}/initiatives.
func (h *InitiativeHandler) ListForTask(w http.ResponseWriter, r *http.Request) {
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
	ctx, err := h.listContext(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// The route checks the task itself. The query also walks its parents.
	ctx, err = h.taskContext(r.WithContext(ctx), []uuid.UUID{projectID})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items, err := h.svc.ListForTask(ctx, projectID, taskID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	out := make([]dto.TaskInitiativeResponse, len(items))
	for i, item := range items {
		out[i] = dto.TaskInitiativeResponse{ID: item.ID, Title: item.Title, Inherited: item.Inherited}
	}
	presenter.OK(w, r, map[string]any{"items": out})
}

// ListTasks handles GET /initiatives/{initiativeId}/tasks.
func (h *InitiativeHandler) ListTasks(w http.ResponseWriter, r *http.Request) {
	id, err := parseInitiativeID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, 50, 200)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	ctx, err := h.workContext(r, []uuid.UUID{id})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items, next, err := h.svc.ListTasks(ctx, id, r.URL.Query().Get("cursor"), pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	out := make([]dto.InitiativeTaskResponse, len(items))
	for i, it := range items {
		out[i] = dto.InitiativeTaskFromEntity(it)
	}
	presenter.OK(w, r, cursorPage(out, next, pageSize))
}

// AddProject handles PUT /initiatives/{initiativeId}/projects/{projectId}.
func (h *InitiativeHandler) AddProject(w http.ResponseWriter, r *http.Request) {
	h.link(w, r, func(id uuid.UUID) error {
		projectID, err := parseProjectID(r)
		if err != nil {
			return err
		}
		return h.svc.AddProject(r.Context(), id, projectID, callerIDPtr(r))
	})
}

// RemoveProject handles DELETE /initiatives/{initiativeId}/projects/{projectId}.
func (h *InitiativeHandler) RemoveProject(w http.ResponseWriter, r *http.Request) {
	h.link(w, r, func(id uuid.UUID) error {
		projectID, err := parseProjectID(r)
		if err != nil {
			return err
		}
		return h.svc.RemoveProject(r.Context(), id, projectID)
	})
}

// AddTask handles PUT /initiatives/{initiativeId}/projects/{projectId}/tasks/{taskId}.
func (h *InitiativeHandler) AddTask(w http.ResponseWriter, r *http.Request) {
	h.link(w, r, func(id uuid.UUID) error {
		projectID, err := parseProjectID(r)
		if err != nil {
			return err
		}
		taskID, err := parseTaskID(r)
		if err != nil {
			return err
		}
		return h.svc.AddTask(r.Context(), id, projectID, taskID, callerIDPtr(r))
	})
}

// RemoveTask handles DELETE /initiatives/{initiativeId}/tasks/{taskId}.
func (h *InitiativeHandler) RemoveTask(w http.ResponseWriter, r *http.Request) {
	h.link(w, r, func(id uuid.UUID) error {
		taskID, err := parseTaskID(r)
		if err != nil {
			return err
		}
		return h.svc.RemoveTask(r.Context(), id, taskID)
	})
}

// link runs a link change and answers 204.
func (h *InitiativeHandler) link(w http.ResponseWriter, r *http.Request, do func(initiativeID uuid.UUID) error) {
	id, err := parseInitiativeID(r)
	if err == nil {
		err = do(id)
	}
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

func parseInitiativeID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "initiativeId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid initiative id")
	}
	return id, nil
}

// callerIDPtr is the caller's account, or nil when unknown.
func callerIDPtr(r *http.Request) *uuid.UUID {
	id, ok := middleware.ActorIDFromContext(r.Context())
	if !ok || id == uuid.Nil {
		return nil
	}
	return &id
}
