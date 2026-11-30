package worker

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// fakeCommentFirer stands in for tasksvc.ActivitySvc: it asks proceed once
// per pretend batch and records the answers.
type fakeCommentFirer struct {
	batches       int
	calls         int
	proceeded     []bool
	beforeProceed func()
}

func (f *fakeCommentFirer) FireDuePendingCommentTriggers(_ context.Context, proceed func() bool) (int, error) {
	f.calls++
	fired := 0
	for i := 0; i < f.batches; i++ {
		if f.beforeProceed != nil {
			f.beforeProceed()
		}
		ok := proceed()
		f.proceeded = append(f.proceeded, ok)
		if !ok {
			break
		}
		fired++
	}
	return fired, nil
}

func newAssignedCommentSchedulerForTest(t *testing.T, firer assignedCommentFirer) (*AssignedCommentScheduler, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return NewAssignedCommentScheduler(client, firer, discardLogger()), mr
}

func TestAssignedCommentScheduler_Tick_FiresUnderLockAndReleasesIt(t *testing.T) {
	firer := &fakeCommentFirer{batches: 2}
	scheduler, mr := newAssignedCommentSchedulerForTest(t, firer)

	scheduler.tick(context.Background())

	if firer.calls != 1 {
		t.Fatalf("expected the firer to run once, got %d", firer.calls)
	}
	if len(firer.proceeded) != 2 || !firer.proceeded[0] || !firer.proceeded[1] {
		t.Errorf("expected the lock renewed before both batches, got %v", firer.proceeded)
	}
	if mr.Exists(assignedCommentSchedulerLeaderKey) {
		t.Errorf("expected the leader lock released after the tick")
	}
}

func TestAssignedCommentScheduler_Tick_SkipsWhenAnotherReplicaHoldsLock(t *testing.T) {
	firer := &fakeCommentFirer{batches: 1}
	scheduler, mr := newAssignedCommentSchedulerForTest(t, firer)
	if err := mr.Set(assignedCommentSchedulerLeaderKey, "other-replica"); err != nil {
		t.Fatal(err)
	}

	scheduler.tick(context.Background())

	if firer.calls != 0 {
		t.Errorf("expected the firer not to run, got %d calls", firer.calls)
	}
	if got, _ := mr.Get(assignedCommentSchedulerLeaderKey); got != "other-replica" {
		t.Errorf("expected the other replica's lock left untouched, got %q", got)
	}
}

func TestAssignedCommentScheduler_Tick_StopsWhenLockIsLostMidTick(t *testing.T) {
	firer := &fakeCommentFirer{batches: 3}
	scheduler, mr := newAssignedCommentSchedulerForTest(t, firer)
	// The lease expired and another replica took the lock before the first
	// batch: this tick must stop, and must not delete that replica's lock.
	firer.beforeProceed = func() {
		_ = mr.Set(assignedCommentSchedulerLeaderKey, "other-replica")
	}

	scheduler.tick(context.Background())

	if len(firer.proceeded) != 1 || firer.proceeded[0] {
		t.Errorf("expected the tick to stop at the first batch, got %v", firer.proceeded)
	}
	if got, _ := mr.Get(assignedCommentSchedulerLeaderKey); got != "other-replica" {
		t.Errorf("expected the other replica's lock left untouched, got %q", got)
	}
}
