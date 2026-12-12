package worker

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	oauthCleanerLeaderKey = "oauth:cleaner:leader"
	oauthCleanerInterval  = time.Hour
	// oauthCleanGrace is how long past expiry a token row is kept, and how
	// old a client must be before it can be dropped as an orphan. A day also
	// keeps a rotated refresh token around for replay detection until well
	// after it could be presented.
	oauthCleanGrace = 24 * time.Hour
	// oauthCleanBatch bounds the rows deleted per statement, and
	// oauthCleanMaxBatches the statements per stage and tick, so a backlog is
	// worked off over several ticks as short transactions.
	oauthCleanBatch      = 1000
	oauthCleanMaxBatches = 20
)

// OAuthPurger removes dead OAuth rows (#906); postgres.OAuthStore implements it.
type OAuthPurger interface {
	// PurgeExpiredOAuthTokens deletes up to limit token rows that expired
	// before the cutoff.
	PurgeExpiredOAuthTokens(ctx context.Context, before time.Time, limit int) (int, error)
	// PurgeOrphanOAuthClients deletes up to limit clients created before the
	// cutoff that hold no token rows.
	PurgeOrphanOAuthClients(ctx context.Context, createdBefore time.Time, limit int) (int, error)
}

// OAuthCleaner is the hourly cleanup of the OAuth server's tables: token rows
// more than a day past their expiry, then the clients that registered more
// than a day ago and hold no grant (which bounds the junk an unauthenticated
// Dynamic Client Registration caller can leave behind). Like the other
// schedulers, only the replica holding a short-lived Redis lock works on a
// given tick. It is only constructed when OAUTH_ENABLED.
type OAuthCleaner struct {
	client   *redis.Client
	purger   OAuthPurger
	interval time.Duration
	log      *slog.Logger
	now      func() time.Time
	stopCh   chan struct{}
	doneCh   chan struct{}
}

// NewOAuthCleaner returns a cleaner that ticks hourly.
func NewOAuthCleaner(client *redis.Client, purger OAuthPurger, log *slog.Logger) *OAuthCleaner {
	return &OAuthCleaner{
		client: client, purger: purger, interval: oauthCleanerInterval, log: log, now: time.Now,
		stopCh: make(chan struct{}), doneCh: make(chan struct{}),
	}
}

// Start begins ticking in a background goroutine.
func (c *OAuthCleaner) Start(_ context.Context) { go c.run() }

// Stop signals the cleaner to stop and waits for it to exit.
func (c *OAuthCleaner) Stop() {
	close(c.stopCh)
	<-c.doneCh
}

func (c *OAuthCleaner) run() {
	defer close(c.doneCh)
	c.log.Info("oauth cleaner: started", "interval", c.interval)
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for {
		select {
		case <-c.stopCh:
			c.log.Info("oauth cleaner: stopping")
			return
		case <-ticker.C:
			c.tick(context.Background())
		}
	}
}

func (c *OAuthCleaner) tick(ctx context.Context) {
	err := c.client.SetArgs(ctx, oauthCleanerLeaderKey, "1", redis.SetArgs{TTL: c.interval / 2, Mode: "NX"}).Err()
	if errors.Is(err, redis.Nil) {
		return // another replica holds the lock this tick
	}
	if err != nil {
		c.log.Warn("oauth cleaner: leader lock error", "err", err)
		return
	}
	cutoff := c.now().Add(-oauthCleanGrace)
	// Tokens first: a client is an orphan only once its token rows are gone.
	tokens, ok := drain(ctx, c.log, "tokens", cutoff, c.purger.PurgeExpiredOAuthTokens)
	if !ok {
		return
	}
	clients, ok := drain(ctx, c.log, "clients", cutoff, c.purger.PurgeOrphanOAuthClients)
	if ok && tokens+clients > 0 {
		c.log.Info("oauth cleaner: removed dead rows", "tokens", tokens, "clients", clients, "before", cutoff)
	}
}

// drain calls purge until a batch comes back short, or the per-tick cap.
func drain(ctx context.Context, log *slog.Logger, what string, cutoff time.Time,
	purge func(context.Context, time.Time, int) (int, error)) (int, bool) {
	total := 0
	for i := 0; i < oauthCleanMaxBatches; i++ {
		n, err := purge(ctx, cutoff, oauthCleanBatch)
		if err != nil {
			log.Error("oauth cleaner: purge", "what", what, "err", err, "removed_before_error", total)
			return total, false
		}
		total += n
		if n < oauthCleanBatch {
			break
		}
	}
	return total, true
}
