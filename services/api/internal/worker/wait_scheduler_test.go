package worker

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// fakeAbandonedRuns lists one new run at every look.
type fakeAbandonedRuns struct {
	err    error
	listed []uuid.UUID
	ended  [][]uuid.UUID
	since  []time.Time
}

func (f *fakeAbandonedRuns) ListUnattendedRuns(context.Context) ([]uuid.UUID, error) {
	id := uuid.New()
	f.listed = append(f.listed, id)
	return []uuid.UUID{id}, f.err
}

func (f *fakeAbandonedRuns) EndAbandonedRuns(_ context.Context, runIDs []uuid.UUID, since time.Time) (int, error) {
	f.ended, f.since = append(f.ended, runIDs), append(f.since, since)
	return len(runIDs), f.err
}

// A run is ended only if it waited for nothing at two looks an hour apart.
func TestWaitScheduler_EndsAbandonedRunsAtTheSecondLook(t *testing.T) {
	for _, err := range []error{nil, errors.New("connection refused")} {
		fake := &fakeAbandonedRuns{err: err}
		s := (&WaitScheduler{log: discardLogger()}).WithAbandonedRuns(fake)
		start := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
		second := start.Add(61 * time.Minute)
		for _, at := range []time.Time{start, start.Add(15 * time.Second), start.Add(59 * time.Minute), second, second.Add(59 * time.Minute), second.Add(time.Hour)} {
			s.endAbandonedRuns(context.Background(), at)
		}
		if len(fake.listed) != 3 || len(fake.ended) != 2 {
			t.Fatalf("looked %d times and ended runs %d times, want 3 and 2", len(fake.listed), len(fake.ended))
		}
		for i, since := range []time.Time{start, second} {
			if !slices.Equal(fake.ended[i], fake.listed[i:i+1]) || !fake.since[i].Equal(since) {
				t.Errorf("look %d ended %v since %v, want %v since %v", i+2, fake.ended[i], fake.since[i], fake.listed[i:i+1], since)
			}
		}
	}
}

// Two replicas would otherwise record the same end twice.
func TestWaitScheduler_OnlyTheLeaderLooksForAbandonedRuns(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	fake := &fakeAbandonedRuns{}
	c := &AutomationConsumer{repo: &fakePauseResumeRepo{}, log: discardLogger()}
	s := NewWaitScheduler(client, c, discardLogger()).WithAbandonedRuns(fake)

	if err := mr.Set(waitSchedulerLeaderKey, "another replica"); err != nil {
		t.Fatal(err)
	}
	s.tick(context.Background())
	if len(fake.listed) != 0 {
		t.Fatal("a replica without the lock looked")
	}
	mr.Del(waitSchedulerLeaderKey)
	s.tick(context.Background())
	if len(fake.listed) != 1 {
		t.Fatalf("the leader looked %d times, want once", len(fake.listed))
	}
}
