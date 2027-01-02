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

type fakeOrphanedRunEnder struct {
	err   error
	calls []time.Time
}

func (f *fakeOrphanedRunEnder) EndOrphanedRuns(_ context.Context, idleSince time.Time) (int, error) {
	f.calls = append(f.calls, idleSince)
	return 1, f.err
}

func TestWaitScheduler_LooksForOrphanedRunsOnceAnHour(t *testing.T) {
	fake := &fakeOrphanedRunEnder{err: errors.New("connection refused")}
	s := (&WaitScheduler{log: slog.New(slog.NewTextHandler(io.Discard, nil))}).WithOrphanedRuns(fake)
	start := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	for _, after := range []time.Duration{0, 15 * time.Second, 59 * time.Minute, time.Hour, 61 * time.Minute} {
		s.endOrphanedRuns(context.Background(), start.Add(after))
	}
	want := []time.Time{start.Add(-time.Hour), start}
	if len(fake.calls) != len(want) || !fake.calls[0].Equal(want[0]) || !fake.calls[1].Equal(want[1]) {
		t.Fatalf("looked for runs idle since %v, want %v", fake.calls, want)
	}
}

// Two replicas would otherwise record the same end twice.
func TestWaitScheduler_OnlyTheLeaderEndsOrphanedRuns(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	fake := &fakeOrphanedRunEnder{}
	c := &AutomationConsumer{repo: &fakePauseResumeRepo{}, log: discardLogger()}
	s := NewWaitScheduler(client, c, discardLogger()).WithOrphanedRuns(fake)

	if err := mr.Set(waitSchedulerLeaderKey, "another replica"); err != nil {
		t.Fatal(err)
	}
	s.tick(context.Background())
	if len(fake.calls) != 0 {
		t.Fatal("a replica without the lock ended runs")
	}
	mr.Del(waitSchedulerLeaderKey)
	s.tick(context.Background())
	if len(fake.calls) != 1 {
		t.Fatalf("the leader looked %d times, want once", len(fake.calls))
	}
}
