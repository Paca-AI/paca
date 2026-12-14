package postgres

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
)

// newDueDateTrigger creates one active automation with a due_date_reached trigger whose
// offset is configurable per test.
func newDueDateTrigger(t *testing.T, f *scopeFx, offsetMinutes int) (automationID, nodeID uuid.UUID) {
	t.Helper()
	automationID, nodeID = uuid.New(), uuid.New()
	pgExec(t, f.db, `INSERT INTO automations (id, project_id, name, status) VALUES ($1,$2,'due','active')`, automationID, f.p)
	pgExec(t, f.db, `INSERT INTO automation_nodes (id, automation_id, kind, type, config)
		VALUES ($1,$2,'trigger','due_date_reached', jsonb_build_object('due_date_offset_minutes', $3::int))`, nodeID, automationID, offsetMinutes)
	return automationID, nodeID
}

func insertTaskDue(t *testing.T, f *scopeFx, number int, due string, deleted bool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	var dueArg any
	if due != "" {
		dueArg = due
	}
	pgExec(t, f.db, `INSERT INTO tasks (id, project_id, task_number, title, due_date, deleted_at)
		VALUES ($1,$2,$3,'t',$4::date, CASE WHEN $5 THEN NOW() END)`, id, f.p, number, dueArg, deleted)
	return id
}

