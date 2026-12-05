package sprintdom

import "errors"

// Sentinel domain errors for the sprint aggregate.
var (
	ErrSprintNotFound = errors.New("sprint: not found")
	// ErrVersionConflict means the sprint changed since the version the caller
	// named in If-Match.
	ErrVersionConflict       = errors.New("sprint: version conflict")
	ErrSprintNameInvalid     = errors.New("sprint: name is empty or invalid")
	ErrSprintStatusInvalid   = errors.New("sprint: invalid status value")
	ErrSprintAlreadyComplete = errors.New("sprint: already completed")
	// ErrInvalidCursor reports a malformed pagination cursor.
	ErrInvalidCursor = errors.New("sprint: invalid cursor")

	// ErrSprintDateRangeInvalid means the sprint would end before it starts.
	ErrSprintDateRangeInvalid = errors.New("sprint: end date is before start date")

	ErrViewNotFound             = errors.New("sprint view: not found")
	ErrViewNameInvalid          = errors.New("sprint view: name is empty or invalid")
	ErrViewTypeInvalid          = errors.New("sprint view: invalid view type")
	ErrViewIsLastView           = errors.New("sprint view: cannot delete the last remaining view")
	ErrViewReorderInvalid       = errors.New("sprint view: provided view IDs do not match interaction views")
	ErrViewPluginConfigRequired = errors.New("sprint view: plugin_id and plugin_component are required when view_type is 'plugin'")
	// ErrViewNoteTypeChange means an update would turn a note view into a
	// task view or the reverse: its notes would be left without a view to
	// show them, or a task view would start holding notes.
	ErrViewNoteTypeChange = errors.New("sprint view: a note view cannot change its type, and no other view can become a note view")
)
