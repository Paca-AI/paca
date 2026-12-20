// Package sprintdom defines the sprint aggregate and its domain contracts.
package sprintdom

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// SprintStatus describes the lifecycle state of a Sprint.
type SprintStatus string

// SprintStatus constants for planned, active, and completed sprints.
const (
	SprintStatusPlanned   SprintStatus = "planned"
	SprintStatusActive    SprintStatus = "active"
	SprintStatusCompleted SprintStatus = "completed"
)

// ValidSprintStatuses is the set of allowed sprint status values.
var ValidSprintStatuses = map[SprintStatus]bool{
	SprintStatusPlanned:   true,
	SprintStatusActive:    true,
	SprintStatusCompleted: true,
}

// Sprint is a time-boxed iteration containing a set of tasks.
type Sprint struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Name      string
	StartDate *time.Time
	EndDate   *time.Time
	Goal      *string
	Status    SprintStatus
	CreatedAt time.Time
	UpdatedAt time.Time
	// Version is bumped by the database on every update of the row.
	Version int64
}

// ViewContext identifies which interaction a project-level view belongs to.
// Sprint views always have SprintID set; for project-level views (SprintID nil)
// ViewContext distinguishes between product-backlog and timeline rows.
type ViewContext string

// ViewContext constants.
const (
	ViewContextSprint   ViewContext = "sprint"
	ViewContextBacklog  ViewContext = "backlog"
	ViewContextTimeline ViewContext = "timeline"
)

// ValidViewContexts is the allowed set of view_context values.
var ValidViewContexts = map[ViewContext]bool{
	ViewContextSprint:   true,
	ViewContextBacklog:  true,
	ViewContextTimeline: true,
}

// ViewType is the layout variant of a sprint view.
type ViewType string

// View type constants.
const (
	ViewTypeTable  ViewType = "table"
	ViewTypeBoard  ViewType = "board"
	ViewTypeGantt  ViewType = "gantt"
	ViewTypePlugin ViewType = "plugin"
	// ViewTypeNote is a view of free-form documents (notes) instead of
	// tasks. Its notes are documents whose view_id names it.
	ViewTypeNote ViewType = "note"
	// ViewTypeCalendar lays tasks out on a month, week or day grid by their
	// start and due dates.
	ViewTypeCalendar ViewType = "calendar"
)

// viewTypeRoadmap is the former name of ViewTypeGantt. It is still accepted
// on input for one release, so older clients keep working, and is stored as
// ViewTypeGantt (see NormalizeViewType); it is never persisted or returned.
const viewTypeRoadmap ViewType = "roadmap"

// ValidViewTypes is the set of allowed view_type values.
var ValidViewTypes = map[ViewType]bool{
	ViewTypeTable:    true,
	ViewTypeBoard:    true,
	ViewTypeGantt:    true,
	ViewTypePlugin:   true,
	ViewTypeNote:     true,
	ViewTypeCalendar: true,
}

// NormalizeViewType maps a deprecated alias to the view type it stands for
// ("roadmap" → "gantt") and returns any other value unchanged.
func NormalizeViewType(vt ViewType) ViewType {
	if vt == viewTypeRoadmap {
		return ViewTypeGantt
	}
	return vt
}

// Gantt zoom levels: the time span one step of the Gantt chart's scale covers.
const (
	GanttZoomDay     = "day"
	GanttZoomWeek    = "week"
	GanttZoomMonth   = "month"
	GanttZoomQuarter = "quarter"
	GanttZoomYear    = "year"
)

// ValidGanttZooms is the set of allowed ViewConfig.GanttZoom values (empty
// means the client's default).
var ValidGanttZooms = map[string]bool{
	GanttZoomDay:     true,
	GanttZoomWeek:    true,
	GanttZoomMonth:   true,
	GanttZoomQuarter: true,
	GanttZoomYear:    true,
}

// Calendar modes: the span of days the Calendar view's grid shows at once.
const (
	CalendarModeMonth = "month"
	CalendarModeWeek  = "week"
	CalendarModeDay   = "day"
)

// ValidCalendarModes is the set of allowed ViewConfig.CalendarMode values
// (empty means the client's default, "month").
var ValidCalendarModes = map[string]bool{
	CalendarModeMonth: true,
	CalendarModeWeek:  true,
	CalendarModeDay:   true,
}

// Calendar date fields: which of a task's dates place it on the Calendar
// view's grid.
const (
	// CalendarDateFieldStartAndDue spans a task from its start date to its
	// due date; a task with one of the two shows on that day.
	CalendarDateFieldStartAndDue = "start_and_due"
	CalendarDateFieldStartDate   = "start_date"
	CalendarDateFieldDueDate     = "due_date"
)

