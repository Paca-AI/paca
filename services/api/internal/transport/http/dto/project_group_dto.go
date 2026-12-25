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
	// Actions is what the caller may do with the group.
	Actions []string `json:"actions"`
}

// ProjectGroupFromEntity maps a group and the caller's actions on it.
func ProjectGroupFromEntity(g *projectgroupdom.Group, actions []string) ProjectGroupResponse {
	return ProjectGroupResponse{ID: g.ID, Name: g.Name, ProjectCount: g.ProjectCount, Actions: actions}
}
