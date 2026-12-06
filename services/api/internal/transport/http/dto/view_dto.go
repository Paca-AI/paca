package dto

import (
	"time"

	"github.com/google/uuid"

	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
)

// --- View DTOs --------------------------------------------------------------

// CreateViewRequest is the body for POST /sprints/:sprintId/views.
type CreateViewRequest struct {
	Name     string             `json:"name" binding:"required"`
	ViewType sprintdom.ViewType `json:"view_type"`
	Config   *ViewConfigDTO     `json:"config"`
	Position *float64           `json:"position"`
}

// UpdateViewRequest is the body for PATCH /sprints/:sprintId/views/:viewId.
type UpdateViewRequest struct {
	Name     *string             `json:"name"`
	ViewType *sprintdom.ViewType `json:"view_type"`
	Config   *ViewConfigDTO      `json:"config"`
	Position *float64            `json:"position"`
}

// UpdateUserViewConfigRequest is the body for PUT
// /projects/:projectId/views/:viewId/config, which stores the current user's
// personal view config (settings and filters) without touching the shared view.
type UpdateUserViewConfigRequest struct {
	Config *ViewConfigDTO `json:"config"`
}

// ToViewConfig maps the request to a domain ViewConfig (empty when omitted).
func (r UpdateUserViewConfigRequest) ToViewConfig() sprintdom.ViewConfig {
	return toViewConfig(r.Config)
}

// ViewFiltersDTO is the JSON representation of sprintdom.ViewFilters.
// Each dimension is an optional FilterConfig selector that the client uses to
// determine which entity IDs to include when querying tasks.
type ViewFiltersDTO = sprintdom.ViewFilters

// ViewConfigDTO is the JSON representation of sprintdom.ViewConfig.
type ViewConfigDTO struct {
	Fields           []string        `json:"fields,omitempty"`
	ColumnBy         string          `json:"column_by,omitempty"`
	Swimlanes        string          `json:"swimlanes,omitempty"`
	SortBy           string          `json:"sort_by,omitempty"`
	FieldSum         string          `json:"field_sum,omitempty"`
	SliceBy          string          `json:"slice_by,omitempty"`
	Filters          *ViewFiltersDTO `json:"filters,omitempty"`
	CollapsedColumns []string        `json:"collapsed_columns,omitempty"`
	// PageSize is the saved number of tasks to fetch when paginating further
	// (e.g. "load more") within this view.
	PageSize int `json:"page_size,omitempty"`
	// InitialPageSize is the saved number of tasks to fetch on the first load
	// of this view, independent of PageSize.
	InitialPageSize int `json:"initial_page_size,omitempty"`
	// SubtaskMode is "collapsed", "expanded" or "hidden"; empty means "collapsed".
	SubtaskMode string `json:"subtask_mode,omitempty"`
	// GanttZoom is "day", "week", "month", "quarter" or "year"; empty means
	// the client's default.
	GanttZoom string `json:"gantt_zoom,omitempty"`
	// GanttDependencies is "shown" or "hidden"; empty means "shown".
	GanttDependencies string `json:"gantt_dependencies,omitempty"`
	// CalendarMode is "month", "week" or "day"; empty means "month".
	CalendarMode string `json:"calendar_mode,omitempty"`
	// CalendarDateField is "start_and_due", "start_date" or "due_date";
	// empty means "start_and_due".
	CalendarDateField string `json:"calendar_date_field,omitempty"`
	// QuickFilters lists the fields shown in the quick filter bar, in order
	// (see sprintdom.ViewConfig.QuickFilters); empty means the client's default.
	QuickFilters []string `json:"quick_filters,omitempty"`
	// PluginManifestID is the reverse-DNS plugin manifest identifier
	// (for example "com.paca.bdd").
	PluginManifestID string `json:"plugin_manifest_id,omitempty"`
	PluginComponent  string `json:"plugin_component,omitempty"`
}

