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
	// stay, without a group. An unknown group is ErrNotFound.
	Delete(ctx context.Context, id uuid.UUID) ([]Project, error)
}
