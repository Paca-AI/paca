// Package sprintsvc_test contains unit tests for the sprint service layer.
package sprintsvc_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	sprintsvc "github.com/Paca-AI/api/internal/service/sprint"
)

// ---------------------------------------------------------------------------
// Fake repository
// ---------------------------------------------------------------------------

type fakeSprintRepo struct {
	mu      sync.RWMutex
	sprints map[uuid.UUID]*sprintdom.Sprint
	// What DeleteSprint returns.
	tasksOfDeleted []*taskdom.Task
	deleteErr      error
	onDelete       func()
}

func newFakeSprintRepo() *fakeSprintRepo {
	return &fakeSprintRepo{sprints: make(map[uuid.UUID]*sprintdom.Sprint)}
}

func (r *fakeSprintRepo) ListSprints(ctx context.Context, projectID uuid.UUID, _ sprintdom.SprintFilter, _ *string, _ int) ([]*sprintdom.Sprint, bool, int, error) {
	out, err := r.ListAllSprints(ctx, projectID)
	return out, false, len(out), err
}
func (r *fakeSprintRepo) ListAllSprints(_ context.Context, projectID uuid.UUID) ([]*sprintdom.Sprint, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*sprintdom.Sprint, 0)
	for _, s := range r.sprints {
		if s.ProjectID == projectID {
			cp := *s
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *fakeSprintRepo) FindSprintByID(_ context.Context, id uuid.UUID) (*sprintdom.Sprint, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.sprints[id]
	if !ok {
		return nil, sprintdom.ErrSprintNotFound
	}
	cp := *s
	return &cp, nil
}

func (r *fakeSprintRepo) CreateSprint(_ context.Context, s *sprintdom.Sprint) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *s
	r.sprints[s.ID] = &cp
	return nil
}

func (r *fakeSprintRepo) UpdateSprint(_ context.Context, s *sprintdom.Sprint) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.sprints[s.ID]; !ok {
		return sprintdom.ErrSprintNotFound
	}
	cp := *s
	r.sprints[s.ID] = &cp
	return nil
}

func (r *fakeSprintRepo) UpdateSprintAtomic(ctx context.Context, id uuid.UUID, decide func(*sprintdom.Sprint) error) (*sprintdom.Sprint, error) {
	cur, err := r.FindSprintByID(ctx, id)
	if err != nil {
		return nil, err
	}
	cp := *cur
	if err := decide(&cp); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := cp
	r.sprints[id] = &st
	return &cp, nil
}

func (r *fakeSprintRepo) DeleteSprint(_ context.Context, id uuid.UUID) ([]*taskdom.Task, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deleteErr != nil {
		return nil, r.deleteErr
	}
	delete(r.sprints, id)
	if r.onDelete != nil {
		r.onDelete()
	}
	return r.tasksOfDeleted, nil
}

// ---------------------------------------------------------------------------
// Fake task repository (subset needed by sprint service)
// ---------------------------------------------------------------------------

type fakeTaskRepo struct {
	mu            sync.RWMutex
	tasks         map[uuid.UUID]*taskdom.Task
	statuses      map[uuid.UUID]*taskdom.TaskStatus
	bulkMoveCalls int
}

func newFakeTaskRepo() *fakeTaskRepo {
	return &fakeTaskRepo{
		tasks:    make(map[uuid.UUID]*taskdom.Task),
		statuses: make(map[uuid.UUID]*taskdom.TaskStatus),
	}
}

func (r *fakeTaskRepo) ListTasks(_ context.Context, projectID uuid.UUID, filter taskdom.TaskFilter, _ int, _ taskdom.TaskSort) ([]*taskdom.Task, bool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*taskdom.Task
	for _, t := range r.tasks {
		if t.ProjectID == projectID && t.DeletedAt == nil {
			cp := *t
			out = append(out, &cp)
		}
	}
	_ = filter
	return out, false, nil
}
func (r *fakeTaskRepo) FindTaskByID(_ context.Context, id uuid.UUID) (*taskdom.Task, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tasks[id]
	if !ok {
		return nil, taskdom.ErrTaskNotFound
	}
	cp := *t
	return &cp, nil
}
func (r *fakeTaskRepo) FindTaskByNumber(_ context.Context, _ uuid.UUID, _ int64) (*taskdom.Task, error) {
	return nil, taskdom.ErrTaskNotFound
}
func (r *fakeTaskRepo) FindTaskByKey(_ context.Context, _ string, _ int64) (*taskdom.Task, error) {
	return nil, taskdom.ErrTaskNotFound
}
func (r *fakeTaskRepo) CreateTask(_ context.Context, t *taskdom.Task) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *t
	r.tasks[t.ID] = &cp
	return nil
}
func (r *fakeTaskRepo) UpdateTask(_ context.Context, t *taskdom.Task) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *t
	r.tasks[t.ID] = &cp
	return nil
}
func (r *fakeTaskRepo) UpdateTaskFields(ctx context.Context, t *taskdom.Task, _ []taskdom.TaskField, _ map[string]any) error {
	return r.UpdateTask(ctx, t)
}

