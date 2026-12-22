package postgres

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	initiativedom "github.com/Paca-AI/api/internal/domain/initiative"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/migrations"
)

type initFx struct {
	*iamFx
	repo   *InitiativeRepository
	number int
}

func newInitFx(t *testing.T) *initFx {
	t.Helper()
	db := newIAMPGTestDB(t)
	return &initFx{iamFx: newIAMFx(t, db), repo: NewInitiativeRepository(db)}
}

func (f *initFx) status(project uuid.UUID, category string) uuid.UUID {
	id := uuid.New()
	f.number++
	pgExec(f.t, f.db, `INSERT INTO task_statuses (id, project_id, name, position, category) VALUES ($1, $2, $3, $4, $5)`,
		id, project, category+id.String()[:4], f.number, category)
	return id
}

func (f *initFx) task(project uuid.UUID, parent, status *uuid.UUID) uuid.UUID {
	id := uuid.New()
	f.number++
	pgExec(f.t, f.db, `INSERT INTO tasks (id, project_id, task_number, title, parent_task_id, status_id) VALUES ($1, $2, $3, 'T', $4, $5)`,
		id, project, f.number, parent, status)
	return id
}

func (f *initFx) initiative(title string, at time.Time) uuid.UUID {
	in := &initiativedom.Initiative{ID: uuid.New(), Title: title, Status: initiativedom.StatusActive, CreatedAt: at, UpdatedAt: at}
	if err := f.repo.Create(f.t.Context(), in); err != nil {
		f.t.Fatal(err)
	}
	return in.ID
}

func (f *initFx) link(initiative, project, task uuid.UUID) {
	if err := f.repo.AddTask(f.t.Context(), initiative, project, task, nil); err != nil {
		f.t.Fatal(err)
	}
}

func (f *initFx) work(ctx context.Context, id uuid.UUID) initiativedom.Work {
	got, err := f.repo.Work(ctx, []uuid.UUID{id})
	if err != nil {
		f.t.Fatal(err)
	}
	return got[id]
}

func taskScopes(scopes map[uuid.UUID]*iam.Node) context.Context {
	m := map[string]*iam.Node{}
	for id, n := range scopes {
		m[id.String()] = n
	}
	return iam.WithProjectScopes(context.Background(), "task", m)
}

func TestInitiativeListForTask_PG(t *testing.T) {
	f := newInitFx(t)
	project, other := f.project(), f.project()
	epic := f.task(project, nil, nil)
	parent := f.task(project, &epic, nil)
	task := f.task(project, &parent, nil)
	ctx := taskScopes(map[uuid.UUID]*iam.Node{project: iam.True()})
	direct := f.initiative("Beta", time.Now())
	inherited := f.initiative("Alpha", time.Now())
	check := func(ctx context.Context, want ...initiativedom.TaskInitiative) {
		t.Helper()
		got, err := f.repo.ListForTask(ctx, project, task)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("list for task: got %+v, %v; want %+v", got, err, want)
		}
	}
	check(ctx)
	f.link(inherited, project, epic)
	f.link(direct, project, parent)
	f.link(direct, project, task)
	beta := initiativedom.TaskInitiative{ID: direct, Title: "Beta"}
	alpha := initiativedom.TaskInitiative{ID: inherited, Title: "Alpha", Inherited: true}
	check(ctx, beta, alpha)

	deny := func(id uuid.UUID) *iam.Node {
		return iam.Not(&iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: []string{id.String()}})
	}
	check(iam.WithScope(ctx, "initiative", deny(direct)), alpha)
	check(iam.WithScope(ctx, "initiative", iam.False()))
	check(taskScopes(map[uuid.UUID]*iam.Node{project: deny(parent)}), beta)
	if _, err := f.repo.ListForTask(taskScopes(nil), project, task); !errors.Is(err, taskdom.ErrTaskNotFound) {
		t.Fatalf("no readable tasks: %v", err)
	}
	if _, err := f.repo.ListForTask(t.Context(), other, task); !errors.Is(err, taskdom.ErrTaskNotFound) {
		t.Fatalf("wrong project: %v", err)
	}

	// A parent cycle must terminate without duplicating either link.
	pgExec(t, f.db, "UPDATE tasks SET parent_task_id = $1 WHERE id = $2", task, epic)
	check(ctx, beta, alpha)
	if err := f.repo.RemoveTask(ctx, direct, task); err != nil {
		t.Fatal(err)
	}
	beta.Inherited = true
	check(ctx, alpha, beta)
	pgExec(t, f.db, "UPDATE tasks SET deleted_at = now() WHERE id = $1", parent)
	check(ctx)

	foreign := f.task(other, nil, nil)
	f.link(direct, other, foreign)
	pgExec(t, f.db, "UPDATE tasks SET parent_task_id = $1 WHERE id = $2", foreign, task)
	check(t.Context())
	f.link(direct, project, task)
	if err := f.repo.Delete(ctx, direct); err != nil {
		t.Fatal(err)
	}
	check(ctx)
	pgExec(t, f.db, "UPDATE projects SET deleted_at = now() WHERE id = $1", project)
	if _, err := f.repo.ListForTask(ctx, project, task); !errors.Is(err, taskdom.ErrTaskNotFound) {
		t.Fatalf("deleted project: %v", err)
	}
	pgExec(t, f.db, "UPDATE tasks SET deleted_at = now() WHERE id = $1", foreign)
	if _, err := f.repo.ListForTask(t.Context(), other, foreign); !errors.Is(err, taskdom.ErrTaskNotFound) {
		t.Fatalf("deleted task: %v", err)
	}
}

