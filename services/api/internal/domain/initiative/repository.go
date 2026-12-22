package initiativedom

import (
	"context"

	"github.com/google/uuid"
)

// Filter narrows the initiative list. All set fields must match.
type Filter struct {
	Statuses []Status
	OwnerID  *uuid.UUID
}

// Repository stores initiatives and their links.
//
// Methods that read linked work (Work, ListTasks) filter it by the per-project
// task scopes attached to ctx (iam.WithProjectScopes). A context without them
// is an internal caller and sees everything, so a request handler must always
// attach them.
type Repository interface {
	// List returns live initiatives, newest first, starting after cursor. It
	// keeps only those the "initiative" scope on ctx allows (iam.WithScope); a
	// context without one sees all.
	List(ctx context.Context, filter Filter, after *Cursor, limit int) (items []*Initiative, hasMore bool, err error)
	// ListForTask applies both the initiative and task scopes. A missing,
	// deleted or out-of-project task returns taskdom.ErrTaskNotFound.
	ListForTask(ctx context.Context, projectID, taskID uuid.UUID) ([]TaskInitiative, error)
	// FindByID returns ErrNotFound for a missing or deleted initiative.
	FindByID(ctx context.Context, id uuid.UUID) (*Initiative, error)
	Create(ctx context.Context, in *Initiative) error
	// Update reads a live initiative under a row lock, lets apply change it and
	// stores the result, so that concurrent edits cannot overwrite each other.
	// An error from apply stores nothing. apply must not call the repository.
	Update(ctx context.Context, id uuid.UUID, apply func(*Initiative) error) error
	// Delete soft-deletes.
	Delete(ctx context.Context, id uuid.UUID) error
	// OwnerExists reports whether id is a live account.
	OwnerExists(ctx context.Context, id uuid.UUID) (bool, error)

	// ProjectIDs returns the live participating projects of the initiatives.
	ProjectIDs(ctx context.Context, initiativeIDs []uuid.UUID) ([]uuid.UUID, error)
	// Work returns the progress of each initiative's linked work, in one pass.
	Work(ctx context.Context, initiativeIDs []uuid.UUID) (map[uuid.UUID]Work, error)

	// AddProject makes a live project participate; repeating it is a no-op. It
	// returns projectdom.ErrNotFound when there is no such project.
	AddProject(ctx context.Context, initiativeID, projectID uuid.UUID, by *uuid.UUID) error
	// RemoveProject drops the project and the links to its tasks.
	RemoveProject(ctx context.Context, initiativeID, projectID uuid.UUID) error
	// AddTask links the task and, in the same transaction, adds its project.
	// It returns taskdom.ErrTaskNotFound unless the task is live and belongs
	// to projectID.
	AddTask(ctx context.Context, initiativeID, projectID, taskID uuid.UUID, by *uuid.UUID) error
	// RemoveTask drops the link; the project stays.
	RemoveTask(ctx context.Context, initiativeID, taskID uuid.UUID) error
	// ListTasks returns the readable directly linked tasks, oldest link first.
	ListTasks(ctx context.Context, initiativeID uuid.UUID, after *Cursor, limit int) (items []*LinkedTask, hasMore bool, err error)
}
