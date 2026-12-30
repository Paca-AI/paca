package postgres

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

func TestDeleteSprint_PG(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewSprintRepository(db)
	project := fx.project()
	sprint, other, done := uuid.New(), uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO sprints (id, project_id, name) VALUES ($1,$3,'Gone'), ($2,$3,'Other')`, sprint, other, project)
	pgExec(t, db, `INSERT INTO task_statuses (id, project_id, name, position, category) VALUES ($1,$2,'Done!',99,'done')`, done, project)
	open, finished, deleted, elsewhere := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	long := time.Now().Add(-time.Hour)
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title, sprint_id, status_id, deleted_at, updated_at) VALUES
		($1,$5,1,'open',$6,NULL,NULL,$9), ($2,$5,2,'finished',$6,$8,NULL,$9), ($3,$5,3,'deleted',$6,NULL,now(),$9), ($4,$5,4,'elsewhere',$7,NULL,NULL,$9)`,
		open, finished, deleted, elsewhere, project, sprint, other, done, long)
	assignee := fx.member(project, fx.user(false), false)
	pgExec(t, db, `INSERT INTO task_assignees (task_id, member_id) VALUES ($1,$2)`, open, assignee)
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := db.GetContext(t.Context(), &n, query, args...); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// A sprint whose tasks cannot be returned stays: with it gone, nothing says
	// which tasks were in it.
	pgExec(t, db, `ALTER TABLE task_assignees RENAME TO task_assignees_away`)
	if tasks, err := repo.DeleteSprint(t.Context(), sprint); err == nil {
		t.Fatalf("deleted the sprint and returned %v without the assignees, want an error", tasks)
	}
	if n := count(`SELECT count(*) FROM tasks WHERE sprint_id = $1`, sprint); n != 3 {
		t.Fatalf("%d tasks left in the sprint after an error, want all 3", n)
	}
	pgExec(t, db, `ALTER TABLE task_assignees_away RENAME TO task_assignees`)

	tasks, err := repo.DeleteSprint(t.Context(), sprint)
	if err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{}
	for _, task := range tasks {
		ids = append(ids, task.ID)
		if task.SprintID != nil || !task.UpdatedAt.After(long) {
			t.Errorf("task %s: sprint %v, updated %v, want it as it is after the deletion", task.Title, task.SprintID, task.UpdatedAt)
		}
	}
	if want := []uuid.UUID{open, finished}; !slices.Equal(ids, want) {
		t.Fatalf("returned %v, want the open and the finished task %v", ids, want)
	}
	if !slices.Equal(tasks[0].AssigneeIDs, []uuid.UUID{assignee}) {
		t.Errorf("assignees = %v, want %v", tasks[0].AssigneeIDs, assignee)
	}
	if n := count(`SELECT count(*) FROM sprints WHERE id = $1`, sprint); n != 0 {
		t.Error("the sprint is still there")
	}
	if n := count(`SELECT count(*) FROM tasks WHERE sprint_id = $1`, other); n != 1 {
		t.Error("a task of another sprint was taken out of it")
	}
	if _, err := repo.DeleteSprint(t.Context(), sprint); !errors.Is(err, sprintdom.ErrSprintNotFound) {
		t.Errorf("deleting it again: %v, want ErrSprintNotFound", err)
	}
}

// A task that is being put in the sprint while it is deleted either stays out
// or is among the returned ones. It must not be taken out unnoticed.
func TestDeleteSprint_PG_SeesATaskThatIsJustBeingAdded(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	project, sprint, late := fx.project(), uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO sprints (id, project_id, name) VALUES ($1,$2,'Gone')`, sprint, project)
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,1,'late')`, late, project)

	adding, err := db.BeginTxx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = adding.Rollback() }()
	if _, err := adding.ExecContext(t.Context(), `UPDATE tasks SET sprint_id = $1 WHERE id = $2`, sprint, late); err != nil {
		t.Fatal(err)
	}

	type result struct {
		tasks []*taskdom.Task
		err   error
	}
	deleted := make(chan result, 1)
	go func() {
		tasks, err := NewSprintRepository(db).DeleteSprint(t.Context(), sprint)
		deleted <- result{tasks, err}
	}()
	waiting := func() (n int) {
		if err := db.GetContext(t.Context(), &n, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for deadline := time.Now().Add(10 * time.Second); waiting() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the deletion never waited for the task that is being added")
		}
	}
	if err := adding.Commit(); err != nil {
		t.Fatal(err)
	}
	got := <-deleted
	if got.err != nil {
		t.Fatal(got.err)
	}
	if len(got.tasks) != 1 || got.tasks[0].ID != late {
		t.Errorf("returned %+v, want the task that was just added", got.tasks)
	}
}
