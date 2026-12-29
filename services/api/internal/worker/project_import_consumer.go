package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/Paca-AI/api/internal/events"
	importsvc "github.com/Paca-AI/api/internal/service/importer"
)

const (
	projectImportConsumerGroup = "api.project_imports"
	projectImportReadBlock     = 5 * time.Second
	projectImportReadCount     = 5
	// projectImportRunTimeout bounds one import run. An import saves its
	// progress after every batch, so one that runs out of time is released
	// and continues on its next run.
	projectImportRunTimeout = 6 * time.Hour
	// projectImportStaleInterval is how often imports whose worker died are
	// looked for and queued again.
	projectImportStaleInterval = 5 * time.Minute
)

// projectImportExecutor is the importsvc.Service surface this consumer needs.
type projectImportExecutor interface {
	Execute(ctx context.Context, importID uuid.UUID) error
	RequeueStale(ctx context.Context) (int, error)
}

// ProjectImportConsumer reads queued project imports from
// events.StreamProjectImports and runs them one at a time, and periodically
// queues again the imports whose worker died. Running them serially keeps an
// instance's load on the database and on the source predictable; an import
// is mostly waiting on the source anyway.
type ProjectImportConsumer struct {
	client       *redis.Client
	svc          projectImportExecutor
	log          *slog.Logger
	consumerName string
	stopCh       chan struct{}
	doneCh       chan struct{}
	// baseCtx parents every import run; Stop cancels it so shutdown does not
	// wait out a long import.
	baseCtx    context.Context
	cancelBase context.CancelFunc
}

// NewProjectImportConsumer creates a consumer ready to be started. The
// consumer name is derived from the hostname so it is unique per instance.
func NewProjectImportConsumer(client *redis.Client, svc projectImportExecutor, log *slog.Logger) *ProjectImportConsumer {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = uuid.New().String()
	}
	baseCtx, cancelBase := context.WithCancel(context.Background())
	return &ProjectImportConsumer{
		baseCtx:      baseCtx,
		cancelBase:   cancelBase,
		client:       client,
		svc:          svc,
		log:          log,
		consumerName: fmt.Sprintf("%s.%s", projectImportConsumerGroup, hostname),
		stopCh:       make(chan struct{}),
		doneCh:       make(chan struct{}),
	}
}

// Start creates the consumer group if needed and begins reading in a
// background goroutine. Call Stop to exit cleanly.
func (c *ProjectImportConsumer) Start(ctx context.Context) {
	if err := c.ensureGroup(ctx, "0"); err != nil {
		c.log.Warn("project import consumer: could not create consumer group, will retry on first read", "err", err)
	}
	go c.run()
	go c.staleLoop()
}

// Stop signals the consumer to stop, cancels any import still running (it is
// released, and continues on the next run) and waits for the read loop to
// return.
func (c *ProjectImportConsumer) Stop() {
	close(c.stopCh)
	c.cancelBase()
	<-c.doneCh
}

func (c *ProjectImportConsumer) ensureGroup(ctx context.Context, startID string) error {
	err := c.client.XGroupCreateMkStream(ctx, events.StreamProjectImports, projectImportConsumerGroup, startID).Err()
	if err != nil && err.Error() != "BUSYGROUP Consumer Group name already exists" {
		return err
	}
	return nil
}

func (c *ProjectImportConsumer) run() {
	defer close(c.doneCh)
	c.log.Info("project import consumer: started", "stream", events.StreamProjectImports)

	// Replay messages delivered before a crash but never acked.
	c.processPending(c.baseCtx)

	for {
		select {
		case <-c.stopCh:
			c.log.Info("project import consumer: stopping")
			return
		default:
		}

		ctx, cancel := context.WithTimeout(context.Background(), projectImportReadBlock+time.Second)
		msgs, err := c.client.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    projectImportConsumerGroup,
			Consumer: c.consumerName,
			Streams:  []string{events.StreamProjectImports, ">"},
			Count:    projectImportReadCount,
			Block:    projectImportReadBlock,
		}).Result()
		cancel()

		if err != nil {
			if err == redis.Nil {
				continue
			}
			c.log.Error("project import consumer: xreadgroup error", "err", err)
			if strings.Contains(err.Error(), "NOGROUP") {
				recoverCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				// "0": nothing here is unsafe to replay — Execute only acts on
				// rows still pending, so an already-run import is a no-op.
				if geErr := c.ensureGroup(recoverCtx, "0"); geErr != nil {
					c.log.Warn("project import consumer: failed to recreate consumer group", "err", geErr)
				}
				cancel()
			}
			time.Sleep(2 * time.Second)
			continue
		}

		for _, stream := range msgs {
			for _, msg := range stream.Messages {
				c.handle(msg)
			}
		}
	}
}