func TestListDueDateCandidates_OffsetAndExclusions(t *testing.T) {
	f := newScopeFx(t)
	ctx := context.Background()
	repo := NewAutomationRepository(f.db)

	var today, yesterday, tomorrow, inThreeDays string
	if err := f.db.QueryRowContext(ctx, `SELECT d::text, (d-1)::text, (d+1)::text, (d+3)::text FROM (SELECT (CURRENT_TIMESTAMP AT TIME ZONE 'UTC')::date AS d) x`).
		Scan(&today, &yesterday, &tomorrow, &inThreeDays); err != nil {
		t.Fatal(err)
	}
	overdue := insertTaskDue(t, f, 1, yesterday, false)
	dueToday := insertTaskDue(t, f, 2, today, false)
	dueTomorrow := insertTaskDue(t, f, 3, tomorrow, false)
	insertTaskDue(t, f, 4, inThreeDays, false) // outside even the 2-day lead
	insertTaskDue(t, f, 5, "", false)          // no due date
	insertTaskDue(t, f, 6, yesterday, true)    // soft-deleted
	fired := insertTaskDue(t, f, 7, yesterday, false)

	candidates := func(nodeID uuid.UUID) []uuid.UUID {
		t.Helper()
		all, err := repo.ListDueDateCandidates(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var ids []uuid.UUID
		for _, c := range all {
			if c.Node.ID == nodeID {
				ids = append(ids, c.TaskID)
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
		return ids
	}
	sorted := func(ids ...uuid.UUID) []uuid.UUID {
		sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
		return ids
	}
	equal := func(a, b []uuid.UUID) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}

	// No offset: fires once the due date (midnight) has passed.
	autoID, nodeID := newDueDateTrigger(t, f, 0)
	pgExec(t, f.db, `INSERT INTO automation_due_date_fires (node_id, automation_id, task_id) VALUES ($1,$2,$3)`, nodeID, autoID, fired)
	if got, want := candidates(nodeID), sorted(overdue, dueToday); !equal(got, want) {
		t.Fatalf("offset 0: got %v, want overdue + due today %v", got, want)
	}

	// Two days of lead time (negative offset): tomorrow's task is due as well.
	_, leadNode := newDueDateTrigger(t, f, -2*24*60)
	if got, want := candidates(leadNode), sorted(overdue, dueToday, dueTomorrow, fired); !equal(got, want) {
		t.Fatalf("offset -2d: got %v, want %v", got, want)
	}

	// Two days of grace (positive offset): nothing here is that late yet.
	_, graceNode := newDueDateTrigger(t, f, 2*24*60)
	if got := candidates(graceNode); len(got) != 0 {
		t.Fatalf("offset +2d: got %v, want none", got)
	}

	// An inactive automation never yields candidates.
	pgExec(t, f.db, `UPDATE automations SET status = 'inactive' WHERE id = $1`, autoID)
	if got := candidates(nodeID); len(got) != 0 {
		t.Fatalf("inactive automation: got %v, want none", got)
	}
}

// TestListDueDateCandidates_ComparesInUTC checks that a due date is reached at
// midnight UTC whatever the session's time zone. With LOCALTIMESTAMP a session
// at UTC+14 saw tomorrow's task as due from 10:00 UTC, and one at UTC-12 missed
// today's task until 12:00 UTC, so one of the two zones below failed at any hour.
func TestListDueDateCandidates_ComparesInUTC(t *testing.T) {
	f := newScopeFx(t)
	ctx := context.Background()
	repo := NewAutomationRepository(f.db)
	// One connection, so SET TIME ZONE applies to the repository's queries too.
	f.db.SetMaxOpenConns(1)

	var today, tomorrow string
	if err := f.db.QueryRowContext(ctx, `SELECT d::text, (d+1)::text FROM (SELECT (CURRENT_TIMESTAMP AT TIME ZONE 'UTC')::date AS d) x`).
		Scan(&today, &tomorrow); err != nil {
		t.Fatal(err)
	}
	dueToday := insertTaskDue(t, f, 1, today, false)
	dueTomorrow := insertTaskDue(t, f, 2, tomorrow, false)
	_, nodeID := newDueDateTrigger(t, f, 0)

	for _, zone := range []string{"UTC", "Pacific/Kiritimati", "Etc/GMT+12"} {
		pgExec(t, f.db, "SET TIME ZONE '"+zone+"'")
		all, err := repo.ListDueDateCandidates(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got := map[uuid.UUID]bool{}
		for _, c := range all {
			if c.Node.ID == nodeID {
				got[c.TaskID] = true
			}
		}
		if !got[dueToday] {
			t.Errorf("session zone %s: task due today (UTC) is not a candidate", zone)
		}
		if got[dueTomorrow] {
			t.Errorf("session zone %s: task due tomorrow (UTC) is already a candidate", zone)
		}
	}
}

func TestPurgeRunsBefore_RemovesOnlyOldFinishedRunsOldestFirst(t *testing.T) {
	f := newScopeFx(t)
	ctx := context.Background()
	repo := NewAutomationRepository(f.db)
	autoID, nodeID := newDueDateTrigger(t, f, 0)

	now := time.Now().UTC()
	run := func(status string, age time.Duration) uuid.UUID {
		id := uuid.New()
		pgExec(t, f.db, `INSERT INTO automation_runs (id, automation_id, trigger_node_id, status, started_at) VALUES ($1,$2,$3,$4,$5)`,
			id, autoID, nodeID, status, now.Add(-age))
		pgExec(t, f.db, `INSERT INTO automation_run_steps (run_id, node_id, status) VALUES ($1,$2,'completed')`, id, nodeID)
		return id
	}
	day := 24 * time.Hour
	oldest := run("completed", 400*day)
	oldFailed := run("failed", 300*day)
	oldDone := run("completed", 200*day)
	oldRunning := run("running", 500*day) // parked on a wait: must survive
	recent := run("completed", 10*day)
	taskID := insertTaskDue(t, f, 1, "", false)
	pgExec(t, f.db, `INSERT INTO automation_due_date_fires (node_id, automation_id, task_id, fired_at) VALUES ($1,$2,$3,$4)`,
		nodeID, autoID, taskID, now.Add(-400*day))

	exists := func(id uuid.UUID) bool {
		var n int
		if err := f.db.GetContext(ctx, &n, `SELECT COUNT(*) FROM automation_runs WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	cutoff := now.Add(-90 * day)

	if n, err := repo.PurgeRunsBefore(ctx, cutoff, 0); err != nil || n != 0 {
		t.Fatalf("limit 0: removed %d, err %v; want nothing", n, err)
	}
	// A batch of 2 takes the two oldest finished runs and nothing else.
	if n, err := repo.PurgeRunsBefore(ctx, cutoff, 2); err != nil || n != 2 {
		t.Fatalf("first batch: removed %d, err %v; want 2", n, err)
	}
	if exists(oldest) || exists(oldFailed) || !exists(oldDone) {
		t.Fatal("first batch did not remove exactly the two oldest finished runs")
	}
	if n, err := repo.PurgeRunsBefore(ctx, cutoff, 100); err != nil || n != 1 {
		t.Fatalf("second batch: removed %d, err %v; want 1", n, err)
	}
	if exists(oldDone) || !exists(oldRunning) || !exists(recent) {
		t.Fatal("second batch must remove the last expired run and keep the running and recent ones")
	}
	if n, err := repo.PurgeRunsBefore(ctx, cutoff, 100); err != nil || n != 0 {
		t.Fatalf("third batch: removed %d, err %v; want 0", n, err)
	}

	var steps, fires int
	if err := f.db.GetContext(ctx, &steps, `SELECT COUNT(*) FROM automation_run_steps WHERE node_id = $1`, nodeID); err != nil {
		t.Fatal(err)
	}
	if steps != 2 {
		t.Fatalf("run steps left = %d, want 2 (those of the surviving runs)", steps)
	}
	if err := f.db.GetContext(ctx, &fires, `SELECT COUNT(*) FROM automation_due_date_fires WHERE node_id = $1`, nodeID); err != nil {
		t.Fatal(err)
	}
	if fires != 1 {
		t.Fatalf("due-date fires left = %d, want 1: retention must not make a trigger fire twice", fires)
	}
}
