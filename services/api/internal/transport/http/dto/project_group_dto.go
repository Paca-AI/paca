package dto

import (
	"github.com/google/uuid"

	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
)

// ProjectGroupRequest is the body for POST /project-groups and
// PATCH /project-groups/:groupId.
type ProjectGroupRequest struct {
	Name string `json:"name"`
}

// ProjectGroupResponse is a project group as the caller sees it.
type ProjectGroupResponse struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// ProjectCount counts only the projects the caller sees.
	ProjectCount int `json:"project_count"`
	// Actions is what the caller may do with the group. It has "roles:assign" when
	// they may assign at least one role in it.
	Actions []string `json:"actions"`
}

// SetProjectGroupMemberRequest is the body for
// PUT /project-groups/:groupId/members/:accountId. RoleIDs replaces the roles the
// account holds in the group; an empty list takes it out.
type SetProjectGroupMemberRequest struct {
	RoleIDs []uuid.UUID `json:"role_ids"`
}

// ProjectGroupMemberResponse is an account in a project group.
type ProjectGroupMemberResponse struct {
	AccountID uuid.UUID `json:"account_id"`
	// Type is "human", "agent" or "service_account".
	Type string `json:"type"`
	Name string `json:"name"`
	// Username is what ProjectMemberResponse calls so: the user's login name, an
	// agent's handle, empty for a service account.
	Username string `json:"username"`
	// Roles are the roles the account holds in the group, sorted by name.
	Roles []RoleSummaryResponse `json:"roles"`
	// LimitedByAllowlist tells that an agent's allow-list keeps it out of at least
	// one project of the group.
	LimitedByAllowlist bool `json:"limited_by_allowlist"`
	// Deleted tells that the user was deleted; they can only be taken out.
	Deleted bool `json:"deleted"`
}

// ProjectGroupMemberFromEntity maps a group member.
func ProjectGroupMemberFromEntity(m *projectgroupdom.Member) ProjectGroupMemberResponse {
	return ProjectGroupMemberResponse{
		AccountID: m.AccountID, Type: m.Type, Name: m.Name, Username: m.Username,
		Roles: RoleSummariesFromEntities(m.Roles), LimitedByAllowlist: m.LimitedByAllowlist, Deleted: m.Deleted,
	}
}

// ProjectGroupFromEntity maps a group and the caller's actions on it.
func ProjectGroupFromEntity(g *projectgroupdom.Group, actions []string) ProjectGroupResponse {
	return ProjectGroupResponse{ID: g.ID, Name: g.Name, ProjectCount: g.ProjectCount, Actions: actions}
}
