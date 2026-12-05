package worker

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	automationRunPurgerLeaderKey = "automations:run_purger:leader"
	automationRunPurgerInterval  = time.Hour
	// automationRunPurgeBatch bounds the runs deleted per statement, so each
	// delete (and the cascade to its steps) stays a short transaction.
	automationRunPurgeBatch = 1000
	// automationRunPurgeMaxBatches bounds one tick. A first run against years
	// of history is worked off over several hours instead of in one long burst.
	automationRunPurgeMaxBatches = 20
)

// ExpiredRunPurger permanently removes finished automation runs that started
// before a cutoff.
type ExpiredRunPurger interface {
	PurgeRunsBefore(ctx context.Context, before time.Time, limit int) (int, error)
}

// AutomationRunPurger deletes automation run history older than the configured
// retention (AUTOMATION_RUN_RETENTION_DAYS). It is only constructed when a
// retention is set: by default run history is kept forever. Like the other
// schedulers, only the replica holding a short-lived Redis lock works on a
// given tick.
type AutomationRunPurger struct {
	client    *redis.Client
	purger    ExpiredRunPurger
	interval  time.Duration
	retention time.Duration
	log       *slog.Logger
	now       func() time.Time
	stopCh    chan struct{}
	doneCh    chan struct{}
}

// NewAutomationRunPurger returns a purger that ticks hourly and removes runs
// older than retention.
func NewAutomationRunPurger(client *redis.Client, purger ExpiredRunPurger, retention time.Duration, log *slog.Logger) *AutomationRunPurger {
	return &AutomationRunPurger{
		client: client, purger: purger, interval: automationRunPurgerInterval,
		retention: retention, log: log, now: time.Now,
		stopCh: make(chan struct{}), doneCh: make(chan struct{}),
	}
}

// Start begins ticking in a background goroutine.
func (p *AutomationRunPurger) Start(_ context.Context) { go p.run() }

// Stop signals the purger to stop and waits for it to exit.
func (p *AutomationRunPurger) Stop() {
	close(p.stopCh)
	<-p.doneCh
}

func (p *AutomationRunPurger) run() {
	defer close(p.doneCh)
	p.log.Info("automation run purger: started", "interval", p.interval, "retention", p.retention)
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopCh:
			p.log.Info("automation run purger: stopping")
			return
		case <-ticker.C:
			p.tick(context.Background())
		}
	}
}

func (p *AutomationRunPurger) tick(ctx context.Context) {
	err := p.client.SetArgs(ctx, automationRunPurgerLeaderKey, "1", redis.SetArgs{TTL: p.interval / 2, Mode: "NX"}).Err()
	if errors.Is(err, redis.Nil) {
		return // another replica holds the lock this tick
	}
	if err != nil {
		p.log.Warn("automation run purger: leader lock error", "err", err)
		return
	}
	before := p.now().Add(-p.retention)
	total := 0
	for i := 0; i < automationRunPurgeMaxBatches; i++ {
		n, err := p.purger.PurgeRunsBefore(ctx, before, automationRunPurgeBatch)
		if err != nil {
			p.log.Error("automation run purger: purge", "err", err, "removed_before_error", total)
			return
		}
		total += n
		if n < automationRunPurgeBatch {
			break
		}
	}
	if total > 0 {
		p.log.Info("automation run purger: removed expired runs", "runs", total, "before", before)
	}
}
