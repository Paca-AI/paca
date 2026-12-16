package taskdom

import "errors"

// Sentinel domain errors for the task aggregate.
var (
	ErrTaskNotFound = errors.New("task: not found")
	// ErrVersionConflict means the task changed since the version the caller
	// named in If-Match.
	ErrVersionConflict           = errors.New("task: version conflict")
	ErrTaskTitleInvalid          = errors.New("task: title is empty or invalid")
	ErrEpicCannotHaveParent      = errors.New("task: epic tasks cannot have a parent task")
	ErrTaskCannotBeOwnParent     = errors.New("task: a task cannot be its own parent")
	ErrTaskParentCycleDetected   = errors.New("task: setting this parent would create a cycle")
	ErrTaskAssignmentModeInvalid = errors.New("task: assignment_mode must be \"manual\" or \"auto\"")
	// ErrTaskParentNotInProject means the requested parent is not a task of the
	// task's own project. A parent in another project and one that does not
	// exist are reported alike, so the answer does not reveal which ids exist
	// in projects the caller cannot read.
	ErrTaskParentNotInProject = errors.New("task: the parent task must be a task of the same project")

	// ErrTaskRefNotInProject means a sprint, task type or assignee named on a
	// task write is not a live entity of the task's project. Missing and
	// foreign ids give the same error so it cannot be used to probe ids.
	ErrTaskRefNotInProject = errors.New("task: the sprint, task type and assignees must belong to the task's project")

	ErrTypeNotFound     = errors.New("task type: not found")
	ErrTypeNameInvalid  = errors.New("task type: name is empty or invalid")
	ErrTypeIsSystem     = errors.New("task type: system types cannot be modified")
	ErrTypeNameReserved = errors.New("task type: name is reserved for system types")
	ErrTypeIsDefault    = errors.New("task type: the default type cannot be deleted")

	ErrStatusNotFound          = errors.New("task status: not found")
	ErrStatusNameInvalid       = errors.New("task status: name is empty or invalid")
	ErrStatusCategoryInvalid   = errors.New("task status: invalid category value")
	ErrStatusReorderInvalid    = errors.New("task status: provided status IDs do not match the project's statuses")
	ErrStatusInUseByAutomation = errors.New("task status: still referenced by an automation")
	ErrStatusIsDefault         = errors.New("task status: the default status cannot be deleted")

	ErrCustomFieldNotFound    = errors.New("custom field: not found")
	ErrCustomFieldKeyInvalid  = errors.New("custom field: key is empty or invalid")
	ErrCustomFieldKeyTaken    = errors.New("custom field: key already in use within project")
	ErrCustomFieldTypeInvalid = errors.New("custom field: invalid field type")
	ErrCustomFieldNameInvalid = errors.New("custom field: display name is empty or invalid")

	// Task link errors.
	ErrTaskLinkNotFound = errors.New("task link: not found")
	// ErrInvalidCursor reports a malformed pagination cursor.
	ErrInvalidCursor        = errors.New("task: invalid cursor")
	ErrTaskLinkSelf         = errors.New("task link: a task cannot be linked to itself")
	ErrTaskLinkDuplicate    = errors.New("task link: this relationship already exists")
	ErrTaskLinkTypeInvalid  = errors.New("task link: invalid link type")
	ErrTaskLinkCrossProject = errors.New("task link: cannot link tasks from different projects")
	// ErrTaskLinkCycle reports that a blocks link would close a loop
	// (A blocks B ... blocks A), which no order of work could satisfy.
	ErrTaskLinkCycle = errors.New("task link: this blocks link would create a dependency cycle")
	// ErrTaskBlockedByOpenTasks reports an attempt to move a task into a done
	// status while a task that blocks it is still open, in a project that
	// enforces blocking links (see BlockedByOpenTasksError for the details).
	ErrTaskBlockedByOpenTasks = errors.New("task: cannot be completed while blocking tasks are open")

	// Activity / comment errors.
	ErrActivityNotFound      = errors.New("activity: not found")
	ErrActivityForbidden     = errors.New("activity: only the author can modify this comment")
	ErrActivityNotAComment   = errors.New("activity: this entry is not a comment and cannot be edited")
	ErrCommentContentInvalid = errors.New("activity: comment content must not be empty")

	// ErrCommentActorUnidentified is returned when the authenticated caller is
	// the built-in system actor, which is never itself a project member, so
	// there is no member to attribute the comment to.
	ErrCommentActorUnidentified = errors.New("activity: request has no identifiable project member")
)

// BlockedByOpenTasksError is returned (wrapping ErrTaskBlockedByOpenTasks)
// when completing a task is refused; TaskNumbers lists the open blockers.
type BlockedByOpenTasksError struct {
	TaskNumbers []int64
}

func (e *BlockedByOpenTasksError) Error() string { return ErrTaskBlockedByOpenTasks.Error() }

// Unwrap makes errors.Is(err, ErrTaskBlockedByOpenTasks) match.
func (e *BlockedByOpenTasksError) Unwrap() error { return ErrTaskBlockedByOpenTasks }