func (r *fakeTaskRepo) UpdateTaskAtomic(_ context.Context, id uuid.UUID, decide func(current *taskdom.Task) (*taskdom.Task, error)) (*taskdom.Task, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.tasks[id]
	if !ok {
		return nil, taskdom.ErrTaskNotFound
	}
	cp := *t
	next, err := decide(&cp)
	if err != nil {
		return nil, err
	}
	if next == nil {
		return &cp, nil
	}
	nc := *next
	r.tasks[id] = &nc
	return next, nil
}
func (r *fakeTaskRepo) DeleteTask(_ context.Context, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tasks, id)
	return nil
}

// CreateStatus is a test helper to seed a TaskStatus into the fake.
func (r *fakeTaskRepo) CreateStatus(_ context.Context, s *taskdom.TaskStatus) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *s
	r.statuses[s.ID] = &cp
	return nil
}

// BulkMoveSprintTasks moves non-done tasks from sourceSprintID to targetSprintID.
func (r *fakeTaskRepo) CountTasks(_ context.Context, projectID uuid.UUID, filter taskdom.TaskFilter) (int64, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var count int64
	for _, t := range r.tasks {
		if t.ProjectID != projectID || t.DeletedAt != nil {
			continue
		}
		if filter.SprintID != nil && (t.SprintID == nil || *t.SprintID != *filter.SprintID) {
			continue
		}
		if filter.BacklogOnly && t.SprintID != nil {
			continue
		}
		count++
	}
	return count, nil
}

func (r *fakeTaskRepo) SumTaskField(_ context.Context, _ uuid.UUID, _ taskdom.TaskFilter, _ string) (float64, error) {
	return 0, nil
}

func (r *fakeTaskRepo) ListTaskLinks(_ context.Context, _ uuid.UUID, _ *string, _ int) ([]*taskdom.TaskLink, bool, int, error) {
	return []*taskdom.TaskLink{}, false, 0, nil
}

func (r *fakeTaskRepo) ListAllTaskLinks(_ context.Context, _ uuid.UUID) ([]*taskdom.TaskLink, error) {
	return []*taskdom.TaskLink{}, nil
}

func (r *fakeTaskRepo) ListProjectTaskLinks(_ context.Context, _ uuid.UUID, _ taskdom.LinkType, _ *string, _ int) ([]*taskdom.TaskLink, bool, error) {
	return []*taskdom.TaskLink{}, false, nil
}

func (r *fakeTaskRepo) FindTaskLinkByID(_ context.Context, _ uuid.UUID) (*taskdom.TaskLink, error) {
	return nil, taskdom.ErrTaskLinkNotFound
}

func (r *fakeTaskRepo) CreateTaskLinkIfNotExists(_ context.Context, _ *taskdom.TaskLink) (bool, error) {
	return true, nil
}

func (r *fakeTaskRepo) DeleteTaskLink(_ context.Context, _ uuid.UUID) error {
	return nil
}

func (r *fakeTaskRepo) ListAssignedTasks(_ context.Context, _ []uuid.UUID, _ int, _ *string) ([]*taskdom.Task, bool, error) {
	return nil, false, nil
}

func (r *fakeTaskRepo) ListWaitingTasks(_ context.Context, _ []uuid.UUID, _ int) ([]*taskdom.Task, bool, error) {
	return nil, false, nil
}

func (r *fakeTaskRepo) CountOpenTasksByProjects(_ context.Context, _ []uuid.UUID) (int64, error) {
	return 0, nil
}

func (r *fakeTaskRepo) ListDistinctTags(_ context.Context, _ uuid.UUID) ([]string, error) {
	return nil, nil
}

func (r *fakeTaskRepo) BulkMoveSprintTasks(_ context.Context, projectID, sourceSprintID uuid.UUID, targetSprintID *uuid.UUID) ([]*taskdom.Task, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bulkMoveCalls++
	var moved []*taskdom.Task
	for _, t := range r.tasks {
		if t.ProjectID != projectID || t.DeletedAt != nil {
			continue
		}
		if t.SprintID == nil || *t.SprintID != sourceSprintID {
			continue
		}
		// Skip done-category tasks.
		if t.StatusID != nil {
			if s, ok := r.statuses[*t.StatusID]; ok && s.Category == taskdom.StatusCategoryDone {
				continue
			}
		}
		t.SprintID = targetSprintID
		cp := *t
		moved = append(moved, &cp)
	}
	return moved, nil
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestCreateSprint_OK(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)
	projectID := uuid.New()

	start := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 4, 14, 0, 0, 0, 0, time.UTC)
	goal := "Ship v1"

	sp, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Sprint 1",
		StartDate: &start,
		EndDate:   &end,
		Goal:      &goal,
		Status:    sprintdom.SprintStatusPlanned,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sp.Name != "Sprint 1" {
		t.Errorf("expected Name=Sprint 1, got %q", sp.Name)
	}
	if sp.Status != sprintdom.SprintStatusPlanned {
		t.Errorf("expected status planned, got %q", sp.Status)
	}
}

