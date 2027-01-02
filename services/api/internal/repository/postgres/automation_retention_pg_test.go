package postgres

import (
	"context"
	"errors"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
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

// pausedRunFx is an automation with a wait step, and helpers to put runs on it.
type pausedRunFx struct {
	*scopeFx
	repo                        *AutomationRepository
	autoID, triggerID, waitNode uuid.UUID
}

func newPausedRunFx(t *testing.T) *pausedRunFx {
	t.Helper()
	f := newScopeFx(t)
	fx := &pausedRunFx{scopeFx: f, repo: NewAutomationRepository(f.db)}
	fx.autoID, fx.triggerID = newDueDateTrigger(t, f, 0)
	fx.waitNode = fx.node(t)
	return fx
}

func (fx *pausedRunFx) node(t *testing.T) uuid.UUID {
	t.Helper()
	id := uuid.New()
	pgExec(t, fx.db, `INSERT INTO automation_nodes (id, automation_id, kind, type, config) VALUES ($1,$2,'action','wait','{}')`, id, fx.autoID)
	return id
}

// run inserts a run that started, and took its last step, so long ago.
func (fx *pausedRunFx) run(t *testing.T, status string, started, lastStep time.Duration) uuid.UUID {
	t.Helper()
	id, now := uuid.New(), time.Now()
	pgExec(t, fx.db, `INSERT INTO automation_runs (id, automation_id, trigger_node_id, status, started_at) VALUES ($1,$2,$3,$4,$5)`,
		id, fx.autoID, fx.triggerID, status, now.Add(-started))
	pgExec(t, fx.db, `INSERT INTO automation_run_steps (run_id, node_id, status, executed_at) VALUES ($1,$2,'completed',$3)`,
		id, fx.triggerID, now.Add(-lastStep))
	return id
}

func (fx *pausedRunFx) pauseAt(t *testing.T, runID, nodeID uuid.UUID) {
	t.Helper()
	pgExec(t, fx.db, `INSERT INTO automation_pending_delays (run_id, node_id, automation_id, project_id, resume_at)
		VALUES ($1,$2,$3,$4, NOW() + INTERVAL '1 hour')`, runID, nodeID, fx.autoID, fx.p)
}

// pauseAtAgent pauses the run until an agent's conversation is over.
func (fx *pausedRunFx) pauseAtAgent(t *testing.T, runID, nodeID uuid.UUID) {
	t.Helper()
	conv := uuid.New()
	pgExec(t, fx.db, `INSERT INTO agent_conversations (id, agent_id, project_id, trigger_type) VALUES ($1,$2,$3,'automation_message')`,
		conv, fx.fx.agent(&fx.p, false), fx.p)
	pgExec(t, fx.db, `INSERT INTO automation_pending_agent_waits (run_id, node_id, automation_id, conversation_id, project_id)
		VALUES ($1,$2,$3,$4,$5)`, runID, nodeID, fx.autoID, conv, fx.p)
}

// state is the run's status and the errors of its failed steps.
func (fx *pausedRunFx) state(t *testing.T, runID uuid.UUID) string {
	t.Helper()
	run, err := fx.repo.FindRunByID(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if (run.Status == automationdom.RunStatusFailed) != (run.FinishedAt != nil) {
		t.Fatalf("status %s with finished_at %v", run.Status, run.FinishedAt)
	}
	steps, err := fx.repo.ListRunStepsByRun(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	state := string(run.Status)
	for _, s := range steps {
		if s.Status == automationdom.RunStepFailed {
			state += ": " + s.Error
		}
	}
	return state
}

const stepRemoved = "the step this run was paused at was removed from the automation"

// Deleting a step deletes the pauses at it, and with them what would have
// resumed those runs: they stayed "running" for ever, and the retention never
// removes a running one.
func TestDeleteNode_EndsTheRunsPausedAtIt(t *testing.T) {
	fx := newPausedRunFx(t)
	otherWait := fx.node(t)
	run := func() uuid.UUID { return fx.run(t, "running", time.Minute, time.Minute) }
	here, atAgent, twoBranches, elsewhere, walking := run(), run(), run(), run(), run()
	fx.pauseAt(t, here, fx.waitNode)
	fx.pauseAtAgent(t, atAgent, fx.waitNode)
	fx.pauseAt(t, twoBranches, fx.waitNode)
	fx.pauseAtAgent(t, twoBranches, otherWait)
	fx.pauseAt(t, elsewhere, otherWait)

	if err := fx.repo.DeleteNode(context.Background(), fx.waitNode); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		run  uuid.UUID
		want string
	}{
		"paused at the step":        {here, "failed: " + stepRemoved},
		"paused at an agent there":  {atAgent, "failed: " + stepRemoved},
		"another branch paused too": {twoBranches, "running: " + stepRemoved}, // that branch goes on
		"paused at another step":    {elsewhere, "running"},
		"under way, and not paused": {walking, "running"},
	} {
		if got := fx.state(t, tc.run); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if _, err := fx.repo.FindNodeByID(context.Background(), fx.waitNode); !errors.Is(err, automationdom.ErrNodeNotFound) {
		t.Errorf("node still there: %v", err)
	}
}

// A walk can reach a step that was removed after it had read the graph. Its
// failure has no step to stand at then, and the run ended as completed.
func TestCreateRunStep_KeepsTheFailureOfARemovedStep(t *testing.T) {
	fx := newPausedRunFx(t)
	ctx := context.Background()
	run := fx.run(t, "running", time.Minute, time.Minute)
	if err := fx.repo.DeleteNode(ctx, fx.waitNode); err != nil {
		t.Fatal(err)
	}
	step := func(status automationdom.RunStepStatus, message string) error {
		return fx.repo.CreateRunStep(ctx, &automationdom.RunStep{
			ID: uuid.New(), RunID: run, NodeID: fx.waitNode, Status: status, Error: message, ExecutedAt: time.Now(),
		})
	}
	if err := step(automationdom.RunStepFailed, "wait: store the pause"); err != nil {
		t.Fatalf("the failure is lost: %v", err)
	}
	if got, want := fx.state(t, run), "running: wait: store the pause"; got != want {
		t.Errorf("state = %q, want %q", got, want)
	}
	steps, err := fx.repo.ListRunStepsByRun(ctx, run)
	if err != nil || steps[len(steps)-1].NodeID != fx.triggerID {
		t.Errorf("recorded at %+v, err %v; want the trigger %s", steps[len(steps)-1], err, fx.triggerID)
	}
	if err := step(automationdom.RunStepCompleted, ""); err == nil {
		t.Error("a completed step of a removed node must not pass for the trigger's")
	}
}

// A walk can be storing its pause at the step that is deleted.
func TestDeleteNode_EndsARunThatPausesAtItMeanwhile(t *testing.T) {
	fx := newPausedRunFx(t)
	run := fx.run(t, "running", time.Minute, time.Minute)
	tx := fx.db.MustBegin()
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(context.Background(), `INSERT INTO automation_pending_delays (run_id, node_id, automation_id, project_id, resume_at)
		VALUES ($1,$2,$3,$4, NOW())`, run, fx.waitNode, fx.autoID, fx.p); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- fx.repo.DeleteNode(context.Background(), fx.waitNode) }()
	select {
	case err := <-done:
		t.Fatalf("did not wait for the pause to be stored: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got, want := fx.state(t, run), "failed: "+stepRemoved; got != want {
		t.Errorf("state = %q, want %q", got, want)
	}
}

// Two deletions in one automation reach the same runs: without a common lock
// they deadlocked, or each left the run to the pause that the other deleted.
func TestDeleteNode_TwoAtOnce(t *testing.T) {
	fx := newPausedRunFx(t)
	deleteBoth := func(a, b uuid.UUID) {
		t.Helper()
		errs := make(chan error, 2)
		for _, id := range []uuid.UUID{a, b} {
			go func() { errs <- fx.repo.DeleteNode(context.Background(), id) }()
		}
		for range 2 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 15 {
		first, second := fx.node(t), fx.node(t)
		run := fx.run(t, "running", time.Minute, time.Minute)
		fx.pauseAt(t, run, first)
		fx.pauseAt(t, run, second)
		deleteBoth(first, second)
		if got, want := fx.state(t, run), "failed: "+stepRemoved+": "+stepRemoved; got != want {
			t.Fatalf("both pauses deleted: %q, want %q", got, want)
		}

		// The trigger takes its runs with it.
		trigger, wait := uuid.New(), fx.node(t)
		pgExec(t, fx.db, `INSERT INTO automation_nodes (id, automation_id, kind, type, config) VALUES ($1,$2,'trigger','cron','{}')`, trigger, fx.autoID)
		run = fx.run(t, "running", time.Minute, time.Minute)
		pgExec(t, fx.db, `UPDATE automation_runs SET trigger_node_id = $2 WHERE id = $1`, run, trigger)
		fx.pauseAt(t, run, wait)
		deleteBoth(wait, trigger)
	}
}

func TestEndAbandonedRuns_EndsOnlyRunsThatWaitForNothingAndStoodStill(t *testing.T) {
	fx := newPausedRunFx(t)
	ctx := context.Background()
	lookedAt := time.Now().Add(-time.Hour)
	abandoned := fx.run(t, "running", 5*time.Hour, 3*time.Hour)
	walked := fx.run(t, "running", 5*time.Hour, time.Minute)
	waiting := fx.run(t, "running", 5*time.Hour, 3*time.Hour)
	fx.pauseAt(t, waiting, fx.waitNode)
	atAgent := fx.run(t, "running", 5*time.Hour, 3*time.Hour)
	fx.pauseAtAgent(t, atAgent, fx.waitNode)
	done := fx.run(t, "completed", 5*time.Hour, 3*time.Hour)

	unattended, err := fx.repo.ListUnattendedRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		run  uuid.UUID
		want bool
	}{"abandoned": {abandoned, true}, "walked": {walked, true}, "waiting": {waiting, false}, "at an agent": {atAgent, false}, "done": {done, false}} {
		if got := slices.Contains(unattended, tc.run); got != tc.want {
			t.Errorf("%s run listed: %v, want %v", name, got, tc.want)
		}
	}

	// All of them, as if each had waited for nothing at the last look. Another
	// automation that is being changed must not hold this up.
	all := []uuid.UUID{abandoned, walked, waiting, atAgent, done}
	tx := fx.db.MustBegin()
	if _, err := tx.ExecContext(context.Background(), `SELECT 1 FROM automations WHERE id = $1 FOR NO KEY UPDATE`, fx.autoID); err != nil {
		t.Fatal(err)
	}
	if n, err := fx.repo.EndAbandonedRuns(ctx, all, lookedAt); err != nil || n != 0 {
		t.Fatalf("while the automation is being changed: ended %d, err %v; want none", n, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n, err := fx.repo.EndAbandonedRuns(ctx, all, lookedAt); err != nil || n != 1 {
		t.Fatalf("ended %d runs, err %v; want 1", n, err)
	}
	if got, want := fx.state(t, abandoned), "failed: this run was interrupted and cannot continue"; got != want {
		t.Errorf("abandoned run = %q, want %q", got, want)
	}
	for name, id := range map[string]uuid.UUID{"walked": walked, "waiting": waiting, "at an agent": atAgent} {
		if got := fx.state(t, id); got != "running" {
			t.Errorf("%s run = %q, want running", name, got)
		}
	}
	if run, err := fx.repo.FindRunByID(ctx, done); err != nil || run.Status != automationdom.RunStatusCompleted {
		t.Errorf("completed run = %+v, err %v", run, err)
	}
	if n, err := fx.repo.EndAbandonedRuns(ctx, all, lookedAt); err != nil || n != 0 {
		t.Fatalf("second time: ended %d runs, err %v; want none", n, err)
	}
}
