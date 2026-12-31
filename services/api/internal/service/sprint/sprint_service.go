// Package sprintsvc implements sprint application services.
package sprintsvc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/messaging"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
)

// Service is the concrete implementation of sprintdom.SprintService.
type Service struct {
	repo      sprintdom.SprintRepository
	taskRepo  taskdom.TaskRepository
	publisher *messaging.Publisher
	activity  activitysvc.Recorder
	// taskActivity is where the tasks a completed sprint moves get their
	// history entry, and taskSnapshot what realtime clients patch their copy of
	// the task with; see WithTaskActivity.
	taskActivity taskdom.ActivityRecorder
	taskSnapshot func(*taskdom.Task) any
}

// New returns a configured sprint service. publisher may be nil; real-time
// events are then skipped silently.
func New(repo sprintdom.SprintRepository, taskRepo taskdom.TaskRepository, publisher *messaging.Publisher) *Service {
	return &Service{repo: repo, taskRepo: taskRepo, publisher: publisher, activity: activitysvc.NewRecorder(publisher)}
}

// WithTaskActivity sets where the history of a task learns that completing its
// sprint moved it. Without it nothing is recorded there. snapshot renders a
// task as the task routes return it (dto.TaskSnapshot), which this package
// cannot import from the transport layer.
func (s *Service) WithTaskActivity(rec taskdom.ActivityRecorder, snapshot func(*taskdom.Task) any) *Service {
	s.taskActivity, s.taskSnapshot = rec, snapshot
	return s
}

// record fans a sprint change out to realtime and the activity log. The
// payload keeps the project_id/sprint_id realtime clients key on, plus the
// name and status so a deleted sprint's entry still reads correctly.
func (s *Service) record(ctx context.Context, topic string, sp *sprintdom.Sprint) {
	var snapshot any
	if topic != events.TopicSprintDeleted {
		snapshot = SprintSnapshot(sp)
	}
	s.activity.Record(ctx, activitysvc.Entry{
		Snapshot:   snapshot,
		ProjectID:  sp.ProjectID,
		EntityType: events.EntitySprint,
		EntityID:   sp.ID,
		Topic:      topic,
		Payload: map[string]any{
			"project_id": sp.ProjectID.String(),
			"sprint_id":  sp.ID.String(),
			"name":       sp.Name,
			"status":     string(sp.Status),
		},
	})
}

// SprintSnapshot is the sprint as realtime clients patch it into their cache:
// the same JSON the sprint routes return (dto.SprintResponse), kept in step
// with it by a test, since this package cannot import the transport layer.
func SprintSnapshot(sp *sprintdom.Sprint) map[string]any {
	m := map[string]any{
		"version":    sp.Version,
		"id":         sp.ID,
		"project_id": sp.ProjectID,
		"name":       sp.Name,
		"status":     sp.Status,
		"created_at": sp.CreatedAt,
		"updated_at": sp.UpdatedAt,
	}
	if sp.StartDate != nil {
		m["start_date"] = sp.StartDate
	}
	if sp.EndDate != nil {
		m["end_date"] = sp.EndDate
	}
	if sp.Goal != nil {
		m["goal"] = sp.Goal
	}
	return m
}

// publishSprintActivity durably records a sprint reaching eventType on
// StreamSprintActivities, alongside (not instead of) publish's pub/sub
// notification — see that stream's docstring for why a sprint trigger needs
// this rather than the pub/sub channel. eventType must match one of the
// TriggerSprint* constants in internal/domain/automation/entity.go exactly;
// kept as a plain string here rather than importing that package, the same
// loose coupling task activities already have from automation's trigger
// matching.
//
// Carries a full field snapshot rather than just sp.ID so the consumer never
// needs to re-fetch the sprint from Postgres to build the walk's context —
// which matters most for sprint_deleted: DeleteSprint hard-deletes the row
// (no deleted_at column) before this is called, so a re-fetch-by-ID would
// always 404 for that one event type specifically.
func (s *Service) publishSprintActivity(ctx context.Context, eventType string, sp *sprintdom.Sprint) {
	if s.publisher == nil {
		return
	}
	fields := map[string]any{
		"sprint_id":  sp.ID.String(),
		"project_id": sp.ProjectID.String(),
		"event_type": eventType,
		"name":       sp.Name,
		"status":     string(sp.Status),
	}
	if sp.Goal != nil {
		fields["goal"] = *sp.Goal
	}
	if sp.StartDate != nil {
		fields["start_date"] = sp.StartDate.Format(time.RFC3339)
	}
	if sp.EndDate != nil {
		fields["end_date"] = sp.EndDate.Format(time.RFC3339)
	}
	_ = s.publisher.AppendFlat(ctx, events.StreamSprintActivities, fields)
}