func TestCreateSprint_DefaultStatus(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)

	sp, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: uuid.New(),
		Name:      "Sprint X",
		// Status omitted — should default to planned
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sp.Status != sprintdom.SprintStatusPlanned {
		t.Errorf("expected default status planned, got %q", sp.Status)
	}
}

func TestCreateSprint_EmptyName(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)

	_, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: uuid.New(),
		Name:      "   ",
	})
	if err != sprintdom.ErrSprintNameInvalid {
		t.Errorf("expected ErrSprintNameInvalid, got %v", err)
	}
}

func TestCreateSprint_InvalidStatus(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)

	_, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: uuid.New(),
		Name:      "Bad Sprint",
		Status:    "unknown",
	})
	if err != sprintdom.ErrSprintStatusInvalid {
		t.Errorf("expected ErrSprintStatusInvalid, got %v", err)
	}
}

func TestUpdateSprint_ActivateSprint(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)
	projectID := uuid.New()

	sp, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Sprint 2",
		Status:    sprintdom.SprintStatusPlanned,
	})

	active := sprintdom.SprintStatusActive
	updated, err := svc.UpdateSprint(ctx, sp.ProjectID, sp.ID, sprintdom.UpdateSprintInput{
		Name:   "Sprint 2",
		Status: &active,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.Status != sprintdom.SprintStatusActive {
		t.Errorf("expected status active, got %q", updated.Status)
	}
}

func TestUpdateSprint_IfVersionRefusesAStaleWrite(t *testing.T) {
	ctx := context.Background()
	repo := newFakeSprintRepo()
	svc := sprintsvc.New(repo, newFakeTaskRepo(), nil)
	sp, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{ProjectID: uuid.New(), Name: "S", Status: sprintdom.SprintStatusPlanned})
	repo.sprints[sp.ID].Version = 3

	stale, fresh := int64(2), int64(3)
	if _, err := svc.UpdateSprint(ctx, sp.ProjectID, sp.ID, sprintdom.UpdateSprintInput{Name: "stale", IfVersion: &stale}); !errors.Is(err, sprintdom.ErrVersionConflict) {
		t.Fatalf("a stale version must conflict, got %v", err)
	}
	if updated, err := svc.UpdateSprint(ctx, sp.ProjectID, sp.ID, sprintdom.UpdateSprintInput{Name: "fresh", IfVersion: &fresh}); err != nil || updated.Name != "fresh" {
		t.Fatalf("the current version must apply: %v %v", updated, err)
	}
}

func TestUpdateSprint_InvalidStatus(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)

	sp, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: uuid.New(),
		Name:      "Sprint 3",
	})

	bad := sprintdom.SprintStatus("flying")
	_, err := svc.UpdateSprint(ctx, sp.ProjectID, sp.ID, sprintdom.UpdateSprintInput{
		Status: &bad,
	})
	if err != sprintdom.ErrSprintStatusInvalid {
		t.Errorf("expected ErrSprintStatusInvalid, got %v", err)
	}
}

// TestUpdateSprint_OmittedFieldsUnchanged guards against regressing to
// unconditionally overwriting StartDate/EndDate/Goal on every PATCH, even
// when the request omits them (nil outer pointer = absent, not "clear").
func TestUpdateSprint_OmittedFieldsUnchanged(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)
	projectID := uuid.New()

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	goal := "Ship the thing"
	sp, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Sprint 1",
		StartDate: &start,
		EndDate:   &end,
		Goal:      &goal,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Only Name is set; StartDate/EndDate/Goal are absent (nil outer pointer)
	// and must survive the update untouched.
	updated, err := svc.UpdateSprint(ctx, projectID, sp.ID, sprintdom.UpdateSprintInput{
		Name: "Renamed Sprint",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.Name != "Renamed Sprint" {
		t.Errorf("expected Name to update, got %q", updated.Name)
	}
	if updated.StartDate == nil || !updated.StartDate.Equal(start) {
		t.Errorf("expected StartDate to remain %v, got %v", start, updated.StartDate)
	}
	if updated.EndDate == nil || !updated.EndDate.Equal(end) {
		t.Errorf("expected EndDate to remain %v, got %v", end, updated.EndDate)
	}
	if updated.Goal == nil || *updated.Goal != goal {
		t.Errorf("expected Goal to remain %q, got %v", goal, updated.Goal)
	}
}

// TestUpdateSprint_ExplicitNullClearsGoal verifies the other half of the
// three-state contract: an explicit null (non-nil outer pointer, nil inner
// pointer) clears the field rather than being ignored.
func TestUpdateSprint_ExplicitNullClearsGoal(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)
	projectID := uuid.New()

	goal := "Ship the thing"
	sp, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Sprint 1",
		Goal:      &goal,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var clearedGoal *string
	updated, err := svc.UpdateSprint(ctx, projectID, sp.ID, sprintdom.UpdateSprintInput{
		Goal: &clearedGoal,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.Goal != nil {
		t.Errorf("expected Goal to be cleared, got %q", *updated.Goal)
	}
}

func TestDeleteSprint_OK(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)

	sp, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: uuid.New(),
		Name:      "To Delete",
	})
	if err := svc.DeleteSprint(ctx, sp.ProjectID, sp.ID, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err := svc.GetSprint(ctx, sp.ProjectID, sp.ID)
	if err != sprintdom.ErrSprintNotFound {
		t.Errorf("expected ErrSprintNotFound after delete, got %v", err)
	}
}