// processPending replays messages this consumer was delivered before a crash
// but never acked. It walks the pending list once, advancing past each message
// it has seen: one left unacked on purpose (a failed claim) stays pending for
// the next start but must not be re-read here, or an unreachable database would
// make this loop spin. It stops early on shutdown.
func (c *ProjectImportConsumer) processPending(ctx context.Context) {
	startID := "0"
	for {
		select {
		case <-c.stopCh:
			return
		default:
		}
		msgs, err := c.client.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    projectImportConsumerGroup,
			Consumer: c.consumerName,
			Streams:  []string{events.StreamProjectImports, startID},
			Count:    projectImportReadCount,
		}).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			c.log.Warn("project import consumer: could not read pending messages", "err", err)
			return
		}
		delivered := 0
		for _, stream := range msgs {
			for _, msg := range stream.Messages {
				select {
				case <-c.stopCh:
					return
				default:
				}
				c.handle(msg)
				startID = msg.ID
				delivered++
			}
		}
		if delivered == 0 {
			return
		}
	}
}

// projectImportPayload mirrors what importsvc.Service appends.
type projectImportPayload struct {
	ImportID string `json:"import_id"`
}

// handle runs one import. It acks in every case but one: a failed import is
// recorded on its row (the user sees "failed" and retries it), and a released
// one is queued again by the stale sweep, so redelivering the same message
// would add nothing. The exception is a failed claim, where the row is still
// pending and the message stays in the pending list to be replayed on the
// next start.
func (c *ProjectImportConsumer) handle(msg redis.XMessage) {
	ctx := c.baseCtx
	acknowledge := true
	defer func() {
		if acknowledge {
			// Ack even when shutdown has cancelled ctx.
			c.ack(context.WithoutCancel(ctx), msg.ID)
		}
	}()

	eventType, _ := msg.Values["type"].(string)
	if eventType != events.TopicProjectImportRequested {
		c.log.Warn("project import consumer: unknown event type", "id", msg.ID, "type", eventType)
		return
	}
	raw, ok := msg.Values["payload"].(string)
	if !ok {
		c.log.Warn("project import consumer: message has no payload field", "id", msg.ID)
		return
	}
	var p projectImportPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		c.log.Warn("project import consumer: failed to decode payload", "id", msg.ID, "err", err)
		return
	}
	importID, err := uuid.Parse(p.ImportID)
	if err != nil {
		c.log.Warn("project import consumer: invalid import_id", "id", msg.ID, "import_id", p.ImportID)
		return
	}

	runCtx, cancel := context.WithTimeout(ctx, projectImportRunTimeout)
	defer cancel()
	if err := c.svc.Execute(runCtx, importID); err != nil {
		if errors.Is(err, importsvc.ErrClaim) {
			acknowledge = false
		}
		c.log.Error("project import consumer: import stopped", "import_id", importID, "err", err)
	}
}

func (c *ProjectImportConsumer) ack(ctx context.Context, id string) {
	if err := c.client.XAck(ctx, events.StreamProjectImports, projectImportConsumerGroup, id).Err(); err != nil {
		c.log.Warn("project import consumer: xack failed", "id", id, "err", err)
	}
}

func (c *ProjectImportConsumer) staleLoop() {
	t := time.NewTicker(projectImportStaleInterval)
	defer t.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-t.C:
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			n, err := c.svc.RequeueStale(ctx)
			cancel()
			if err != nil {
				c.log.Warn("project import consumer: stale sweep failed", "err", err)
			} else if n > 0 {
				c.log.Info("project import consumer: queued stalled imports again", "count", n)
			}
		}
	}
}