func TestInitiativeWork_PG(t *testing.T) {
	f := newInitFx(t)
	p1, p2 := f.project(), f.project()
	done1, todo1, done2 := f.status(p1, "done"), f.status(p1, "todo"), f.status(p2, "done")

	// p1: an epic with a done and an open story, both linked levels; p2: one done task.
	epic := f.task(p1, nil, &todo1)
	story := f.task(p1, &epic, &done1)
	open := f.task(p1, &epic, &todo1)
	other := f.task(p2, nil, &done2)

	id := f.initiative("I", time.Now())
	f.link(id, p1, epic)
	f.link(id, p1, story) // counted once
	f.link(id, p1, story) // idempotent
	f.link(id, p2, other)

	both := taskScopes(map[uuid.UUID]*iam.Node{p1: iam.True(), p2: iam.True()})
	w := f.work(both, id)
	if w.Total != 3 || w.Done != 2 || w.Partial || len(w.Projects) != 2 {
		t.Fatalf("all access: %+v", w)
	}

	// One of two projects: the other is not named and nothing about it is counted.
	w = f.work(taskScopes(map[uuid.UUID]*iam.Node{p1: iam.True(), p2: iam.False()}), id)
	if w.Total != 2 || w.Done != 1 || !w.Partial || len(w.Projects) != 1 || w.Projects[0].ProjectID != p1 {
		t.Fatalf("one project: %+v", w)
	}

	// No scopes attached at all for a project means it is not readable.
	w = f.work(taskScopes(nil), id)
	if w.Total != 0 || !w.Partial || len(w.Projects) != 0 {
		t.Fatalf("no access: %+v", w)
	}

	// A conditional scope: only done tasks of p1 are readable.
	u := f.user(false)
	f.attach(f.role(`{"version":"2026-10-01","statements":[{"effect":"Allow","actions":["tasks:read"],
		"resources":["project/`+p1.String()+`/*"],
		"conditions":{"StringEquals":{"task.status_category":"done"}}}]}`), u, nil)
	scopes, err := NewIAMAuthorizer(f.db).ListScopes(t.Context(), iam.Principal{ID: u.String(), Type: "user"},
		"tasks:read", []string{p1.String(), p2.String()}, "task")
	if err != nil {
		t.Fatal(err)
	}
	ctx := iam.WithProjectScopes(context.Background(), "task", scopes)
	w = f.work(ctx, id)
	if w.Total != 1 || w.Done != 1 || !w.Partial {
		t.Fatalf("conditional: %+v", w)
	}
	// The epic is hidden while a story under it is not.
	items, _, err := f.repo.ListTasks(ctx, id, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Task.ID != story || items[0].Total != 1 || items[0].Done != 1 {
		t.Fatalf("conditional list: %d items", len(items))
	}

	// Full access lists the direct links, paged, each with its own progress.
	items, more, err := f.repo.ListTasks(both, id, nil, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !more || len(items) != 2 || items[0].Task.ID != epic || items[0].Total != 2 || items[0].Done != 1 || items[0].Task.SubtaskCount != 2 {
		t.Fatalf("page 1: more=%v %+v", more, items)
	}
	rest, more, err := f.repo.ListTasks(both, id, &initiativedom.Cursor{At: items[1].LinkedAt, ID: items[1].Task.ID}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if more || len(rest) != 1 || rest[0].Task.ID != other {
		t.Fatalf("page 2: more=%v %+v", more, rest)
	}

	// Soft-deleted tasks and projects drop out, and come back with a restore.
	pgExec(t, f.db, `UPDATE tasks SET deleted_at = NOW() WHERE id = $1`, open)
	if w = f.work(both, id); w.Total != 2 || w.Done != 2 {
		t.Fatalf("deleted task: %+v", w)
	}
	pgExec(t, f.db, `UPDATE projects SET deleted_at = NOW() WHERE id = $1`, p2)
	if w = f.work(both, id); w.Total != 1 || len(w.Projects) != 1 || w.Partial {
		t.Fatalf("deleted project: %+v", w)
	}
	pgExec(t, f.db, `UPDATE projects SET deleted_at = NULL WHERE id = $1`, p2)

	// A parent cycle ends.
	pgExec(t, f.db, `UPDATE tasks SET parent_task_id = $1 WHERE id = $2`, story, epic)
	f.work(both, id)

	// Removing a project removes the links to its tasks.
	if err := f.repo.RemoveProject(t.Context(), id, p1); err != nil {
		t.Fatal(err)
	}
	if w = f.work(both, id); w.Total != 1 || len(w.Projects) != 1 {
		t.Fatalf("after removing p1: %+v", w)
	}
	var links int
	if err := f.db.Get(&links, `SELECT COUNT(*) FROM initiative_tasks WHERE initiative_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if links != 1 {
		t.Fatalf("links left = %d", links)
	}
}

// A subtask the caller may not read is not counted under a visible parent, and
// a legacy parent link into another project is not followed.
func TestInitiativeSubtaskScope_PG(t *testing.T) {
	f := newInitFx(t)
	p1, p2 := f.project(), f.project()
	done, todo, done2 := f.status(p1, "done"), f.status(p1, "todo"), f.status(p2, "done")
	epic := f.task(p1, nil, &todo)
	f.task(p1, &epic, &done)
	open := f.task(p1, &epic, &todo)
	// Legacy data: a subtask whose parent is in another project.
	f.task(p2, &open, &done2)

	id := f.initiative("I", time.Now())
	f.link(id, p1, epic)
	both := taskScopes(map[uuid.UUID]*iam.Node{p1: iam.True(), p2: iam.True()})
	if w := f.work(both, id); w.Total != 2 || w.Done != 1 || w.Partial {
		t.Fatalf("cross-project child: %+v", w)
	}
	items, _, err := f.repo.ListTasks(both, id, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Total != 2 || items[0].Done != 1 ||
		items[0].Task.SubtaskCount != 2 || items[0].Task.SubtaskDoneCount != 1 {
		t.Fatalf("full access: %+v", items[0])
	}

	u := f.user(false)
	f.attach(f.role(`{"version":"2026-10-01","statements":[{"effect":"Allow","actions":["tasks:read"],
		"resources":["project/`+p1.String()+`/*"],
		"conditions":{"StringEquals":{"task.status_category":"todo"}}}]}`), u, nil)
	scopes, err := NewIAMAuthorizer(f.db).ListScopes(t.Context(), iam.Principal{ID: u.String(), Type: "user"},
		"tasks:read", []string{p1.String()}, "task")
	if err != nil {
		t.Fatal(err)
	}
	items, _, err = f.repo.ListTasks(iam.WithProjectScopes(context.Background(), "task", scopes), id, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Task.SubtaskCount != 1 || items[0].Task.SubtaskDoneCount != 0 {
		t.Fatalf("done subtask hidden: %+v", items[0].Task)
	}
}

func TestInitiativeRepository_PG(t *testing.T) {
	f := newInitFx(t)
	ctx := t.Context()
	p1, p2 := f.project(), f.project()
	task := f.task(p1, nil, nil)
	owner := f.user(false)

	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	older := f.initiative("older", at)
	newer := f.initiative("newer", at.Add(time.Hour))

	// A task named under another project is refused and links nothing.
	if err := f.repo.AddTask(ctx, older, p2, task, nil); !errors.Is(err, taskdom.ErrTaskNotFound) {
		t.Fatalf("mismatch: %v", err)
	}
	if ids, err := f.repo.ProjectIDs(ctx, []uuid.UUID{older}); err != nil || len(ids) != 0 {
		t.Fatalf("mismatch added a project: %v %v", ids, err)
	}
	f.link(older, p1, task)
	if ids, err := f.repo.ProjectIDs(ctx, []uuid.UUID{older}); err != nil || len(ids) != 1 || ids[0] != p1 {
		t.Fatalf("link did not add the project: %v %v", ids, err)
	}

	// Every column survives a round trip.
	base, target, current, unit := 8.0, 15.0, 11.5, "%"
	day := time.Date(2027, 3, 31, 0, 0, 0, 0, time.UTC)
	err := f.repo.Update(ctx, older, func(in *initiativedom.Initiative) error {
		in.Metric = initiativedom.Metric{Unit: &unit, Baseline: &base, Target: &target, Current: &current, UpdatedAt: &at}
		in.Owner = &initiativedom.Owner{ID: owner}
		in.TargetDate = &day
		in.Description = []byte(`[]`)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// An error from the change stores nothing.
	refused := errors.New("refused")
	err = f.repo.Update(ctx, older, func(in *initiativedom.Initiative) error {
		in.Title = "changed"
		return refused
	})
	if !errors.Is(err, refused) {
		t.Fatalf("refused update: %v", err)
	}
	got, err := f.repo.FindByID(ctx, older)
	if err != nil {
		t.Fatal(err)
	}
	if *got.Metric.Current != 11.5 || *got.Metric.Baseline != 8 || got.Owner.Name == "" ||
		!got.TargetDate.Equal(day) || string(got.Description) != "[]" || got.Title != "older" {
		t.Fatalf("round trip: %+v", got)
	}

	// Newest first, keyset, filters.
	page, more, err := f.repo.List(ctx, initiativedom.Filter{}, nil, 1)
	if err != nil || !more || len(page) != 1 || page[0].ID != newer {
		t.Fatalf("page 1: %v %v %v", page, more, err)
	}
	page, more, err = f.repo.List(ctx, initiativedom.Filter{}, &initiativedom.Cursor{At: page[0].CreatedAt, ID: page[0].ID}, 1)
	if err != nil || more || len(page) != 1 || page[0].ID != older {
		t.Fatalf("page 2: %v %v %v", page, more, err)
	}
	page, _, err = f.repo.List(ctx, initiativedom.Filter{OwnerID: &owner, Statuses: []initiativedom.Status{initiativedom.StatusActive}}, nil, 10)
	if err != nil || len(page) != 1 || page[0].ID != older {
		t.Fatalf("filtered: %v %v", page, err)
	}

	if err := f.repo.Delete(ctx, older); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.FindByID(ctx, older); !errors.Is(err, initiativedom.ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	// Nothing is linked to or unlinked from a deleted initiative.
	for name, err := range map[string]error{
		"add project":    f.repo.AddProject(ctx, older, p1, nil),
		"add task":       f.repo.AddTask(ctx, older, p1, task, nil),
		"remove project": f.repo.RemoveProject(ctx, older, p1),
	} {
		if !errors.Is(err, initiativedom.ErrNotFound) {
			t.Fatalf("%s after delete: %v", name, err)
		}
	}
}

// Two edits to different fields of one initiative both survive: the second
// waits for the first's row lock and reads what it wrote.
func TestInitiativeConcurrentUpdate_PG(t *testing.T) {
	f := newInitFx(t)
	ctx := t.Context()
	id := f.initiative("before", time.Now())

	locked, release := make(chan struct{}), make(chan struct{})
	first, second := make(chan error, 1), make(chan error, 1)
	go func() {
		first <- f.repo.Update(ctx, id, func(in *initiativedom.Initiative) error {
			close(locked)
			<-release
			in.Title = "after"
			return nil
		})
	}()
	<-locked
	go func() {
		second <- f.repo.Update(ctx, id, func(in *initiativedom.Initiative) error {
			in.Importance = 3
			return nil
		})
	}()
	select {
	case err := <-second:
		t.Fatalf("second edit did not wait: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := errors.Join(<-first, <-second); err != nil {
		t.Fatal(err)
	}
	got, err := f.repo.FindByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "after" || got.Importance != 3 {
		t.Fatalf("an edit was lost: %q %d", got.Title, got.Importance)
	}
}

// The list leaves out what the scope denies, before paging.
func TestInitiativeListScope_PG(t *testing.T) {
	f := newInitFx(t)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	older := f.initiative("older", at)
	hidden := f.initiative("hidden", at.Add(time.Hour))
	newer := f.initiative("newer", at.Add(2*time.Hour))

	deny := iam.Not(&iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: []string{hidden.String()}})
	ctx := iam.WithScope(t.Context(), "initiative", deny)
	page, more, err := f.repo.List(ctx, initiativedom.Filter{}, nil, 2)
	if err != nil || more || len(page) != 2 || page[0].ID != newer || page[1].ID != older {
		t.Fatalf("scoped page: %v %v %v", page, more, err)
	}
	page, more, err = f.repo.List(iam.WithScope(t.Context(), "initiative", iam.False()), initiativedom.Filter{}, nil, 10)
	if err != nil || more || len(page) != 0 {
		t.Fatalf("deny all: %v %v %v", page, more, err)
	}
}

// The migration gives ADMIN the grant once, however often it runs.
func TestInitiativeMigrationAdminGrant_PG(t *testing.T) {
	db := newIAMPGTestDB(t)
	sql, err := migrations.FS.ReadFile("000108_add_initiatives.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgExec(t, db, `INSERT INTO roles (name, policy) VALUES ('ADMIN', '{"version":"2026-10-01","statements":[]}'::jsonb)
		ON CONFLICT DO NOTHING`)
	pgExec(t, db, string(sql))
	pgExec(t, db, string(sql))
	var n int
	if err := db.Get(&n, `SELECT COUNT(*) FROM roles, jsonb_array_elements(policy->'statements') s
		WHERE project_id IS NULL AND name = 'ADMIN' AND s->>'sid' = 'Initiatives'`); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("Initiatives statements on ADMIN = %d, want 1", n)
	}
}