func TestDeleteSprint_NotFound(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)

	err := svc.DeleteSprint(ctx, uuid.New(), uuid.New(), nil)
	if err != sprintdom.ErrSprintNotFound {
		t.Errorf("expected ErrSprintNotFound, got %v", err)
	}
}

func TestGetSprint_OK(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)
	projectID := uuid.New()

	sp, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Sprint Alpha",
		Status:    sprintdom.SprintStatusPlanned,
	})
	if err != nil {
		t.Fatalf("unexpected error creating sprint: %v", err)
	}

	got, err := svc.GetSprint(ctx, sp.ProjectID, sp.ID)
	if err != nil {
		t.Fatalf("unexpected error getting sprint: %v", err)
	}
	if got.ID != sp.ID {
		t.Errorf("expected ID %v, got %v", sp.ID, got.ID)
	}
	if got.Name != "Sprint Alpha" {
		t.Errorf("expected Name=Sprint Alpha, got %q", got.Name)
	}
}

func TestGetSprint_NotFound(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)

	_, err := svc.GetSprint(ctx, uuid.New(), uuid.New())
	if err != sprintdom.ErrSprintNotFound {
		t.Errorf("expected ErrSprintNotFound, got %v", err)
	}
}

func TestListSprints_ReturnsProjectSprints(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)
	projectID := uuid.New()
	otherProjectID := uuid.New()

	// Create sprints in the target project
	for i := range 3 {
		_, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
			ProjectID: projectID,
			Name:      fmt.Sprintf("Sprint %d", i+1),
		})
		if err != nil {
			t.Fatalf("create sprint: %v", err)
		}
	}
	// Create a sprint in another project — should not appear
	_, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: otherProjectID,
		Name:      "Other Sprint",
	})
	if err != nil {
		t.Fatalf("create other sprint: %v", err)
	}

	sprints, _, total, err := svc.ListSprints(ctx, projectID, sprintdom.SprintFilter{}, nil, 30)
	if err != nil {
		t.Fatalf("list sprints: %v", err)
	}
	if len(sprints) != 3 || total != 3 {
		t.Errorf("expected 3 sprints for project, got %d (total %d)", len(sprints), total)
	}
}

// ---------------------------------------------------------------------------
// CompleteSprint tests
// ---------------------------------------------------------------------------

