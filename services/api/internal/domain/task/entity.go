// Package taskdom defines the task aggregate and its domain contracts.
package taskdom

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// StatusCategory describes which phase of the workflow a TaskStatus belongs to.
type StatusCategory string

// StatusCategory constants for task workflow phases.
const (
	StatusCategoryBacklog    StatusCategory = "backlog"
	StatusCategoryRefinement StatusCategory = "refinement"
	StatusCategoryReady      StatusCategory = "ready"
	StatusCategoryTodo       StatusCategory = "todo"
	StatusCategoryInProgress StatusCategory = "inprogress"
	StatusCategoryDone       StatusCategory = "done"
)

// ValidStatusCategories is the set of allowed status category values.
var ValidStatusCategories = map[StatusCategory]bool{
	StatusCategoryBacklog:    true,
	StatusCategoryRefinement: true,
	StatusCategoryReady:      true,
	StatusCategoryTodo:       true,
	StatusCategoryInProgress: true,
	StatusCategoryDone:       true,
}

// AssignmentMode values — see Task.AssignmentMode's doc comment.
const (
	AssignmentModeManual = "manual"
	AssignmentModeAuto   = "auto"
)

// ValidAssignmentModes is the set of allowed Task.AssignmentMode values.
var ValidAssignmentModes = map[string]bool{
	AssignmentModeManual: true,
	AssignmentModeAuto:   true,
}

