package projectdom

import "errors"

// Sentinel domain errors for the project aggregate.
var (
	ErrNotFound  = errors.New("project: not found")
	ErrNameTaken = errors.New("project: name already in use")
	// ErrJevAPIKeyReentryRequired: a base URL change must carry the Jev key.
	ErrJevAPIKeyReentryRequired = errors.New("changing the Jev base URL requires entering the API key again")
	ErrNameInvalid              = errors.New("project: name is empty or invalid")
	ErrPrefixTaken              = errors.New("project: task ID prefix already in use")
	ErrPrefixInvalid            = errors.New("project: task ID prefix must be 1–10 uppercase letters/digits")
	ErrMemberAlreadyAdded       = errors.New("project: user is already a member")
	ErrMemberNotFound           = errors.New("project: member not found")
	// ErrMemberFromGroup means the member has access through the project's
	// group, so removing them from this one project would change nothing.
	ErrMemberFromGroup = errors.New("project: the member has access through the project's group")
	// ErrInvalidMemberCursor is returned when a client-supplied member list
	// cursor cannot be decoded or no longer points at a member of the project.
	ErrInvalidMemberCursor = errors.New("project: invalid member cursor")
	// ErrAgentNotInvitable is returned when trying to invite a
	// project-scoped agent into a project — only global-scope agents can be
	// invited; a project-scoped agent already belongs to exactly one
	// project by construction.
	ErrAgentNotInvitable = errors.New("project: only global agents can be invited into a project")
	// ErrSettingsInvalid is returned when a validated key of the free-form
	// Project.Settings map (see ValidatePagesSettings) has the wrong shape.
	// The wrapped message names the offending path.
	ErrSettingsInvalid = errors.New("project: invalid settings")
)