func TestCompleteSprint_MovesToBacklog(t *testing.T) {
	ctx := context.Background()
	taskRepo := newFakeTaskRepo()
	svc := sprintsvc.New(newFakeSprintRepo(), taskRepo, nil)
	projectID := uuid.New()

	sp, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Sprint Active",
		Status:    sprintdom.SprintStatusActive,
	})

	// Seed two tasks in the sprint.
	for range 2 {
		id := uuid.New()
		_ = taskRepo.CreateTask(ctx, &taskdom.Task{
			ID:        id,
			ProjectID: projectID,
			SprintID:  &sp.ID,
			Title:     "task",
		})
	}

	completed, err := svc.CompleteSprint(ctx, sp.ProjectID, sp.ID, sprintdom.CompleteSprintInput{
		MoveToSprintID: nil, // move to backlog
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if completed.Status != sprintdom.SprintStatusCompleted {
		t.Errorf("expected status completed, got %q", completed.Status)
	}

	// All tasks should now have no sprint (backlog).
	tasks, _, _ := taskRepo.ListTasks(ctx, projectID, taskdom.TaskFilter{}, 100, taskdom.TaskSort{})
	for _, task := range tasks {
		if task.SprintID != nil {
			t.Errorf("expected task %s to be in backlog, still has sprint %s", task.ID, *task.SprintID)
		}
	}
}

func TestCompleteSprint_MovesToOtherSprint(t *testing.T) {
	ctx := context.Background()
	taskRepo := newFakeTaskRepo()
	repo := newFakeSprintRepo()
	svc := sprintsvc.New(repo, taskRepo, nil)
	projectID := uuid.New()

	source, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Sprint Source",
		Status:    sprintdom.SprintStatusActive,
	})
	dest, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Sprint Dest",
		Status:    sprintdom.SprintStatusPlanned,
	})

	taskID := uuid.New()
	_ = taskRepo.CreateTask(ctx, &taskdom.Task{
		ID:        taskID,
		ProjectID: projectID,
		SprintID:  &source.ID,
		Title:     "incomplete task",
	})

	_, err := svc.CompleteSprint(ctx, source.ProjectID, source.ID, sprintdom.CompleteSprintInput{
		MoveToSprintID: &dest.ID,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	moved, _ := taskRepo.FindTaskByID(ctx, taskID)
	if moved.SprintID == nil || *moved.SprintID != dest.ID {
		t.Errorf("expected task to be in dest sprint %s, got %v", dest.ID, moved.SprintID)
	}
}

func TestCompleteSprint_SkipsDoneTasks(t *testing.T) {
	ctx := context.Background()
	taskRepo := newFakeTaskRepo()
	svc := sprintsvc.New(newFakeSprintRepo(), taskRepo, nil)
	projectID := uuid.New()

	sp, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Sprint With Done",
		Status:    sprintdom.SprintStatusActive,
	})

	// Create a done status and seed it into the fake task repo.
	doneStatusID := uuid.New()
	_ = taskRepo.CreateStatus(ctx, &taskdom.TaskStatus{
		ID:        doneStatusID,
		ProjectID: projectID,
		Name:      "Done",
		Category:  taskdom.StatusCategoryDone,
	})

	doneTaskID := uuid.New()
	_ = taskRepo.CreateTask(ctx, &taskdom.Task{
		ID:        doneTaskID,
		ProjectID: projectID,
		SprintID:  &sp.ID,
		StatusID:  &doneStatusID,
		Title:     "done task",
	})
	incompleteTaskID := uuid.New()
	_ = taskRepo.CreateTask(ctx, &taskdom.Task{
		ID:        incompleteTaskID,
		ProjectID: projectID,
		SprintID:  &sp.ID,
		Title:     "incomplete task",
	})

	_, err := svc.CompleteSprint(ctx, sp.ProjectID, sp.ID, sprintdom.CompleteSprintInput{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Done task stays in the sprint.
	done, _ := taskRepo.FindTaskByID(ctx, doneTaskID)
	if done.SprintID == nil || *done.SprintID != sp.ID {
		t.Errorf("expected done task to remain in sprint, got sprint=%v", done.SprintID)
	}

	// Incomplete task is moved to backlog.
	incomplete, _ := taskRepo.FindTaskByID(ctx, incompleteTaskID)
	if incomplete.SprintID != nil {
		t.Errorf("expected incomplete task to be in backlog, got sprint=%v", incomplete.SprintID)
	}
}

type recordedTaskActivity struct {
	mu      sync.Mutex
	entries []taskdom.RecordActivityInput
}

func (r *recordedTaskActivity) RecordActivity(ctx context.Context, in taskdom.RecordActivityInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, in)
	return nil
}

// Completing a sprint changes the sprint of its open tasks, so each of them
// gets the history entry that changing the sprint by hand gives it. That entry
// is also what starts "sprint changed" automations.
func TestCompleteSprint_RecordsTheMoveInEachTask(t *testing.T) {
	ctx := context.Background()
	projectID, actor := uuid.New(), uuid.New()

	for name, toSprint := range map[string]bool{"to the backlog": false, "to another sprint": true} {
		t.Run(name, func(t *testing.T) {
			taskRepo, activity := newFakeTaskRepo(), &recordedTaskActivity{}
			svc := sprintsvc.New(newFakeSprintRepo(), taskRepo, nil).WithTaskActivity(activity, func(t *taskdom.Task) any { return *t })
			source, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{ProjectID: projectID, Name: "Source", Status: sprintdom.SprintStatusActive})
			next, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{ProjectID: projectID, Name: "Next"})
			done := uuid.New()
			_ = taskRepo.CreateStatus(ctx, &taskdom.TaskStatus{ID: done, ProjectID: projectID, Category: taskdom.StatusCategoryDone})
			open1, open2 := uuid.New(), uuid.New()
			for _, task := range []*taskdom.Task{
				{ID: open1, SprintID: &source.ID},
				{ID: open2, SprintID: &source.ID},
				{ID: uuid.New(), SprintID: &source.ID, StatusID: &done},
				{ID: uuid.New(), SprintID: &next.ID},
				{ID: uuid.New()},
			} {
				task.ProjectID = projectID
				_ = taskRepo.CreateTask(ctx, task)
			}

			in := sprintdom.CompleteSprintInput{ActorID: &actor}
			want := taskdom.FieldChange{Field: "sprint", Old: source.ID.String(), New: ""}
			if toSprint {
				in.MoveToSprintID, want.New = &next.ID, next.ID.String()
			}
			if _, err := svc.CompleteSprint(ctx, projectID, source.ID, in); err != nil {
				t.Fatal(err)
			}

			got := map[uuid.UUID]int{}
			for _, e := range activity.entries {
				got[e.TaskID]++
				if e.ActivityType != taskdom.ActivityTypeTaskUpdated || e.ProjectID != projectID || e.ActorID == nil || *e.ActorID != actor {
					t.Errorf("entry %+v, want a task.updated by %s in the project", e, actor)
				}
				if after, ok := e.Snapshot.(taskdom.Task); !ok || after.ID != e.TaskID || !reflect.DeepEqual(after.SprintID, in.MoveToSprintID) {
					t.Errorf("snapshot %+v, want task %s after the move", e.Snapshot, e.TaskID)
				}
				var content struct {
					Changes []taskdom.FieldChange `json:"changes"`
				}
				if err := json.Unmarshal(e.Content, &content); err != nil || len(content.Changes) != 1 || content.Changes[0] != want {
					t.Errorf("content %s (%v), want one change %+v", e.Content, err, want)
				}
			}
			if len(got) != 2 || got[open1] != 1 || got[open2] != 1 {
				t.Errorf("entries per task = %v, want one for each open task of the sprint", got)
			}

			// Completing it again is refused and moves nothing.
			if _, err := svc.CompleteSprint(ctx, projectID, source.ID, in); !errors.Is(err, sprintdom.ErrSprintAlreadyComplete) {
				t.Errorf("second complete: %v", err)
			}
			if len(activity.entries) != 2 {
				t.Errorf("%d entries after a refused second complete, want 2", len(activity.entries))
			}
		})
	}
}

