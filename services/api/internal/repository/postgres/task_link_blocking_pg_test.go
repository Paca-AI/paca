package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// blockingPGFx is a project with a todo and a done status, for blocks-link tests.
type blockingPGFx struct {
	t          *testing.T
	repo       *TaskLinkRepository
	fx         *iamFx
	project    uuid.UUID
	todo, done uuid.UUID
	next       int64
}

func newBlockingPGFx(t *testing.T) *blockingPGFx {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	p := fx.project()
	todo, done := uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO task_statuses (id, project_id, name, category) VALUES ($1,$3,'To Do','todo'), ($2,$3,'Done','done')`, todo, done, p)
	return &blockingPGFx{t: t, repo: NewTaskLinkRepository(db), fx: fx, project: p, todo: todo, done: done}
}

func (f *blockingPGFx) task(status uuid.UUID) (uuid.UUID, int64) {
	f.next++
	id := uuid.New()
	pgExec(f.t, f.fx.db, `INSERT INTO tasks (id, project_id, task_number, status_id, title) VALUES ($1,$2,$3,$4,'t')`, id, f.project, f.next, status)
	return id, f.next
}

func (f *blockingPGFx) block(source, target uuid.UUID) error {
	created, err := f.repo.CreateTaskLinkIfNotExists(context.Background(), &taskdom.TaskLink{
		ID: uuid.New(), SourceTaskID: source, TargetTaskID: target, LinkType: taskdom.LinkTypeBlocks, CreatedAt: time.Now(),
	})
	if err == nil && !created {
		f.t.Fatalf("link %s -> %s unexpectedly reported as duplicate", source, target)
	}
	return err
}

func TestBlocksLink_RefusesDirectAndLongCycles(t *testing.T) {
	f := newBlockingPGFx(t)
	a, _ := f.task(f.todo)
	b, _ := f.task(f.todo)
	c, _ := f.task(f.todo)

	if err := f.block(a, b); err != nil {
		t.Fatal(err)
	}
	if err := f.block(b, a); !errors.Is(err, taskdom.ErrTaskLinkCycle) {
		t.Fatalf("B blocks A after A blocks B: expected ErrTaskLinkCycle, got %v", err)
	}
	if err := f.block(b, c); err != nil {
		t.Fatal(err)
	}
	if err := f.block(c, a); !errors.Is(err, taskdom.ErrTaskLinkCycle) {
		t.Fatalf("C blocks A closes A->B->C->A: expected ErrTaskLinkCycle, got %v", err)
	}
	// A diamond is fine: A blocks C as well as A blocks B blocks C.
	if err := f.block(a, c); err != nil {
		t.Fatalf("diamond is not a cycle: %v", err)
	}
	// relates_to never takes part in cycle detection.
	created, err := f.repo.CreateTaskLinkIfNotExists(context.Background(), &taskdom.TaskLink{
		ID: uuid.New(), SourceTaskID: c, TargetTaskID: a, LinkType: taskdom.LinkTypeRelatesTo, CreatedAt: time.Now(),
	})
	if err != nil || !created {
		t.Fatalf("relates_to C->A: created=%v err=%v", created, err)
	}
}

func TestBlocksLink_DeletedTaskBreaksThePath(t *testing.T) {
	f := newBlockingPGFx(t)
	a, _ := f.task(f.todo)
	b, _ := f.task(f.todo)
	c, _ := f.task(f.todo)
	if err := f.block(a, b); err != nil {
		t.Fatal(err)
	}
	if err := f.block(b, c); err != nil {
		t.Fatal(err)
	}
	pgExec(t, f.fx.db, `UPDATE tasks SET deleted_at = now() WHERE id = $1`, b)
	if err := f.block(c, a); err != nil {
		t.Fatalf("path through a deleted task must not count: %v", err)
	}
}

func TestListOpenBlockerNumbers(t *testing.T) {
	f := newBlockingPGFx(t)
	ctx := context.Background()
	target, _ := f.task(f.todo)
	openA, numA := f.task(f.todo)
	closed, _ := f.task(f.done)
	gone, _ := f.task(f.todo)
	openB, numB := f.task(f.todo)
	for _, s := range []uuid.UUID{openA, closed, gone, openB} {
		if err := f.block(s, target); err != nil {
			t.Fatal(err)
		}
	}
	pgExec(t, f.fx.db, `UPDATE tasks SET deleted_at = now() WHERE id = $1`, gone)

	got, err := f.repo.ListOpenBlockerNumbers(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != numA || got[1] != numB {
		t.Fatalf("expected open blockers [%d %d], got %v", numA, numB, got)
	}
	none, err := f.repo.ListOpenBlockerNumbers(ctx, openA)
	if err != nil || len(none) != 0 {
		t.Fatalf("task with no blockers: got %v, %v", none, err)
	}
}

func TestProjectEnforcesBlockingLinks(t *testing.T) {
	f := newBlockingPGFx(t)
	ctx := context.Background()
	check := func(settings string, want bool) {
		t.Helper()
		pgExec(t, f.fx.db, `UPDATE projects SET settings = $1::jsonb WHERE id = $2`, settings, f.project)
		got, err := f.repo.ProjectEnforcesBlockingLinks(ctx, f.project)
		if err != nil || got != want {
			t.Fatalf("settings %s: got %v, %v; want %v", settings, got, err, want)
		}
	}
	check(`{}`, false)
	check(`{"enforce_blocking_links": false}`, false)
	check(`{"enforce_blocking_links": "true"}`, false)
	check(`{"enforce_blocking_links": true}`, true)

	missing, err := f.repo.ProjectEnforcesBlockingLinks(ctx, uuid.New())
	if err != nil || missing {
		t.Fatalf("unknown project: got %v, %v", missing, err)
	}
}
