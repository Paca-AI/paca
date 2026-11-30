package worker

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	assignedCommentSchedulerLeaderKey = "agent:assigned_comment_scheduler:leader"
	// assignedCommentSchedulerInterval matches WaitScheduler's: an agent's
	// comment window is a couple of minutes by default, so a full minute
	// of slack on top would be visibly late.
	assignedCommentSchedulerInterval = 15 * time.Second
)

// assignedCommentFirer starts the conversations for every pending
// assigned-comment batch whose window has elapsed; satisfied by
// tasksvc.ActivitySvc.
type assignedCommentFirer interface {
	FireDuePendingCommentTriggers(ctx context.Context, proceed func() bool) (int, error)
}

// AssignedCommentScheduler periodically fires the assigned-comment batches
// (agent_pending_comment_triggers, see agentdom.PendingCommentTrigger)
// whose window has elapsed. Same leader-lock/ticker shape as WaitScheduler,
// including the per-acquisition token renewed before every batch: a tick
// can start many conversations and outlive the lock's TTL, and a holder
// that lost the lock must stop instead of racing the replica that took it.
// The lock only keeps replicas from doing the same work twice; what makes a
// batch fire at most once is the firer's atomic claim of each row.
type AssignedCommentScheduler struct {
	client    *redis.Client
	firer     assignedCommentFirer
	interval  time.Duration
	leaderKey string
	log       *slog.Logger
	stopCh    chan struct{}
	doneCh    chan struct{}
}

// NewAssignedCommentScheduler creates a scheduler that fires due batches
// through firer.
func NewAssignedCommentScheduler(client *redis.Client, firer assignedCommentFirer, log *slog.Logger) *AssignedCommentScheduler {
	return &AssignedCommentScheduler{
		client:    client,
		firer:     firer,
		interval:  assignedCommentSchedulerInterval,
		leaderKey: assignedCommentSchedulerLeaderKey,
		log:       log,
		stopCh:    make(chan struct{}),
		doneCh:    make(chan struct{}),
	}
}

// WithInterval overrides the poll interval (tests).
func (s *AssignedCommentScheduler) WithInterval(d time.Duration) *AssignedCommentScheduler {
	s.interval = d
	return s
}

// WithLeaderKey overrides the Valkey leader-lock key — see
// DueDateScheduler.WithLeaderKey.
func (s *AssignedCommentScheduler) WithLeaderKey(key string) *AssignedCommentScheduler {
	s.leaderKey = key
	return s
}

// Start begins polling in a background goroutine, stopping cleanly if
// either ctx is canceled or Stop is called explicitly.
func (s *AssignedCommentScheduler) Start(ctx context.Context) {
	go s.run(ctx)
}

// Stop signals the scheduler to stop and waits for the goroutine to exit.
func (s *AssignedCommentScheduler) Stop() {
	close(s.stopCh)
	<-s.doneCh
}

func (s *AssignedCommentScheduler) run(ctx context.Context) {
	defer close(s.doneCh)
	s.log.Info("assigned comment scheduler: started", "interval", s.interval)

	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			s.log.Info("assigned comment scheduler: stopping")
			return
		case <-ctx.Done():
			s.log.Info("assigned comment scheduler: stopping (context canceled)")
			return
		case <-ticker.C:
			s.tick(ctx)
		}
	}
}

func (s *AssignedCommentScheduler) tick(ctx context.Context) {
	token := uuid.New().String()
	err := s.client.SetArgs(ctx, s.leaderKey, token, redis.SetArgs{TTL: s.interval * 2, Mode: "NX"}).Err()
	if errors.Is(err, redis.Nil) {
		return // another replica holds the lock this tick
	}
	if err != nil {
		s.log.Warn("assigned comment scheduler: leader lock error", "err", err)
		return
	}
	defer func() {
		if err := releaseLockScript.Run(ctx, s.client, []string{s.leaderKey}, token).Err(); err != nil {
			s.log.Warn("assigned comment scheduler: release leader lock", "err", err)
		}
	}()

	fired, err := s.firer.FireDuePendingCommentTriggers(ctx, func() bool {
		n, err := renewLockScript.Run(ctx, s.client, []string{s.leaderKey}, token, (s.interval * 2).Milliseconds()).Int()
		if err != nil {
			s.log.Warn("assigned comment scheduler: renew leader lock", "err", err)
			return false
		}
		if n == 0 {
			s.log.Warn("assigned comment scheduler: lost leader lock mid-tick, stopping early")
		}
		return n != 0
	})
	if err != nil {
		s.log.Error("assigned comment scheduler: fire due batches", "fired", fired, "err", err)
		return
	}
	if fired > 0 {
		s.log.Info("assigned comment scheduler: fired batches", "count", fired)
	}
}