func TestCompleteSprint_KeepsTheOriginOfAnAutomation(t *testing.T) {
	ctx := context.Background()
	projectID := uuid.New()
	taskRepo, activity := newFakeTaskRepo(), &recordedTaskActivity{}
	svc := sprintsvc.New(newFakeSprintRepo(), taskRepo, nil).WithTaskActivity(activity, func(t *taskdom.Task) any { return *t })
	sp, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{ProjectID: projectID, Name: "Source", Status: sprintdom.SprintStatusActive})
	_ = taskRepo.CreateTask(ctx, &taskdom.Task{ID: uuid.New(), ProjectID: projectID, SprintID: &sp.ID})

	if _, err := svc.CompleteSprint(ctx, projectID, sp.ID, sprintdom.CompleteSprintInput{Origin: taskdom.OriginAutomation}); err != nil {
		t.Fatal(err)
	}
	if len(activity.entries) != 1 || activity.entries[0].Origin != taskdom.OriginAutomation || activity.entries[0].ActorID != nil {
		t.Fatalf("entries = %+v, want one with the automation's origin and no actor", activity.entries)
	}
}

// Deleting a sprint takes its tasks out of it, finished ones as well, so each
// gets that history entry. The entry names the sprint: its id leads nowhere now.
func TestDeleteSprint_RecordsItInEachTask(t *testing.T) {
	projectID, actor := uuid.New(), uuid.New()
	repo, activity := newFakeSprintRepo(), &recordedTaskActivity{}
	svc := sprintsvc.New(repo, newFakeTaskRepo(), nil).WithTaskActivity(activity, func(t *taskdom.Task) any { return *t })
	sp, _ := svc.CreateSprint(context.Background(), sprintdom.CreateSprintInput{ProjectID: projectID, Name: "Sprint 7"})
	first, second := &taskdom.Task{ID: uuid.New(), ProjectID: projectID}, &taskdom.Task{ID: uuid.New(), ProjectID: projectID}
	repo.tasksOfDeleted = []*taskdom.Task{first, second}

	repo.deleteErr = errors.New("no")
	if err := svc.DeleteSprint(context.Background(), projectID, sp.ID, &actor); !errors.Is(err, repo.deleteErr) {
		t.Fatalf("err = %v, want the repository's", err)
	}
	if len(activity.entries) != 0 {
		t.Fatalf("recorded %+v for a sprint that is still there", activity.entries)
	}

	// The sprint is gone, so it is recorded even if the caller hangs up now.
	ctx, hangUp := context.WithCancel(context.Background())
	repo.deleteErr, repo.onDelete = nil, hangUp
	if err := svc.DeleteSprint(ctx, projectID, sp.ID, &actor); err != nil {
		t.Fatal(err)
	}
	content, _ := json.Marshal(map[string]any{"changes": []map[string]string{{"field": "sprint", "old": sp.ID.String(), "new": "", "old_name": "Sprint 7"}}})
	want := []taskdom.RecordActivityInput{}
	for _, task := range []*taskdom.Task{first, second} {
		want = append(want, taskdom.RecordActivityInput{
			TaskID: task.ID, ProjectID: projectID, ActorID: &actor,
			ActivityType: taskdom.ActivityTypeTaskUpdated, Snapshot: *task,
		})
	}
	for i := range activity.entries {
		if !jsonEqual(t, activity.entries[i].Content, content) {
			t.Errorf("content = %s, want %s", activity.entries[i].Content, content)
		}
		activity.entries[i].Content = nil
	}
	if !reflect.DeepEqual(activity.entries, want) {
		t.Errorf("recorded %+v, want %+v", activity.entries, want)
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := errors.Join(json.Unmarshal(a, &x), json.Unmarshal(b, &y)); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(x, y)
}

func TestCompleteSprint_AlreadyCompleted(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)
	projectID := uuid.New()

	sp, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Already Done",
		Status:    sprintdom.SprintStatusCompleted,
	})

	_, err := svc.CompleteSprint(ctx, sp.ProjectID, sp.ID, sprintdom.CompleteSprintInput{})
	if err != sprintdom.ErrSprintAlreadyComplete {
		t.Errorf("expected ErrSprintAlreadyComplete, got %v", err)
	}
}

