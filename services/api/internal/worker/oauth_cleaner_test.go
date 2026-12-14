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

type oauthCall struct {
	what   string // "tokens" or "clients"
	cutoff time.Time
	limit  int
}

// fakeOAuthPurger "deletes" the scripted number of rows per call, per stage.
type fakeOAuthPurger struct {
	tokens, clients []int
	err             error
	calls           []oauthCall
}

func (f *fakeOAuthPurger) next(what string, script *[]int, cutoff time.Time, limit int) (int, error) {
	f.calls = append(f.calls, oauthCall{what, cutoff, limit})
	if f.err != nil {
		return 0, f.err
	}
	if len(*script) == 0 {
		return 0, nil
	}
	n := (*script)[0]
	*script = (*script)[1:]
	return n, nil
}

func (f *fakeOAuthPurger) PurgeExpiredOAuthTokens(_ context.Context, before time.Time, limit int) (int, error) {
	return f.next("tokens", &f.tokens, before, limit)
}

func (f *fakeOAuthPurger) PurgeOrphanOAuthClients(_ context.Context, createdBefore time.Time, limit int) (int, error) {
	return f.next("clients", &f.clients, createdBefore, limit)
}

func newTestOAuthCleaner(t *testing.T, fake *fakeOAuthPurger) (*OAuthCleaner, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return NewOAuthCleaner(client, fake, slog.New(slog.NewTextHandler(io.Discard, nil))), mr
}

func TestOAuthCleaner_RunsHourlyAndUsesTheCutoffsFromTheClock(t *testing.T) {
	fake := &fakeOAuthPurger{}
	c, mr := newTestOAuthCleaner(t, fake)
	if c.interval != time.Hour {
		t.Errorf("interval = %v, want hourly", c.interval)
	}
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	c.tick(context.Background())

	// Expired tokens first: clients only become orphans once their tokens go.
	if len(fake.calls) != 2 || fake.calls[0].what != "tokens" || fake.calls[1].what != "clients" {
		t.Fatalf("calls = %+v, want tokens then clients", fake.calls)
	}
	want := now.Add(-24 * time.Hour)
	for _, call := range fake.calls {
		if !call.cutoff.Equal(want) || call.limit != oauthCleanBatch {
			t.Errorf("%s: cutoff %v limit %d, want %v and %d", call.what, call.cutoff, call.limit, want, oauthCleanBatch)
		}
	}

	// A day later the cutoff has moved with the clock.
	fake.calls = nil
	now = now.Add(24 * time.Hour)
	mr.FastForward(time.Hour) // the previous tick's leader lock has expired
	c.tick(context.Background())
	if !fake.calls[0].cutoff.Equal(now.Add(-24 * time.Hour)) {
		t.Errorf("cutoff after a day = %v, want %v", fake.calls[0].cutoff, now.Add(-24*time.Hour))
	}
}

func TestOAuthCleaner_DrainsFullBatchesUpToTheTickCap(t *testing.T) {
	fake := &fakeOAuthPurger{tokens: []int{oauthCleanBatch, oauthCleanBatch, 3}, clients: []int{oauthCleanBatch, 1}}
	c, _ := newTestOAuthCleaner(t, fake)

	c.tick(context.Background())

	var tokens, clients int
	for _, call := range fake.calls {
		if call.what == "tokens" {
			tokens++
		} else {
			clients++
		}
	}
	if tokens != 3 || clients != 2 {
		t.Fatalf("calls: tokens %d clients %d, want 3 and 2 (full batches repeat, a short one stops)", tokens, clients)
	}

	endless := make([]int, oauthCleanMaxBatches*2)
	for i := range endless {
		endless[i] = oauthCleanBatch
	}
	fake = &fakeOAuthPurger{tokens: endless}
	c, _ = newTestOAuthCleaner(t, fake)
	c.tick(context.Background())
	if n := len(fake.calls); n < oauthCleanMaxBatches || n > oauthCleanMaxBatches+1 {
		t.Fatalf("calls = %d, want the per-tick cap %d on the token stage (plus one client call)", n, oauthCleanMaxBatches)
	}
}

func TestOAuthCleaner_SkipsTheTickWhenAnotherReplicaHoldsTheLock(t *testing.T) {
	fake := &fakeOAuthPurger{}
	c, mr := newTestOAuthCleaner(t, fake)
	if err := mr.Set(oauthCleanerLeaderKey, "1"); err != nil {
		t.Fatal(err)
	}

	c.tick(context.Background())

	if len(fake.calls) != 0 {
		t.Fatalf("calls = %+v, want none while the lock is held elsewhere", fake.calls)
	}
}

func TestOAuthCleaner_ErrorStopsTheTickWithoutRetrying(t *testing.T) {
	fake := &fakeOAuthPurger{err: errors.New("db down")}
	c, _ := newTestOAuthCleaner(t, fake)

	c.tick(context.Background())

	if len(fake.calls) != 1 {
		t.Fatalf("calls = %+v, want exactly one failed attempt", fake.calls)
	}
}
