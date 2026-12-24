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
}