func TestCompleteSprint_NotFound(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)

	_, err := svc.CompleteSprint(ctx, uuid.New(), uuid.New(), sprintdom.CompleteSprintInput{})
	if err != sprintdom.ErrSprintNotFound {
		t.Errorf("expected ErrSprintNotFound, got %v", err)
	}
}

// TestCompleteSprint_MoveToSprintWrongProject_ReturnsNotFound guards against
// a caller-supplied move_to_sprint_id belonging to a different project than
// the sprint being completed (same bug class as GHSA-xwmv-9c7h-g947): the
// source sprint's own project ownership is verified, but the destination
// sprint id must be independently verified too, or a project A member could
// point their own sprint completion at project B's sprint id.
func TestCompleteSprint_MoveToSprintWrongProject_ReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	repo := newFakeSprintRepo()
	svc := sprintsvc.New(repo, newFakeTaskRepo(), nil)

	source, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: uuid.New(),
		Name:      "Source",
		Status:    sprintdom.SprintStatusActive,
	})
	foreignDest, _ := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: uuid.New(), // different project than source
		Name:      "Foreign Dest",
		Status:    sprintdom.SprintStatusPlanned,
	})

	_, err := svc.CompleteSprint(ctx, source.ProjectID, source.ID, sprintdom.CompleteSprintInput{
		MoveToSprintID: &foreignDest.ID,
	})
	if err != sprintdom.ErrSprintNotFound {
		t.Fatalf("expected ErrSprintNotFound for cross-project move_to_sprint_id, got %v", err)
	}

	updated, _ := svc.GetSprint(ctx, source.ProjectID, source.ID)
	if updated.Status == sprintdom.SprintStatusCompleted {
		t.Error("source sprint must not be completed when the destination sprint check fails")
	}
}

func TestCompleteSprint_MoveToSelf_Rejected(t *testing.T) {
	ctx := context.Background()
	repo := newFakeSprintRepo()
	taskRepo := newFakeTaskRepo()
	svc := sprintsvc.New(repo, taskRepo, nil)

	source, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: uuid.New(),
		Name:      "Active Sprint",
		Status:    sprintdom.SprintStatusActive,
	})
	if err != nil {
		t.Fatalf("create source sprint: %v", err)
	}

	_, err = svc.CompleteSprint(ctx, source.ProjectID, source.ID, sprintdom.CompleteSprintInput{
		MoveToSprintID: &source.ID,
	})
	if !errors.Is(err, sprintdom.ErrSprintStatusInvalid) {
		t.Fatalf("expected ErrSprintStatusInvalid when moving tasks to self, got %v", err)
	}

	updated, _ := svc.GetSprint(ctx, source.ProjectID, source.ID)
	if updated.Status != sprintdom.SprintStatusActive {
		t.Errorf("expected source sprint to remain active, got %q", updated.Status)
	}
	if taskRepo.bulkMoveCalls != 0 {
		t.Errorf("expected BulkMoveSprintTasks not to be called, got %d calls", taskRepo.bulkMoveCalls)
	}
}

func TestCompleteSprint_MoveToCompletedSprint_Rejected(t *testing.T) {
	ctx := context.Background()
	repo := newFakeSprintRepo()
	taskRepo := newFakeTaskRepo()
	svc := sprintsvc.New(repo, taskRepo, nil)
	projectID := uuid.New()

	source, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Active Sprint",
		Status:    sprintdom.SprintStatusActive,
	})
	if err != nil {
		t.Fatalf("create source sprint: %v", err)
	}
	completedDest, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: projectID,
		Name:      "Previous Sprint",
		Status:    sprintdom.SprintStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create completed destination sprint: %v", err)
	}

	_, err = svc.CompleteSprint(ctx, projectID, source.ID, sprintdom.CompleteSprintInput{
		MoveToSprintID: &completedDest.ID,
	})
	if !errors.Is(err, sprintdom.ErrSprintAlreadyComplete) {
		t.Fatalf("expected ErrSprintAlreadyComplete when moving tasks to completed sprint, got %v", err)
	}

	updated, _ := svc.GetSprint(ctx, projectID, source.ID)
	if updated.Status != sprintdom.SprintStatusActive {
		t.Errorf("expected source sprint to remain active, got %q", updated.Status)
	}
	if taskRepo.bulkMoveCalls != 0 {
		t.Errorf("expected BulkMoveSprintTasks not to be called, got %d calls", taskRepo.bulkMoveCalls)
	}
}

