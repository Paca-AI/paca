package initiativedom

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// CreateInput is a new initiative.
type CreateInput struct {
	Title       string
	Description json.RawMessage
	Status      Status
	Importance  int
	OwnerID     *uuid.UUID
	StartDate   *time.Time
	TargetDate  *time.Time
	Metric      MetricPatch
	CreatedBy   *uuid.UUID
}

// UpdateInput changes only what is set. For the double pointers, nil leaves
// the value, a pointer to nil clears it.
type UpdateInput struct {
	Title       *string
	Description *json.RawMessage
	Status      *Status
	Importance  *int
	OwnerID     **uuid.UUID
	StartDate   **time.Time
	TargetDate  **time.Time
	// Metric changes the named parts of the metric; ClearMetric removes it.
	Metric      MetricPatch
	ClearMetric bool
}

// MetricPatch changes parts of a metric; nil leaves a part, a pointer to nil
// clears it.
type MetricPatch struct {
	Name     **string
	Unit     **string
	Baseline **float64
	Target   **float64
	Current  **float64
}

// Service is the initiative use cases. None of its methods decides
// permissions. The handler attaches the relevant list scopes to ctx before
// reading initiatives and linked work (see Repository).
type Service interface {
	List(ctx context.Context, filter Filter, cursor string, limit int) (items []*Initiative, next string, err error)
	ListForTask(ctx context.Context, projectID, taskID uuid.UUID) ([]TaskInitiative, error)
	Get(ctx context.Context, id uuid.UUID) (*Initiative, error)
	Create(ctx context.Context, in CreateInput) (*Initiative, error)
	Update(ctx context.Context, id uuid.UUID, in UpdateInput) (*Initiative, error)
	Delete(ctx context.Context, id uuid.UUID) error

	ProjectIDs(ctx context.Context, initiativeIDs []uuid.UUID) ([]uuid.UUID, error)
	Work(ctx context.Context, initiativeIDs []uuid.UUID) (map[uuid.UUID]Work, error)

	AddProject(ctx context.Context, id, projectID uuid.UUID, by *uuid.UUID) error
	RemoveProject(ctx context.Context, id, projectID uuid.UUID) error
	AddTask(ctx context.Context, id, projectID, taskID uuid.UUID, by *uuid.UUID) error
	RemoveTask(ctx context.Context, id, taskID uuid.UUID) error
	ListTasks(ctx context.Context, id uuid.UUID, cursor string, limit int) (items []*LinkedTask, next string, err error)
}
