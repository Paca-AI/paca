// Package projectgroupdom defines project groups: a workspace-level name that
// projects can be filed under. A project is in at most one group, and groups
// are flat.
package projectgroupdom

import (
	"time"

	"github.com/google/uuid"
)

// MaxNameLength is the longest group name, in characters.
const MaxNameLength = 100

// Group is a project group.
type Group struct {
	ID        uuid.UUID
	Name      string
	CreatedBy *uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
	// ProjectCount is how many projects of the group the viewer sees.
	ProjectCount int
}

// Project is a project that was in a deleted group.
type Project struct {
	ID   uuid.UUID
	Name string
}

// Viewer is whose view of the groups is read. It follows the rule of
// GET /projects: every project, or those the account is a member of.
type Viewer struct {
	AccountID   uuid.UUID
	AllProjects bool
}