// ListSprints returns one page of a project's sprints.
func (s *Service) ListSprints(ctx context.Context, projectID uuid.UUID, filter sprintdom.SprintFilter, cursorAfter *string, limit int) ([]*sprintdom.Sprint, bool, int, error) {
	return s.repo.ListSprints(ctx, projectID, filter, cursorAfter, limit)
}

// ListAllSprints returns every sprint of a project.
func (s *Service) ListAllSprints(ctx context.Context, projectID uuid.UUID) ([]*sprintdom.Sprint, error) {
	return s.repo.ListAllSprints(ctx, projectID)
}

// GetSprint returns the sprint with the given ID, verifying it belongs to projectID.
func (s *Service) GetSprint(ctx context.Context, projectID, id uuid.UUID) (*sprintdom.Sprint, error) {
	sp, err := s.repo.FindSprintByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if sp.ProjectID != projectID {
		return nil, sprintdom.ErrSprintNotFound
	}
	return sp, nil
}

// CreateSprint creates a new sprint for the given project.
func (s *Service) CreateSprint(ctx context.Context, in sprintdom.CreateSprintInput) (*sprintdom.Sprint, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, sprintdom.ErrSprintNameInvalid
	}

	status := in.Status
	if status == "" {
		status = sprintdom.SprintStatusPlanned
	}
	if !sprintdom.ValidSprintStatuses[status] {
		return nil, sprintdom.ErrSprintStatusInvalid
	}
	if endsBeforeStart(in.StartDate, in.EndDate) {
		return nil, sprintdom.ErrSprintDateRangeInvalid
	}

	now := time.Now()
	sp := &sprintdom.Sprint{
		ID:        uuid.New(),
		ProjectID: in.ProjectID,
		Name:      name,
		StartDate: in.StartDate,
		EndDate:   in.EndDate,
		Goal:      in.Goal,
		Status:    status,
		CreatedAt: now,
		UpdatedAt: now,
	}

	if err := s.repo.CreateSprint(ctx, sp); err != nil {
		return nil, err
	}
	s.record(ctx, events.TopicSprintCreated, sp)
	s.publishSprintActivity(ctx, "sprint_created", sp)
	return sp, nil
}

