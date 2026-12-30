package postgres

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestBulkMoveSprintTasks_PG(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewTaskRepository(db)
	project := fx.project()
	from, to := uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO sprints (id, project_id, name) VALUES ($1,$3,'From'), ($2,$3,'To')`, from, to, project)
	open, deleted, elsewhere := uuid.New(), uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title, sprint_id, deleted_at)
		VALUES ($1,$4,1,'open',$5,NULL), ($2,$4,2,'deleted',$5,now()), ($3,$4,3,'elsewhere',NULL,NULL)`, open, deleted, elsewhere, project, from)
	assignee := fx.member(project, fx.user(false), false)
	pgExec(t, db, `INSERT INTO task_assignees (task_id, member_id) VALUES ($1,$2)`, open, assignee)
	inSprint := func(sprint uuid.UUID) (n int) {
		t.Helper()
		if err := db.GetContext(t.Context(), &n, `SELECT count(*) FROM tasks WHERE sprint_id = $1`, sprint); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Tasks that cannot be returned are not moved: a retry could not tell which
	// ones they were.
	pgExec(t, db, `ALTER TABLE task_assignees RENAME TO task_assignees_away`)
	if moved, err := repo.BulkMoveSprintTasks(t.Context(), project, from, &to); err == nil {
		t.Fatalf("moved %v without the assignees, want an error", moved)
	}
	if n := inSprint(from); n != 2 {
		t.Fatalf("%d tasks left in the sprint after an error, want both", n)
	}
	pgExec(t, db, `ALTER TABLE task_assignees_away RENAME TO task_assignees`)

	moved, err := repo.BulkMoveSprintTasks(t.Context(), project, from, &to)
	if err != nil {
		t.Fatal(err)
	}
	if n := inSprint(to); n != 2 {
		t.Errorf("%d tasks in the next sprint, want both", n)
	}
	if len(moved) != 1 || moved[0].ID != open || moved[0].SprintID == nil || *moved[0].SprintID != to || !slices.Equal(moved[0].AssigneeIDs, []uuid.UUID{assignee}) {
		t.Errorf("returned %+v, want the open task as it is now", moved)
	}
	if again, err := repo.BulkMoveSprintTasks(t.Context(), project, from, nil); err != nil || len(again) != 0 {
		t.Errorf("a second move returned %v, %v, want nothing", again, err)
	}
}