// ValidCalendarDateFields is the set of allowed ViewConfig.CalendarDateField
// values (empty means CalendarDateFieldStartAndDue).
var ValidCalendarDateFields = map[string]bool{
	CalendarDateFieldStartAndDue: true,
	CalendarDateFieldStartDate:   true,
	CalendarDateFieldDueDate:     true,
}

// FilterEntry is a discriminated union stored inside a FilterConfig's Items
// map.  It represents either a plain boolean (include/exclude a specific item
// by ID) or a nested FilterConfig (for named virtual groups such as "normal"
// in task-type filters, which expands to all non-system types).
//
// JSON encoding: a boolean entry marshals as JSON true/false; a nested
// FilterConfig entry marshals as a JSON object.
type FilterEntry struct {
	flag   bool
	nested *FilterConfig
}

// FilterEntryInclude returns a FilterEntry that includes the item.
func FilterEntryInclude() FilterEntry { return FilterEntry{flag: true} }

// FilterEntryExclude returns a FilterEntry that excludes the item.
func FilterEntryExclude() FilterEntry { return FilterEntry{flag: false} }

// FilterEntryNested returns a FilterEntry wrapping a nested FilterConfig.
func FilterEntryNested(c FilterConfig) FilterEntry { return FilterEntry{nested: &c, flag: false} }

// IsNested reports whether this entry holds a nested FilterConfig.
func (e FilterEntry) IsNested() bool { return e.nested != nil }

// Flag returns the boolean flag value.  Only meaningful when IsNested is false.
func (e FilterEntry) Flag() bool { return e.flag }

// Config returns the nested FilterConfig pointer.  Only meaningful when IsNested is true.
func (e FilterEntry) Config() *FilterConfig { return e.nested }

// MarshalJSON encodes a boolean entry as JSON true/false and a nested entry as
// a JSON object.
func (e FilterEntry) MarshalJSON() ([]byte, error) {
	if e.nested != nil {
		return json.Marshal(e.nested)
	}
	return json.Marshal(e.flag)
}

// UnmarshalJSON decodes JSON true/false into a boolean entry and a JSON object
// into a nested FilterConfig entry.
func (e *FilterEntry) UnmarshalJSON(data []byte) error {
	var b bool
	if err := json.Unmarshal(data, &b); err == nil {
		e.flag = b
		e.nested = nil
		return nil
	}
	var c FilterConfig
	if err := json.Unmarshal(data, &c); err != nil {
		return fmt.Errorf("FilterEntry: expected bool or object: %w", err)
	}
	e.nested = &c
	return nil
}

// FilterConfig is a recursive, dimension-agnostic filter selector stored
// inside a view's config.  It applies uniformly to task types, statuses,
// assignees, sprints, and any future filter dimension.
//
// Semantics:
//   - All=true  → start with every item included; Items entries act as
//     exclusion (false) or sub-group overrides.
//   - All=false → start with nothing included; Items entries act as inclusions.
//
// Item keys are either entity IDs (UUID strings) or named virtual groups.
// The "normal" key in a task-type filter expands to all non-system types on
// the client side, enabling dynamic inclusion without hard-coded ID snapshots.
type FilterConfig struct {
	All   bool                   `json:"all"`
	Items map[string]FilterEntry `json:"items,omitempty"`
}

// CustomFieldFilter is a per-custom-field filter selector stored inside a
// view's ViewFilters, keyed by the target custom field's FieldKey.  Which
// members are meaningful depends on the field's type (resolved against the
// project's CustomFieldDefinition at read time, not stored here):
//   - select / multi_select / boolean → Selector (matches ANY of the
//     resolved option values, same recursive semantics as FilterConfig)
//   - number → Min / Max (inclusive range; either may be nil)
//   - date → After / Before (inclusive range, "YYYY-MM-DD"; either may be nil)
//   - text / url / long_text → Contains (case-insensitive substring match)
type CustomFieldFilter struct {
	Selector *FilterConfig `json:"selector,omitempty"`
	Min      *float64      `json:"min,omitempty"`
	Max      *float64      `json:"max,omitempty"`
	After    *string       `json:"after,omitempty"`
	Before   *string       `json:"before,omitempty"`
	Contains *string       `json:"contains,omitempty"`
}

// ViewFilters holds the saved per-view filter configuration.
// Each dimension is an optional FilterConfig selector.  A nil dimension means
// no filter is applied for that dimension (i.e. include everything).
type ViewFilters struct {
	TaskTypes    *FilterConfig                 `json:"task_types,omitempty"`
	Statuses     *FilterConfig                 `json:"statuses,omitempty"`
	Assignees    *FilterConfig                 `json:"assignees,omitempty"`
	Reporters    *FilterConfig                 `json:"reporters,omitempty"`
	Sprints      *FilterConfig                 `json:"sprints,omitempty"`
	CustomFields map[string]*CustomFieldFilter `json:"custom_fields,omitempty"`
}

