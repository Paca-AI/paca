package dto

import (
	"time"

	"github.com/google/uuid"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
)

// --- Project DTOs -----------------------------------------------------------

// CreateProjectRequest is the body for POST /projects.
type CreateProjectRequest struct {
	Name         string         `json:"name" binding:"required"`
	Description  string         `json:"description"`
	TaskIDPrefix string         `json:"task_id_prefix"`
	Settings     map[string]any `json:"settings"`
	// ProjectGroupID puts the new project into a group.
	ProjectGroupID *uuid.UUID `json:"project_group_id"`
}

// UpdateProjectRequest is the body for PATCH /projects/:projectId.
type UpdateProjectRequest struct {
	Name         string         `json:"name"`
	Description  *string        `json:"description"`
	TaskIDPrefix string         `json:"task_id_prefix"`
	Settings     map[string]any `json:"settings"`
}

// MoveProjectRequest is the body for PUT /projects/:projectId/group. A null
// project_group_id takes the project out of its group; leaving it out is an
// error, so that an empty body changes nothing.
type MoveProjectRequest struct {
	ProjectGroupID OptionalUUID `json:"project_group_id"`
}

// StarProjectRequest is the body for PUT /projects/:projectId/star.
type StarProjectRequest struct {
	Starred *bool `json:"starred"`
}

// ProjectShortlistResponse is the caller's own shortcuts to projects.
type ProjectShortlistResponse struct {
	Starred []ProjectResponse `json:"starred"`
	Recent  []ProjectResponse `json:"recent"`
}

// ProjectResponse is the public representation of a project.
type ProjectResponse struct {
	ID           uuid.UUID      `json:"id"`
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	TaskIDPrefix string         `json:"task_id_prefix"`
	Settings     map[string]any `json:"settings"`
	// JevConfigured/JevBaseURL/JevModel describe this project's Jev setup
	// without ever exposing the API key itself (same has_*-boolean
	// convention as AgentResponse's has_cli_api_key etc.) — see
	// projectdom.Project.JevAPIKeySecret's doc comment.
	JevConfigured bool   `json:"jev_configured"`
	JevBaseURL    string `json:"jev_base_url"`
	JevModel      string `json:"jev_model"`
	// AvatarURL/AvatarThumbURL are presigned GET URLs, populated by the
	// handler (not this mapper) via attachmentdom.AvatarService — nil when
	// no avatar has been uploaded.
	AvatarURL      *string    `json:"avatar_url,omitempty"`
	AvatarThumbURL *string    `json:"avatar_thumb_url,omitempty"`
	CreatedBy      *uuid.UUID `json:"created_by,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	// ProjectGroupID is the group the project is in, null for none. The group's
	// name is not here: GET /project-groups says who may see it.
	ProjectGroupID *uuid.UUID `json:"project_group_id"`
	// OpenTaskCount is set only when the request asked to include it, and
	// only for projects whose tasks the caller may all read.
	OpenTaskCount *int64 `json:"open_task_count,omitempty"`
}

// WorkspaceStatsResponse is the public representation of workspace-level
// statistics shown on the authenticated home page.
type WorkspaceStatsResponse struct {
	OpenTaskCount   int64 `json:"open_task_count"`
	TeamMemberCount int64 `json:"team_member_count"`
	AIAgentCount    int64 `json:"ai_agent_count"`
}

// WorkspaceTrendResponse is the daily history behind the home page's stat
// cards. Dates holds one UTC calendar date per day, oldest first, and each
// series holds the counter's value at the end of that day — so the last value
// is the live count. A series is empty when its source isn't available.
type WorkspaceTrendResponse struct {
	Days        int      `json:"days"`
	Dates       []string `json:"dates"`
	Projects    []int64  `json:"projects"`
	OpenTasks   []int64  `json:"open_tasks"`
	TeamMembers []int64  `json:"team_members"`
}

// ProjectFromEntity maps a domain Project to a ProjectResponse DTO.
func ProjectFromEntity(p *projectdom.Project) ProjectResponse {
	settings := p.Settings
	if settings == nil {
		settings = map[string]any{}
	}
	return ProjectResponse{
		ID:             p.ID,
		Name:           p.Name,
		Description:    p.Description,
		TaskIDPrefix:   p.TaskIDPrefix,
		Settings:       settings,
		JevConfigured:  p.JevConfigured(),
		JevBaseURL:     p.JevBaseURL,
		JevModel:       p.JevModel,
		CreatedBy:      p.CreatedBy,
		CreatedAt:      p.CreatedAt,
		ProjectGroupID: p.ProjectGroupID,
	}
}

// UpdateProjectJevConfigRequest is the body for PATCH
// /projects/:projectId/jev-config. Each field is independently optional
// (nil = leave unchanged); ApiKey's zero value is the empty string, so an
// explicit "" clears/disables Jev for this project — see projectsvc.
// Service.UpdateJevConfig.
type UpdateProjectJevConfigRequest struct {
	APIKey  *string `json:"api_key"`
	BaseURL *string `json:"base_url"`
	Model   *string `json:"model"`
}

// ProjectJevConfigResponse is the response for both PATCH and (via
// ProjectResponse) GET reads of a project's Jev setup. The API key itself
// is never included.
type ProjectJevConfigResponse struct {
	Configured bool   `json:"configured"`
	BaseURL    string `json:"base_url"`
	Model      string `json:"model"`
}

// TestJevConfigResponse is the response for POST
// /projects/:projectId/jev-config/test — a successful response means Jev
// answered the throwaway connectivity question, i.e. this project's stored
// credentials/host/model actually work.
type TestJevConfigResponse struct {
	Success bool `json:"success"`
}

// CursorProjectMembersResponse is a keyset-paginated page of project members.
// NextCursor is nil when this is the last page.
type CursorProjectMembersResponse struct {
	Items      []ProjectMemberResponse `json:"items"`
	PageSize   int                     `json:"page_size"`
	NextCursor *string                 `json:"next_cursor"`
	// TotalCount is how many members match the filters across all pages. It
	// is set on the first page only (no cursor) and omitted afterwards.
	TotalCount *int64 `json:"total_count,omitempty"`
}