func (r *fakeTaskRepo) ListTaskView(_ context.Context, _ uuid.UUID, _ taskdom.ViewQuery) ([]taskdom.ViewCell, error) {
	return nil, nil
}

func (r *fakeTaskRepo) ListGroupColumns(_ context.Context, _ uuid.UUID, _ taskdom.TaskFilter, _, _ string) ([]taskdom.GroupColumn, error) {
	return nil, nil
}

func TestCreateSprint_EndBeforeStart(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	_, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: uuid.New(), Name: "Reversed", StartDate: &start, EndDate: &end,
	})
	if !errors.Is(err, sprintdom.ErrSprintDateRangeInvalid) {
		t.Fatalf("expected ErrSprintDateRangeInvalid, got %v", err)
	}

	// A one-day sprint ends on the day it starts.
	if _, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: uuid.New(), Name: "One day", StartDate: &start, EndDate: &start,
	}); err != nil {
		t.Fatalf("same start and end rejected: %v", err)
	}
}

func TestUpdateSprint_EndBeforeStoredStart(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.New(newFakeSprintRepo(), newFakeTaskRepo(), nil)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	sp, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{
		ProjectID: uuid.New(), Name: "S", StartDate: &start, EndDate: &end,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Only end_date is sent; it is checked against the stored start date.
	early := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	earlyPtr := &early
	if _, err := svc.UpdateSprint(ctx, sp.ProjectID, sp.ID, sprintdom.UpdateSprintInput{EndDate: &earlyPtr}); !errors.Is(err, sprintdom.ErrSprintDateRangeInvalid) {
		t.Fatalf("end before stored start: expected ErrSprintDateRangeInvalid, got %v", err)
	}

	late := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	latePtr := &late
	if _, err := svc.UpdateSprint(ctx, sp.ProjectID, sp.ID, sprintdom.UpdateSprintInput{StartDate: &latePtr}); !errors.Is(err, sprintdom.ErrSprintDateRangeInvalid) {
		t.Fatalf("start after stored end: expected ErrSprintDateRangeInvalid, got %v", err)
	}
}

func TestUpdateSprint_RenameKeepsWorkingOnAReversedSprint(t *testing.T) {
	ctx := context.Background()
	repo := newFakeSprintRepo()
	svc := sprintsvc.New(repo, newFakeTaskRepo(), nil)
	sp, err := svc.CreateSprint(ctx, sprintdom.CreateSprintInput{ProjectID: uuid.New(), Name: "Old"})
	if err != nil {
		t.Fatal(err)
	}
	// A sprint saved before the check existed may already end before it starts.
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	repo.sprints[sp.ID].StartDate, repo.sprints[sp.ID].EndDate = &start, &end

	updated, err := svc.UpdateSprint(ctx, sp.ProjectID, sp.ID, sprintdom.UpdateSprintInput{Name: "Renamed"})
	if err != nil || updated.Name != "Renamed" {
		t.Fatalf("a rename that leaves the dates alone must apply: %v %v", updated, err)
	}
}

func (r *fakeTaskRepo) DeleteTasks(ctx context.Context, projectID uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	var deleted []uuid.UUID
	for _, id := range ids {
		if t, err := r.FindTaskByID(ctx, id); err != nil || t.ProjectID != projectID {
			continue
		}
		if err := r.DeleteTask(ctx, id); err != nil {
			return nil, err
		}
		deleted = append(deleted, id)
	}
	return deleted, nil
}

func (r *fakeTaskRepo) UpdateTasksAtomic(ctx context.Context, ids []uuid.UUID, decide func(current *taskdom.Task) (*taskdom.Task, error)) (map[uuid.UUID]error, error) {
	failed := map[uuid.UUID]error{}
	for _, id := range ids {
		if _, err := r.UpdateTaskAtomic(ctx, id, decide); err != nil {
			failed[id] = err
		}
	}
	return failed, nil
}

func (r *fakeTaskRepo) FindTaskProjectIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	out := map[uuid.UUID]uuid.UUID{}
	for _, id := range ids {
		if t, err := r.FindTaskByID(ctx, id); err == nil {
			out[id] = t.ProjectID
		}
	}
	return out, nil
}

func (r *fakeTaskRepo) ListOpenBlockerNumbersByTask(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]int64, error) {
	out := map[uuid.UUID][]int64{}
	for _, id := range ids {
		numbers, err := r.ListOpenBlockerNumbers(ctx, id)
		if err != nil {
			return nil, err
		}
		out[id] = numbers
	}
	return out, nil
}

func (r *fakeTaskRepo) ListOpenBlockerNumbers(context.Context, uuid.UUID) ([]int64, error) {
	return nil, nil
}