// ViewResponse is the public representation of a sprint view.
type ViewResponse struct {
	ID        uuid.UUID          `json:"id"`
	SprintID  *uuid.UUID         `json:"sprint_id,omitempty"`
	ProjectID uuid.UUID          `json:"project_id"`
	Name      string             `json:"name"`
	ViewType  sprintdom.ViewType `json:"view_type"`
	// Context is the interaction the view belongs to: "sprint", "backlog" or "timeline".
	Context   sprintdom.ViewContext `json:"context"`
	Config    ViewConfigDTO         `json:"config"`
	Position  float64               `json:"position"`
	CreatedAt time.Time             `json:"created_at"`
	UpdatedAt time.Time             `json:"updated_at"`
	// IsPersonalized is true when Config reflects the caller's own personal
	// override rather than the shared default everyone else sees. No
	// omitempty: the frontend needs an explicit false, not an absent key.
	IsPersonalized bool `json:"is_personalized"`
	// SharedConfig is the project-shared default, always present (equal to
	// Config when IsPersonalized is false) so the client can offer "reset to
	// team default" without a round trip.
	SharedConfig ViewConfigDTO `json:"shared_config"`
}

// viewConfigToDTO maps a domain ViewConfig to its wire representation.
func viewConfigToDTO(cfg sprintdom.ViewConfig) ViewConfigDTO {
	return ViewConfigDTO{
		Fields:            cfg.Fields,
		ColumnBy:          cfg.ColumnBy,
		Swimlanes:         cfg.Swimlanes,
		SortBy:            cfg.SortBy,
		FieldSum:          cfg.FieldSum,
		SliceBy:           cfg.SliceBy,
		Filters:           cfg.Filters,
		CollapsedColumns:  cfg.CollapsedColumns,
		PageSize:          cfg.PageSize,
		InitialPageSize:   cfg.InitialPageSize,
		SubtaskMode:       cfg.SubtaskMode,
		GanttZoom:         cfg.GanttZoom,
		GanttDependencies: cfg.GanttDependencies,
		CalendarMode:      cfg.CalendarMode,
		CalendarDateField: cfg.CalendarDateField,
		QuickFilters:      cfg.QuickFilters,
		PluginManifestID:  cfg.PluginID,
		PluginComponent:   cfg.PluginComponent,
	}
}

// ViewFromEntity maps a domain SprintView to a ViewResponse DTO.
func ViewFromEntity(v *sprintdom.SprintView) ViewResponse {
	// SharedConfig only carries a meaningful value when HasPersonalConfig is
	// true (see its doc comment on sprintdom.SprintView) — otherwise Config
	// already IS the shared value.
	sharedConfig := v.Config
	if v.HasPersonalConfig {
		sharedConfig = v.SharedConfig
	}
	return ViewResponse{
		ID:             v.ID,
		SprintID:       v.SprintID,
		ProjectID:      v.ProjectID,
		Name:           v.Name,
		ViewType:       v.ViewType,
		Context:        v.ViewContext,
		IsPersonalized: v.HasPersonalConfig,
		Config:         viewConfigToDTO(v.Config),
		SharedConfig:   viewConfigToDTO(sharedConfig),
		Position:       v.Position,
		CreatedAt:      v.CreatedAt,
		UpdatedAt:      v.UpdatedAt,
	}
}

// toViewConfig maps a nullable ViewConfigDTO pointer to a domain ViewConfig.
func toViewConfig(d *ViewConfigDTO) sprintdom.ViewConfig {
	if d == nil {
		return sprintdom.ViewConfig{}
	}
	return sprintdom.ViewConfig{
		Fields:            d.Fields,
		ColumnBy:          d.ColumnBy,
		Swimlanes:         d.Swimlanes,
		SortBy:            d.SortBy,
		FieldSum:          d.FieldSum,
		SliceBy:           d.SliceBy,
		Filters:           d.Filters,
		CollapsedColumns:  d.CollapsedColumns,
		PageSize:          d.PageSize,
		InitialPageSize:   d.InitialPageSize,
		SubtaskMode:       d.SubtaskMode,
		GanttZoom:         d.GanttZoom,
		GanttDependencies: d.GanttDependencies,
		CalendarMode:      d.CalendarMode,
		CalendarDateField: d.CalendarDateField,
		QuickFilters:      d.QuickFilters,
		PluginID:          d.PluginManifestID,
		PluginComponent:   d.PluginComponent,
	}
}

