package tasksvc_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	taskdom "github.com/Paca-AI/api/internal/domain/task"
	tasksvc "github.com/Paca-AI/api/internal/service/task"
)

// blockingFx is a project with one todo and one done status and a single task.
type blockingFx struct {
	repo       *fakeTaskRepo
	svc        *tasksvc.Service
	project    uuid.UUID
	todo, done uuid.UUID
	task       *taskdom.Task
}

func newBlockingFx(t *testing.T) *blockingFx {
	t.Helper()
	ctx := context.Background()
	repo := newFakeTaskRepo()
	repo.enforceBlocking = map[uuid.UUID]bool{}
	repo.openBlockers = map[uuid.UUID][]int64{}
	svc := tasksvc.New(repo)
	project := uuid.New()
	todo, err := svc.CreateTaskStatus(ctx, taskdom.CreateTaskStatusInput{ProjectID: project, Name: "Todo", Category: taskdom.StatusCategoryTodo})
	if err != nil {
		t.Fatal(err)
	}
	done, err := svc.CreateTaskStatus(ctx, taskdom.CreateTaskStatusInput{ProjectID: project, Name: "Done", Category: taskdom.StatusCategoryDone})
	if err != nil {
		t.Fatal(err)
	}
	task, err := svc.CreateTask(ctx, taskdom.CreateTaskInput{ProjectID: project, Title: "Ship", StatusID: &todo.ID})
	if err != nil {
		t.Fatal(err)
	}
	return &blockingFx{repo: repo, svc: svc, project: project, todo: todo.ID, done: done.ID, task: task}
}

func (f *blockingFx) moveTo(status uuid.UUID) error {
	ptr := &status
	_, err := f.svc.UpdateTask(context.Background(), f.project, f.task.ID, taskdom.UpdateTaskInput{StatusID: &ptr})
	return err
}

func TestBlockingLinks_NotEnforcedByDefault(t *testing.T) {
	f := newBlockingFx(t)
	f.repo.openBlockers[f.task.ID] = []int64{7}
	if err := f.moveTo(f.done); err != nil {
		t.Fatalf("without the project setting a blocked task must still complete, got %v", err)
	}
}

func TestBlockingLinks_EnforcedRefusesDoneWithOpenBlockers(t *testing.T) {
	f := newBlockingFx(t)
	f.repo.enforceBlocking[f.project] = true
	f.repo.openBlockers[f.task.ID] = []int64{7, 9}

	err := f.moveTo(f.done)
	if !errors.Is(err, taskdom.ErrTaskBlockedByOpenTasks) {
		t.Fatalf("expected ErrTaskBlockedByOpenTasks, got %v", err)
	}
	var blocked *taskdom.BlockedByOpenTasksError
	if !errors.As(err, &blocked) || len(blocked.TaskNumbers) != 2 || blocked.TaskNumbers[0] != 7 {
		t.Fatalf("expected blocker numbers [7 9], got %+v", blocked)
	}
	got, _ := f.repo.FindTaskByID(context.Background(), f.task.ID)
	if got.StatusID == nil || *got.StatusID != f.todo {
		t.Fatalf("refused update must leave the status unchanged")
	}
}

func TestBlockingLinks_EnforcedAllowsDoneWhenBlockersClosed(t *testing.T) {
	f := newBlockingFx(t)
	f.repo.enforceBlocking[f.project] = true
	if err := f.moveTo(f.done); err != nil {
		t.Fatalf("no open blockers: expected success, got %v", err)
	}
}

func TestBlockingLinks_NonDoneMovesNeverChecked(t *testing.T) {
	f := newBlockingFx(t)
	f.repo.enforceBlocking[f.project] = true
	f.repo.openBlockers[f.task.ID] = []int64{7}
	if err := f.moveTo(f.todo); err != nil {
		t.Fatalf("same-status or non-done moves must pass, got %v", err)
	}
}
