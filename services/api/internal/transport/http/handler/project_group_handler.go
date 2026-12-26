package handler

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// projectGroupActions are what a caller can do with one group. Holding any of
// them also shows the group.
var projectGroupActions = []iam.Action{iam.ActionProjectGroupsRead, iam.ActionProjectGroupsWrite, iam.ActionProjectsCreate}

// ProjectGroupAuthorizer is the part of *iam.Authorizer this handler asks.
type ProjectGroupAuthorizer interface {
	iam.Checker
	AuthorizeMany(ctx context.Context, p iam.Principal, queries []iam.Query) ([]iam.Result, error)
	PossiblyAllowedOn(ctx context.Context, p iam.Principal, action iam.Action, resources []string) ([]bool, error)
	ListPlatformScope(ctx context.Context, p iam.Principal, action, kind string) (*iam.Node, error)
}

// ProjectGroupHandler serves /project-groups. Changing a group is gated in the
// router; which groups are listed depends on the projects the caller sees, so
// that is decided here and applied inside the query.
type ProjectGroupHandler struct {
	svc        projectgroupdom.Service
	authorizer ProjectGroupAuthorizer
}

// NewProjectGroupHandler returns a handler over svc.
func NewProjectGroupHandler(svc projectgroupdom.Service, authorizer ProjectGroupAuthorizer) *ProjectGroupHandler {
	return &ProjectGroupHandler{svc: svc, authorizer: authorizer}
}

// view returns what the caller may see of the groups: a context with the scope of
// the groups their roles cover, and the projects they see.
func (h *ProjectGroupHandler) view(r *http.Request) (context.Context, projectgroupdom.Viewer, error) {
	ctx := r.Context()
	viewer := projectgroupdom.Viewer{}
	accountID, ok := middleware.ActorIDFromContext(ctx)
	if !ok {
		return nil, viewer, apierr.New(apierr.CodeUnauthenticated, "unauthenticated")
	}
	principal, err := middleware.IAMPrincipalFrom(r)
	if err != nil {
		return nil, viewer, err
	}
	allProjects, err := iam.AllowedAll(ctx, h.authorizer, principal, "project", iam.ActionProjectsRead)
	if err != nil {
		return nil, viewer, err
	}
	scopes := make([]*iam.Node, len(projectGroupActions))
	for i, action := range projectGroupActions {
		if scopes[i], err = h.authorizer.ListPlatformScope(ctx, principal, string(action), "project_group"); err != nil {
			return nil, viewer, err
		}
	}
	viewer = projectgroupdom.Viewer{AccountID: accountID, AllProjects: allProjects}
	return iam.WithScope(ctx, "project_group", iam.Or(scopes...)), viewer, nil
}

// response renders groups with the caller's actions on each: projectGroupActions,
// and roles:assign when there is a role they may assign in the group.
func (h *ProjectGroupHandler) response(r *http.Request, groups []*projectgroupdom.Group) ([]dto.ProjectGroupResponse, error) {
	if len(groups) == 0 {
		return []dto.ProjectGroupResponse{}, nil
	}
	principal, err := middleware.IAMPrincipalFrom(r)
	if err != nil {
		return nil, err
	}
	queries := make([]iam.Query, 0, len(groups)*len(projectGroupActions))
	groupRoles := make([]string, len(groups))
	for i, g := range groups {
		groupRoles[i] = "project_group/" + g.ID.String() + "/role/*"
		for _, action := range projectGroupActions {
			queries = append(queries, iam.Query{Action: string(action), Resource: "project_group/" + g.ID.String()})
		}
	}
	results, err := h.authorizer.AuthorizeMany(r.Context(), principal, queries)
	if err != nil {
		return nil, err
	}
	assigns, err := h.authorizer.PossiblyAllowedOn(r.Context(), principal, iam.ActionRolesAssign, groupRoles)
	if err != nil {
		return nil, err
	}
	out := make([]dto.ProjectGroupResponse, len(groups))
	for i, g := range groups {
		actions := []string{}
		for j, action := range projectGroupActions {
			if results[i*len(projectGroupActions)+j].Allowed {
				actions = append(actions, string(action))
			}
		}
		if assigns[i] {
			actions = append(actions, string(iam.ActionRolesAssign))
		}
		out[i] = dto.ProjectGroupFromEntity(g, actions)
	}
	return out, nil
}

// List handles GET /project-groups.
func (h *ProjectGroupHandler) List(w http.ResponseWriter, r *http.Request) {
	ctx, viewer, err := h.view(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	groups, err := h.svc.List(ctx, viewer)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	out, err := h.response(r, groups)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"items": out})
}

// Create handles POST /project-groups.
func (h *ProjectGroupHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req dto.ProjectGroupRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	g, err := h.svc.Create(r.Context(), req.Name, callerIDPtr(r))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	out, err := h.response(r, []*projectgroupdom.Group{g})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, out[0])
}

// Rename handles PATCH /project-groups/{groupId}.
func (h *ProjectGroupHandler) Rename(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectGroupID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.ProjectGroupRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if err := h.svc.Rename(r.Context(), id, req.Name); err != nil {
		presenter.Error(w, r, err)
		return
	}
	ctx, viewer, err := h.view(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	g, err := h.svc.Get(ctx, viewer, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	out, err := h.response(r, []*projectgroupdom.Group{g})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, out[0])
}

// Delete handles DELETE /project-groups/{groupId}. The projects in it stay.
func (h *ProjectGroupHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectGroupID(r)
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

// ListMembers handles GET /project-groups/{groupId}/members.
func (h *ProjectGroupHandler) ListMembers(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectGroupID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, 20, 100)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	members, next, err := h.svc.ListMembers(r.Context(), id, r.URL.Query().Get("search"), pageSize, parseCursorParam(r))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items := make([]dto.ProjectGroupMemberResponse, len(members))
	for i, m := range members {
		items[i] = dto.ProjectGroupMemberFromEntity(m)
	}
	presenter.OK(w, r, map[string]any{"items": items, "next_cursor": next})
}

// SetMember handles PUT /project-groups/{groupId}/members/{accountId}. An empty
// role_ids takes the account out of the group.
func (h *ProjectGroupHandler) SetMember(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectGroupID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	accountID, err := uuid.Parse(chi.URLParam(r, "accountId"))
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid account id"))
		return
	}
	var req dto.SetProjectGroupMemberRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	// A forgotten field must not take somebody's access away.
	if req.RoleIDs == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "role_ids is required"))
		return
	}
	member, err := h.svc.SetMember(r.Context(), projectgroupdom.SetMemberInput{
		GroupID: id, AccountID: accountID, RoleIDs: req.RoleIDs, By: callerIDPtr(r),
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if member == nil {
		presenter.NoContent(w)
		return
	}
	presenter.OK(w, r, dto.ProjectGroupMemberFromEntity(member))
}

func parseProjectGroupID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "groupId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid project group id")
	}
	return id, nil
}
