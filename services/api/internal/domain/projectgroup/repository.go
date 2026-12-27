package projectgroupdom

import (
	"context"

	"github.com/google/uuid"
)

// Repository stores project groups.
//
// List and Find return a group only to a viewer who sees a project in it, or
// whom the "project_group" scope on ctx (iam.WithScope) allows it. A context
// without that scope is an internal caller and sees every group, so a request
// handler must always attach one.
type Repository interface {
	// List returns the visible groups by name.
	List(ctx context.Context, viewer Viewer) ([]*Group, error)
	// Find returns ErrNotFound for a missing or invisible group.
	Find(ctx context.Context, viewer Viewer, id uuid.UUID) (*Group, error)
	Create(ctx context.Context, g *Group) error
	Rename(ctx context.Context, id uuid.UUID, name string) error
	// Delete removes the group and returns the projects that were in it. They
	// stay, without a group. An unknown group is ErrNotFound, one that still has
	// members ErrHasMembers.
	Delete(ctx context.Context, id uuid.UUID) ([]Project, error)

	// ListMembers returns up to limit members by name, starting after cursorAfter
	// (nil for the first page), and the cursor of the next page if there is one.
	// Every word of search must be in the name, username or handle.
	ListMembers(ctx context.Context, groupID uuid.UUID, search string, limit int, cursorAfter *string) ([]*Member, *string, error)
	// SetMember stores the account's roles in the group and, in the same
	// transaction, gives it a membership in every project of the group or ends
	// those it had only through the group. It returns the member, nil when the
	// account is not in the group any more.
	//
	// Leaving a group always works, also for an account that is not in it. Giving
	// roles fails with roledom.ErrUserNotFound for a missing or deleted account,
	// projectdom.ErrAgentNotInvitable for an agent that belongs to one project,
	// and roledom.ErrNotAttachable for a role that is not a workspace role.
	//
	// Call it inside GroupAccess.Change (package projectsvc), which drops the
	// cached member lists, has open connections checked again and records who came
	// and went.
	SetMember(ctx context.Context, in SetMemberInput) (*Member, error)
}
