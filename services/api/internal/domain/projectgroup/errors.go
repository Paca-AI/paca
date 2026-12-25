package projectgroupdom

import "errors"

// Sentinel errors of the project group domain. They never carry a group's
// name: whoever gets the error may not be allowed to see it.
var (
	ErrNotFound    = errors.New("project group: not found")
	ErrNameInvalid = errors.New("project group: name must be 1 to 100 characters")
)
