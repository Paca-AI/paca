// Package projectgroupdom defines project groups: a workspace-level name that
// projects can be filed under, and through which people get access to all of them
// at once. A project is in at most one group, and groups are flat.
package projectgroupdom

import (
	"time"

	"github.com/google/uuid"

	roledom "github.com/Paca-AI/api/internal/domain/role"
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

// Member is an account that has its Roles in every project of a group.
type Member struct {
	AccountID uuid.UUID
	Type      string // "human", "agent" or "service_account"
	Name      string
	// Username is the user's login name or the agent's handle; empty for a
	// service account.
	Username string
	// Roles are sorted by name. They are never empty.
	Roles []roledom.Summary
	// LimitedByAllowlist is true for an agent whose allow-list leaves out a
	// project of the group. It has no access there through the group.
	LimitedByAllowlist bool
	// Deleted is true for a deleted user. They keep their roles, which give no
	// access any more.
	Deleted bool
}

// SetMemberInput replaces the roles an account holds in a group. No roles means
// the account leaves the group.
type SetMemberInput struct {
	GroupID   uuid.UUID
	AccountID uuid.UUID
	RoleIDs   []uuid.UUID
	By        *uuid.UUID
}
