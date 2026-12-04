package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type fakeRunPurger struct {
	results []int // rows "deleted" by each successive call
	err     error
	calls   []time.Time
	limits  []int
}

func (f *fakeRunPurger) PurgeRunsBefore(_ context.Context, before time.Time, limit int) (int, error) {
	f.calls = append(f.calls, before)
	f.limits = append(f.limits, limit)
	if f.err != nil {
		return 0, f.err
	}
	if len(f.results) == 0 {
		return 0, nil
	}
	n := f.results[0]
	f.results = f.results[1:]
	return n, nil
}

func newTestRunPurger(t *testing.T, fake *fakeRunPurger, retention time.Duration) (*AutomationRunPurger, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	p := NewAutomationRunPurger(client, fake, retention, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return p, mr
}

func TestAutomationRunPurger_UsesRetentionCutoffAndDrainsFullBatches(t *testing.T) {
	fake := &fakeRunPurger{results: []int{automationRunPurgeBatch, automationRunPurgeBatch, 7}}
	p, _ := newTestRunPurger(t, fake, 90*24*time.Hour)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return now }

	p.tick(context.Background())

	if len(fake.calls) != 3 {
		t.Fatalf("purge calls = %d, want 3 (two full batches, then a short one)", len(fake.calls))
	}
	want := now.Add(-90 * 24 * time.Hour)
	for i, c := range fake.calls {
		if !c.Equal(want) {
			t.Fatalf("call %d cutoff = %v, want %v", i, c, want)
		}
		if fake.limits[i] != automationRunPurgeBatch {
			t.Fatalf("call %d limit = %d, want %d", i, fake.limits[i], automationRunPurgeBatch)
		}
	}
}

func TestAutomationRunPurger_StopsAfterMaxBatchesPerTick(t *testing.T) {
	results := make([]int, automationRunPurgeMaxBatches*2)
	for i := range results {
		results[i] = automationRunPurgeBatch
	}
	fake := &fakeRunPurger{results: results}
	p, _ := newTestRunPurger(t, fake, time.Hour)

	p.tick(context.Background())

	if len(fake.calls) != automationRunPurgeMaxBatches {
		t.Fatalf("purge calls = %d, want the per-tick cap %d", len(fake.calls), automationRunPurgeMaxBatches)
	}
}

func TestAutomationRunPurger_SkipsTickWhenAnotherReplicaHoldsTheLock(t *testing.T) {
	fake := &fakeRunPurger{results: []int{5}}
	p, mr := newTestRunPurger(t, fake, time.Hour)
	if err := mr.Set(automationRunPurgerLeaderKey, "1"); err != nil {
		t.Fatal(err)
	}

	p.tick(context.Background())

	if len(fake.calls) != 0 {
		t.Fatalf("purge calls = %d, want 0 while the lock is held elsewhere", len(fake.calls))
	}
}

func TestAutomationRunPurger_StopsOnError(t *testing.T) {
	fake := &fakeRunPurger{err: errors.New("db down")}
	p, _ := newTestRunPurger(t, fake, time.Hour)

	p.tick(context.Background())

	if len(fake.calls) != 1 {
		t.Fatalf("purge calls = %d, want 1 (no retry loop on error)", len(fake.calls))
	}
}
