package projectgroupdom

import (
	"context"

	"github.com/google/uuid"
)

// Service is the project group use cases. None of its methods decides
// permissions; List and Get need the scope described at Repository.
type Service interface {
	List(ctx context.Context, viewer Viewer) ([]*Group, error)
	Get(ctx context.Context, viewer Viewer, id uuid.UUID) (*Group, error)
	Create(ctx context.Context, name string, by *uuid.UUID) (*Group, error)
	Rename(ctx context.Context, id uuid.UUID, name string) error
	Delete(ctx context.Context, id uuid.UUID) error
	// ListMembers returns a page of the group's members and the cursor of the next
	// one, nil on the last page.
	ListMembers(ctx context.Context, id uuid.UUID, search string, limit int, cursorAfter *string) ([]*Member, *string, error)
	// SetMember replaces the roles an account holds in the group; without roles it
	// leaves, and the result is nil.
	SetMember(ctx context.Context, in SetMemberInput) (*Member, error)
}
