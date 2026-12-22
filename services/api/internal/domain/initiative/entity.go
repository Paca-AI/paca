// Package initiativedom defines the initiative aggregate: a workspace-level
// outcome that work in several projects contributes to. Work stays in its own
// project; an initiative only links to it.
package initiativedom

import (
	"encoding/json"
	"math"
	"time"

	"github.com/google/uuid"

	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// Status is where an initiative stands. It is changed by a person: finishing
// the linked work does not complete an initiative.
type Status string

// Initiative statuses.
const (
	StatusProposed  Status = "proposed"
	StatusActive    Status = "active"
	StatusPaused    Status = "paused"
	StatusCompleted Status = "completed"
	StatusCanceled  Status = "canceled"
)

// ValidStatuses is the set of accepted status values.
var ValidStatuses = map[Status]bool{
	StatusProposed: true, StatusActive: true, StatusPaused: true,
	StatusCompleted: true, StatusCanceled: true,
}

// Field length limits, in characters.
const (
	MaxTitleLength      = 255
	MaxMetricNameLength = 120
	MaxMetricUnitLength = 24
)

// Metric is an initiative's single success metric. Every field is optional.
type Metric struct {
	Name     *string
	Unit     *string
	Baseline *float64
	Target   *float64
	Current  *float64
	// UpdatedAt is when Current was last entered.
	UpdatedAt *time.Time
}

// IsZero reports whether no part of the metric is set.
func (m Metric) IsZero() bool {
	return m.Name == nil && m.Unit == nil && m.Baseline == nil && m.Target == nil && m.Current == nil
}

// Progress is how far the metric has moved from its baseline to its target,
// (current-baseline)/(target-baseline), for metrics that should rise or fall.
// It can be below 0 or above 1, and is nil when a value is missing or the
// target equals the baseline. It is also nil when the values are so far apart
// that the ratio is not a finite number, which JSON cannot carry.
func (m Metric) Progress() *float64 {
	if m.Baseline == nil || m.Target == nil || m.Current == nil || *m.Target == *m.Baseline {
		return nil
	}
	p := (*m.Current - *m.Baseline) / (*m.Target - *m.Baseline)
	if math.IsNaN(p) || math.IsInf(p, 0) {
		return nil
	}
	return &p
}

// Owner is the account that answers for an initiative.
type Owner struct {
	ID   uuid.UUID
	Name string
}

// Initiative is a workspace-level outcome.
type Initiative struct {
	ID          uuid.UUID
	Title       string
	Description json.RawMessage
	Status      Status
	Importance  int
	Owner       *Owner
	// StartDate and TargetDate are calendar days (midnight UTC).
	StartDate  *time.Time
	TargetDate *time.Time
	Metric     Metric
	CreatedBy  *uuid.UUID
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// ProjectWork is the progress of one participating project's linked work, as
// far as the caller may see it.
type ProjectWork struct {
	ProjectID    uuid.UUID
	Name         string
	TaskIDPrefix string
	Total        int
	Done         int
}

// Work is the progress of an initiative's linked work: every directly linked
// task plus all descendants, counting only leaf tasks, each once.
type Work struct {
	Total    int
	Done     int
	Projects []ProjectWork
	// Partial is set when some linked work is hidden from the caller. It says
	// nothing about how much or where.
	Partial bool
}

// TaskInitiative is the link shown on a task. A direct link takes precedence
// when the same initiative also links one of the task's ancestors.
type TaskInitiative struct {
	ID        uuid.UUID
	Title     string
	Inherited bool
}

// LinkedTask is a task linked directly to an initiative, with the progress of
// the leaf tasks under it (itself when it has no subtasks).
type LinkedTask struct {
	Task *taskdom.Task
	// TaskIDPrefix is its project's, for the task's key.
	TaskIDPrefix string
	LinkedAt     time.Time
	Total        int
	Done         int
}