// ViewConfig holds the display settings for a sprint view.
// All fields are optional; when empty the client applies defaults.
type ViewConfig struct {
	Fields           []string     `json:"fields,omitempty"`
	ColumnBy         string       `json:"column_by,omitempty"`
	Swimlanes        string       `json:"swimlanes,omitempty"`
	SortBy           string       `json:"sort_by,omitempty"`
	FieldSum         string       `json:"field_sum,omitempty"`
	SliceBy          string       `json:"slice_by,omitempty"`
	Filters          *ViewFilters `json:"filters,omitempty"`
	CollapsedColumns []string     `json:"collapsed_columns,omitempty"`
	// PageSize is the saved number of tasks to fetch when paginating further
	// (e.g. "load more") within this view. Zero means unset; the client falls
	// back to its own default.
	PageSize int `json:"page_size,omitempty"`
	// InitialPageSize is the saved number of tasks to fetch on the first load
	// of this view, independent of PageSize. Zero means unset; the client
	// falls back to its own per-layout default.
	InitialPageSize int `json:"initial_page_size,omitempty"`
	// SubtaskMode controls how Table and Timeline views show subtasks:
	// "collapsed" (nested, collapsed — also the meaning of empty), "expanded"
	// (nested, expanded by default) or "hidden" (flat, no nesting).
	SubtaskMode string `json:"subtask_mode,omitempty"`
	// GanttZoom is the Gantt view's time scale: "day", "week", "month",
	// "quarter" or "year". Empty means the client's default.
	GanttZoom string `json:"gantt_zoom,omitempty"`
	// GanttDependencies controls whether the Gantt view draws its "blocks"
	// links as arrows: "shown" (also the meaning of empty) or "hidden".
	GanttDependencies string `json:"gantt_dependencies,omitempty"`
	// CalendarMode is the Calendar view's grid: "month", "week" or "day".
	// Empty means the client's default ("month").
	CalendarMode string `json:"calendar_mode,omitempty"`
	// CalendarDateField picks the dates that place a task on the Calendar
	// view: "start_and_due" (also the meaning of empty), "start_date" or
	// "due_date".
	CalendarDateField string `json:"calendar_date_field,omitempty"`
	// QuickFilters lists the fields offered in the quick filter bar above the
	// view, in display order: a built-in key ("assignee", "reporter", "type",
	// "status", "epic", "sprint", "priority", "tags", "start_date", "due_date",
	// "story_points") or "cf:<field_key>" for a custom field. Empty means the
	// client's default set.
	QuickFilters []string `json:"quick_filters,omitempty"`
	// Plugin view fields (only set when view_type = "plugin")
	// PluginID stores the plugin manifest identifier (reverse-DNS), not the
	// plugin UUID used by plugin-extension-settings APIs.
	PluginID        string `json:"plugin_id,omitempty"`
	PluginComponent string `json:"plugin_component,omitempty"`
}

// SprintView is a named, persisted view configuration for a sprint,
// product-backlog, or timeline interaction.
// SprintID is nil for project-level views (backlog and timeline); ProjectID is always set.
// ViewContext distinguishes which interaction a project-level view belongs to.
type SprintView struct {
	ID          uuid.UUID
	SprintID    *uuid.UUID
	ProjectID   uuid.UUID
	Name        string
	ViewType    ViewType
	Config      ViewConfig
	Position    float64
	ViewContext ViewContext
	CreatedAt   time.Time
	UpdatedAt   time.Time

	// HasPersonalConfig is set in-memory by ViewService.OverlayUserConfigs to
	// indicate whether Config reflects the caller's personal override rather
	// than the shared default. It has no database column — repository code
	// must never populate it — and is false on any SprintView obtained
	// without going through OverlayUserConfigs.
	HasPersonalConfig bool

	// SharedConfig is the project-shared default, set alongside
	// HasPersonalConfig whenever it is true (i.e. whenever Config has been
	// overwritten with a merged/override value) so callers can still see
	// what a personalized view falls back to — e.g. a "reset to team
	// default" UI action. When HasPersonalConfig is false, Config already
	// IS the shared value, so SharedConfig is left unset; read it via
	// Config in that case instead.
	SharedConfig ViewConfig
}

// ViewTaskPosition records the manual ordering of a task within a specific
// view.  Only used when SprintView.Config.SortBy == "manual".
type ViewTaskPosition struct {
	ID       uuid.UUID
	ViewID   uuid.UUID
	TaskID   uuid.UUID
	Position float64
	GroupKey *string
}