// toViewConfigPtr maps a nullable ViewConfigDTO pointer to a domain ViewConfig pointer.
func toViewConfigPtr(d *ViewConfigDTO) *sprintdom.ViewConfig {
	if d == nil {
		return nil
	}
	cfg := toViewConfig(d)
	return &cfg
}

// --- Task-position DTOs -----------------------------------------------------

// MoveTaskRequest is the body for PUT /views/:viewId/task-positions/:taskId.
type MoveTaskRequest struct {
	Position float64 `json:"position" binding:"min=0"`
	GroupKey *string `json:"group_key"`
}

// BulkMoveTaskItem is a single entry in a BulkMoveTasksRequest.
type BulkMoveTaskItem struct {
	TaskID   uuid.UUID `json:"task_id" binding:"required"`
	Position float64   `json:"position" binding:"min=0"`
	GroupKey *string   `json:"group_key"`
}

// BulkMoveTasksRequest is the body for PUT /views/:viewId/task-positions.
type BulkMoveTasksRequest struct {
	Items []BulkMoveTaskItem `json:"items" binding:"required,min=1"`
}

// TaskPositionResponse is the public representation of a ViewTaskPosition.
type TaskPositionResponse struct {
	ViewID   uuid.UUID `json:"view_id"`
	TaskID   uuid.UUID `json:"task_id"`
	Position float64   `json:"position"`
	GroupKey *string   `json:"group_key,omitempty"`
}

// TaskPositionFromEntity maps a domain ViewTaskPosition to a DTO.
func TaskPositionFromEntity(p *sprintdom.ViewTaskPosition) TaskPositionResponse {
	return TaskPositionResponse{
		ViewID:   p.ViewID,
		TaskID:   p.TaskID,
		Position: p.Position,
		GroupKey: p.GroupKey,
	}
}

// ToCreateInput builds the domain input for a sprint-scoped view.
func (r CreateViewRequest) ToCreateInput(sprintID uuid.UUID, projectID uuid.UUID) sprintdom.CreateViewInput {
	pos := 0.0
	if r.Position != nil {
		pos = *r.Position
	}
	return sprintdom.CreateViewInput{
		SprintID:    &sprintID,
		ProjectID:   projectID,
		Name:        r.Name,
		ViewType:    r.ViewType,
		Config:      toViewConfig(r.Config),
		Position:    pos,
		ViewContext: sprintdom.ViewContextSprint,
	}
}

// ToCreateProjectViewInput builds the domain input for a project-level view
// (backlog or timeline).  viewCtx must be ViewContextBacklog or ViewContextTimeline.
func (r CreateViewRequest) ToCreateProjectViewInput(projectID uuid.UUID, viewCtx sprintdom.ViewContext) sprintdom.CreateViewInput {
	pos := 0.0
	if r.Position != nil {
		pos = *r.Position
	}
	return sprintdom.CreateViewInput{
		SprintID:    nil,
		ProjectID:   projectID,
		Name:        r.Name,
		ViewType:    r.ViewType,
		Config:      toViewConfig(r.Config),
		Position:    pos,
		ViewContext: viewCtx,
	}
}

// ToUpdateInput builds the domain input from request data.
func (r UpdateViewRequest) ToUpdateInput() sprintdom.UpdateViewInput {
	return sprintdom.UpdateViewInput{
		Name:     r.Name,
		ViewType: r.ViewType,
		Config:   toViewConfigPtr(r.Config),
		Position: r.Position,
	}
}

// --- Reorder DTOs -----------------------------------------------------------

// ReorderViewsRequest is the body for PUT /views/positions.
// ViewIDs must list every view for the interaction in the desired tab order.
type ReorderViewsRequest struct {
	ViewIDs []uuid.UUID `json:"view_ids" binding:"required,min=1"`
}