// UpdateSprint updates the mutable fields of an existing sprint,
// verifying it belongs to projectID. The only distinguished transition is
// into Active status ("sprint_started") — every other field edit, including
// a status change to anything other than Active, only fires the generic
// pub/sub TopicSprintUpdated, same as before this method looked at what
// changed at all.
func (s *Service) UpdateSprint(ctx context.Context, projectID, id uuid.UUID, in sprintdom.UpdateSprintInput) (*sprintdom.Sprint, error) {
	wasActive := false
	sp, err := s.repo.UpdateSprintAtomic(ctx, id, func(sp *sprintdom.Sprint) error {
		if sp.ProjectID != projectID {
			return sprintdom.ErrSprintNotFound
		}
		if in.IfVersion != nil && sp.Version != *in.IfVersion {
			return sprintdom.ErrVersionConflict
		}
		wasActive = sp.Status == sprintdom.SprintStatusActive

		if name := strings.TrimSpace(in.Name); name != "" {
			sp.Name = name
		}
		if in.StartDate != nil {
			sp.StartDate = *in.StartDate
		}
		if in.EndDate != nil {
			sp.EndDate = *in.EndDate
		}
		// Checked only when a date changes, so a sprint saved reversed before this
		// check can still be renamed or have its status changed.
		if (in.StartDate != nil || in.EndDate != nil) && endsBeforeStart(sp.StartDate, sp.EndDate) {
			return sprintdom.ErrSprintDateRangeInvalid
		}
		if in.Goal != nil {
			sp.Goal = *in.Goal
		}
		if in.Status != nil {
			if !sprintdom.ValidSprintStatuses[*in.Status] {
				return sprintdom.ErrSprintStatusInvalid
			}
			sp.Status = *in.Status
		}
		sp.UpdatedAt = time.Now()
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, events.TopicSprintUpdated, sp)
	if sp.Status == sprintdom.SprintStatusActive && !wasActive {
		s.publishSprintActivity(ctx, "sprint_started", sp)
	}
	return sp, nil
}

// DeleteSprint removes a sprint by ID, verifying it belongs to projectID. Its
// tasks go to the backlog, and each gets a history entry.
func (s *Service) DeleteSprint(ctx context.Context, projectID, id uuid.UUID, actorID *uuid.UUID) error {
	sp, err := s.repo.FindSprintByID(ctx, id)
	if err != nil {
		return err
	}
	if sp.ProjectID != projectID {
		return sprintdom.ErrSprintNotFound
	}
	tasks, err := s.repo.DeleteSprint(ctx, id)
	if err != nil {
		return err
	}
	// The sprint is gone, so there is no second try that could still record this:
	// it goes on when the caller hangs up.
	ctx = context.WithoutCancel(ctx)
	s.recordMoves(ctx, tasks, taskdom.FieldChange{Field: "sprint", Old: id.String(), New: "", OldName: sp.Name}, taskdom.RecordActivityInput{ActorID: actorID})
	s.record(ctx, events.TopicSprintDeleted, sp)
	s.publishSprintActivity(ctx, "sprint_deleted", sp)
	return nil
}

// CompleteSprint bulk-moves all non-done tasks out of the sprint and marks
// the sprint as completed in two sequential writes.  Tasks whose status
// has category "done" are left in place.  Every moved task gets a history entry.
// Verifies the sprint belongs to projectID.
func (s *Service) CompleteSprint(ctx context.Context, projectID, id uuid.UUID, in sprintdom.CompleteSprintInput) (*sprintdom.Sprint, error) {
	sp, err := s.repo.FindSprintByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if sp.ProjectID != projectID {
		return nil, sprintdom.ErrSprintNotFound
	}
	if sp.Status == sprintdom.SprintStatusCompleted {
		return nil, sprintdom.ErrSprintAlreadyComplete
	}
	if in.MoveToSprintID != nil {
		if *in.MoveToSprintID == id {
			return nil, fmt.Errorf("%w: cannot move tasks to the sprint being completed", sprintdom.ErrSprintStatusInvalid)
		}
		target, err := s.repo.FindSprintByID(ctx, *in.MoveToSprintID)
		if err != nil {
			return nil, err
		}
		if target.ProjectID != projectID {
			return nil, sprintdom.ErrSprintNotFound
		}
		if target.Status == sprintdom.SprintStatusCompleted {
			return nil, fmt.Errorf("%w: cannot move tasks to a completed sprint", sprintdom.ErrSprintAlreadyComplete)
		}
	}

	// Move non-done tasks first so a subsequent failure leaves the sprint
	// in its original state (retrying the complete is then still possible).
	// The move is idempotent, so two concurrent completes both running it is
	// harmless; the status flip below is the serialized step and only one wins.
	moved, err := s.taskRepo.BulkMoveSprintTasks(ctx, sp.ProjectID, id, in.MoveToSprintID)
	if err != nil {
		return nil, err
	}
	// Recorded here and not after the status flip: the tasks have moved even if
	// the flip fails, and a retry finds none of them left to record.
	// For the same reason it goes on when the caller hangs up.
	to := ""
	if in.MoveToSprintID != nil {
		to = in.MoveToSprintID.String()
	}
	s.recordMoves(context.WithoutCancel(ctx), moved, taskdom.FieldChange{Field: "sprint", Old: id.String(), New: to}, taskdom.RecordActivityInput{ActorID: in.ActorID, Origin: in.Origin})

	sp, err = s.repo.UpdateSprintAtomic(ctx, id, func(cur *sprintdom.Sprint) error {
		if cur.Status == sprintdom.SprintStatusCompleted {
			return sprintdom.ErrSprintAlreadyComplete
		}
		cur.Status = sprintdom.SprintStatusCompleted
		cur.UpdatedAt = time.Now()
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, events.TopicSprintCompleted, sp)
	s.publishSprintActivity(ctx, "sprint_completed", sp)
	return sp, nil
}

// recordMoves adds change to the history of each task, as the task's own update
// endpoint does (best-effort). It also starts "sprint changed" automations. by
// says who made the change.
func (s *Service) recordMoves(ctx context.Context, tasks []*taskdom.Task, change taskdom.FieldChange, by taskdom.RecordActivityInput) {
	if s.taskActivity == nil || len(tasks) == 0 {
		return
	}
	entry := by
	entry.ActivityType = taskdom.ActivityTypeTaskUpdated
	entry.Content, _ = json.Marshal(map[string]any{"changes": []taskdom.FieldChange{change}})
	for _, t := range tasks {
		entry.TaskID, entry.ProjectID, entry.Snapshot = t.ID, t.ProjectID, s.taskSnapshot(t)
		_ = s.taskActivity.RecordActivity(ctx, entry)
	}
}

// endsBeforeStart reports whether both dates are set and end is earlier than
// start. A sprint may end on the day it starts.
func endsBeforeStart(start, end *time.Time) bool {
	return start != nil && end != nil && end.Before(*start)
}