// TaskType categorises tasks within a project.
type TaskType struct {
	ID          uuid.UUID
	ProjectID   uuid.UUID
	Name        string
	Icon        *string
	Color       *string
	Description *string
	IsDefault   bool
	IsSystem    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TaskStatus represents a column in the project's status workflow.
type TaskStatus struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Name      string
	Color     *string
	Position  int
	Category  StatusCategory
	IsDefault bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// FieldType describes the kind of value a CustomFieldDefinition accepts.
type FieldType string

// FieldType constants.
const (
	FieldTypeText        FieldType = "text"
	FieldTypeNumber      FieldType = "number"
	FieldTypeDate        FieldType = "date"
	FieldTypeSelect      FieldType = "select"
	FieldTypeMultiSelect FieldType = "multi_select"
	FieldTypeBoolean     FieldType = "boolean"
	FieldTypeURL         FieldType = "url"
	FieldTypeLongText    FieldType = "long_text"
)

// ValidFieldTypes is the set of allowed field type values.
var ValidFieldTypes = map[FieldType]bool{
	FieldTypeText:        true,
	FieldTypeNumber:      true,
	FieldTypeDate:        true,
	FieldTypeSelect:      true,
	FieldTypeMultiSelect: true,
	FieldTypeBoolean:     true,
	FieldTypeURL:         true,
	FieldTypeLongText:    true,
}

// Visible-line bounds for long_text custom fields.
const (
	DefaultLongTextRows = 3
	MinLongTextRows     = 2
	MaxLongTextRows     = 20
)

// ClampLongTextRows returns rows limited to [MinLongTextRows, MaxLongTextRows],
// or DefaultLongTextRows when rows is unset (<= 0).
func ClampLongTextRows(rows int) int {
	switch {
	case rows <= 0:
		return DefaultLongTextRows
	case rows < MinLongTextRows:
		return MinLongTextRows
	case rows > MaxLongTextRows:
		return MaxLongTextRows
	}
	return rows
}

// CustomFieldOption is one selectable value of a select / multi_select
// custom field. Color is an optional hex string (e.g. "#6366f1") used to
// render the value as a colored badge; nil means no color was chosen and
// the UI falls back to its default styling. Value is also the raw string
// stored in Task.CustomFields under the field's key, so renaming a Value
// orphans any task data that already references the old string.
// Value and Color use lowercase json tags because the repository layer
// marshals CustomFieldOption directly into the options JSONB column (see
// task_repository.go's marshalOptions/toCustomFieldEntity) — these tags are
// the on-disk/wire shape, not just an API-layer concern.
type CustomFieldOption struct {
	Value string  `json:"value"`
	Color *string `json:"color,omitempty"`
}

// CustomFieldDefinition is a project-level schema entry that describes one
// extra field that can be stored in Task.CustomFields under FieldKey.
type CustomFieldDefinition struct {
	ID          uuid.UUID
	ProjectID   uuid.UUID
	FieldKey    string
	DisplayName string
	FieldType   FieldType
	Options     []CustomFieldOption // populated for select / multi_select types
	IsRequired  bool
	// Rows is the number of visible lines of a long_text field's editor.
	Rows int
	// UseInSearch makes task search also match this field's stored value.
	UseInSearch bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// LinkType describes the directional relationship stored in a TaskLink row.
// Inverse display types (is_blocked_by, is_duplicated_by) are computed at
// the service layer and never persisted.
type LinkType string

const (
	// LinkTypeBlocks indicates the source task blocks completion of the target.
	LinkTypeBlocks LinkType = "blocks"
	// LinkTypeRelatesTo indicates the source and target tasks are related.
	LinkTypeRelatesTo LinkType = "relates_to"
	// LinkTypeDuplicates indicates the source task duplicates the target.
	LinkTypeDuplicates LinkType = "duplicates"
)

// ValidLinkTypes is the set of persisted link type values.
var ValidLinkTypes = map[LinkType]bool{
	LinkTypeBlocks:     true,
	LinkTypeRelatesTo:  true,
	LinkTypeDuplicates: true,
}

// TaskLink represents a directed relationship between two tasks.
type TaskLink struct {
	ID           uuid.UUID
	SourceTaskID uuid.UUID
	TargetTaskID uuid.UUID
	LinkType     LinkType
	CreatedBy    *uuid.UUID
	CreatedAt    time.Time
	// LinkedTask is populated on read with a summary of the other task.
	LinkedTask *LinkedTaskSummary
	// DisplayLinkType is the relationship label from the requesting task's
	// perspective (e.g. "is_blocked_by" when this task is the target of a
	// "blocks" link). It is never persisted.
	DisplayLinkType string
}

// LinkedTaskSummary is a lightweight projection of a Task embedded in
// TaskLink responses to avoid N+1 lookups.
type LinkedTaskSummary struct {
	ID         uuid.UUID
	TaskNumber int64
	Title      string
	StatusID   *uuid.UUID
	TaskTypeID *uuid.UUID
	Importance int
	// Restricted marks a task the caller may not read: only ID is set, so the
	// link shows that it exists and nothing about the task.
	Restricted bool
	// AssigneeIDs is ordered by assignment time. Only the paged link listing
	// loads it.
	AssigneeIDs []uuid.UUID
}

// Task is the core work item aggregate.
type Task struct {
	ID           uuid.UUID
	ProjectID    uuid.UUID
	TaskNumber   int64
	TaskTypeID   *uuid.UUID
	StatusID     *uuid.UUID
	SprintID     *uuid.UUID
	ParentTaskID *uuid.UUID
	Title        string
	Description  json.RawMessage
	Importance   int
	StoryPoints  *int
	AssigneeIDs  []uuid.UUID
	ReporterID   *uuid.UUID
	CustomFields map[string]any
	StartDate    *time.Time
	DueDate      *time.Time
	Tags         []string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	DeletedAt    *time.Time
	// Version is bumped by the database on every update of the row. A client
	// compares it to tell a stale or repeated change from a newer one, and a
	// writer names the version it saw with If-Match.
	Version int64
	// AssignmentMode is AssignmentModeManual (default) or AssignmentModeAuto.
	// When "auto", worker.TaskAutofillConsumer resolves AssigneeIDs via Jev
	// whenever it's empty — see that consumer's own doc comment. A human
	// explicitly changing AssigneeIDs flips this back to "manual" (see
	// service/task's UpdateTask), mirroring
	// agent_conversations.title_set_by_user's "once touched by a human, stop
	// auto-managing it" precedent.
	AssignmentMode string
	// ViewPosition is a transient field populated only when ListTasks is called
	// with a view_position sort (i.e. view_id provided + manual sort). It is not
	// persisted in the tasks table.
	ViewPosition *float64
	// SubtaskCount and SubtaskDoneCount are transient aggregates populated only
	// by ListTasks: the number of live direct children, and how many of them
	// sit in a status of category "done". Not persisted.
	SubtaskCount     int
	SubtaskDoneCount int
}
