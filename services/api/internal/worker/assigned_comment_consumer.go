package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/Paca-AI/api/internal/events"
)

const (
	assignedCommentConsumerGroup = "api.assigned_comment_trigger"
	assignedCommentReadBlock     = 5 * time.Second
	assignedCommentReadCount     = 100
	// assignedCommentSweepInterval is how often an idle replica looks for
	// batches that came due. An agent's comment window is counted in
	// minutes, so a full minute of slack on top would be visibly late.
	assignedCommentSweepInterval = 15 * time.Second
)

// assignedCommentHandler queues a person's comment for the agents assigned
// to its task and starts the conversations of the batches that came due;
// satisfied by tasksvc.ActivitySvc.
type assignedCommentHandler interface {
	HandleAssignedComment(ctx context.Context, projectID, taskID, commentID, actorMemberID uuid.UUID, content json.RawMessage) (int, error)
	FireDuePendingCommentTriggers(ctx context.Context) (int, error)
}

// assignedCommentPayload is the part of a task comment's stream payload
// (activitysvc.EntityPayload) this consumer needs. Content is the comment's
// block JSON encoded as a string; ActorID is the author's project member id,
// absent on a comment the platform wrote itself.
type assignedCommentPayload struct {
	ID        string `json:"id"`
	TaskID    string `json:"task_id"`
	ProjectID string `json:"project_id"`
	ActorID   string `json:"actor_id"`
	Content   string `json:"content"`
}

// AssignedCommentConsumer lets an agent react to comments on the tasks it
// is assigned to without being @-mentioned (agentdom.Agent's
// AssignedCommentTrigger). It reads task.comment.added off StreamActivities
// through its own consumer group, a peer of the other task listeners there,
// and hands each comment to the handler, which adds it to the pending batch
// of every assigned agent that opted in.
//
// The same loop then starts the conversations of the batches whose window
// has elapsed — right after a read that queued something, so a zero window
// fires at once, and otherwise every assignedCommentSweepInterval. That
// needs no scheduler or leader lock of its own: the handler claims each
// batch atomically, so every replica can sweep and a batch still fires
// once.
type AssignedCommentConsumer struct {
	client        *redis.Client
	handler       assignedCommentHandler
	log           *slog.Logger
	consumerName  string
	reclaim       *streamReclaimer
	sweepInterval time.Duration
	lastSweep     time.Time
	// queued is set by handle when a comment joined a batch, and cleared by
	// the sweep it asks for. Only the run goroutine touches it.
	queued bool
	stopCh chan struct{}
	doneCh chan struct{}
}

// NewAssignedCommentConsumer creates a consumer that is ready to be started.
func NewAssignedCommentConsumer(client *redis.Client, handler assignedCommentHandler, log *slog.Logger) *AssignedCommentConsumer {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = uuid.New().String()
	}
	consumerName := fmt.Sprintf("%s.%s", assignedCommentConsumerGroup, hostname)
	return &AssignedCommentConsumer{
		client:        client,
		handler:       handler,
		log:           log,
		consumerName:  consumerName,
		reclaim:       newStreamReclaimer(client, log, events.StreamActivities, assignedCommentConsumerGroup, consumerName),
		sweepInterval: assignedCommentSweepInterval,
		stopCh:        make(chan struct{}),
		doneCh:        make(chan struct{}),
	}
}

// Start creates the consumer group if needed and reads in the background.
func (c *AssignedCommentConsumer) Start(ctx context.Context) {
	if err := c.ensureGroup(ctx); err != nil {
		c.log.Warn("assigned comment consumer: could not create consumer group, will retry on first read", "err", err)
	}
	go c.run()
}

// ensureGroup starts at "$": a comment posted before this consumer existed
// was never meant to reach an agent, and replaying the whole activity
// stream would start a conversation for every old comment on an assigned
// task.
func (c *AssignedCommentConsumer) ensureGroup(ctx context.Context) error {
	err := c.client.XGroupCreateMkStream(ctx, events.StreamActivities, assignedCommentConsumerGroup, "$").Err()
	if err != nil && err.Error() != "BUSYGROUP Consumer Group name already exists" {
		return err
	}
	return nil
}

// Stop signals the consumer to stop and waits for the goroutine to exit.
func (c *AssignedCommentConsumer) Stop() {
	close(c.stopCh)
	<-c.doneCh
}

func (c *AssignedCommentConsumer) run() {
	defer close(c.doneCh)
	c.log.Info("assigned comment consumer: started", "stream", events.StreamActivities)

	_ = c.read("0", 0) // redeliver anything left unacked by a previous run; errors are logged in read

	for {
		select {
		case <-c.stopCh:
			c.log.Info("assigned comment consumer: stopping")
			return
		default:
		}
		if c.reclaim.due(time.Now()) {
			c.reclaim.run(context.Background(), c.handle)
		}
		// Before the read, so the batches that came due while no replica was
		// running fire on startup rather than after the first read block.
		if c.sweepDue(time.Now()) {
			c.sweep(context.Background())
		}
		if err := c.read(">", assignedCommentReadBlock); err != nil {
			if strings.Contains(err.Error(), "NOGROUP") {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = c.ensureGroup(ctx)
				cancel()
			}
			time.Sleep(2 * time.Second)
		}
	}
}

func (c *AssignedCommentConsumer) read(startID string, block time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), block+5*time.Second)
	defer cancel()
	msgs, err := c.client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group:    assignedCommentConsumerGroup,
		Consumer: c.consumerName,
		Streams:  []string{events.StreamActivities, startID},
		Count:    assignedCommentReadCount,
		Block:    block,
	}).Result()
	if err != nil {
		if err == redis.Nil {
			return nil
		}
		c.log.Error("assigned comment consumer: xreadgroup error", "err", err)
		return err
	}
	for _, stream := range msgs {
		for _, msg := range stream.Messages {
			c.handle(msg)
		}
	}
	return nil
}

func (c *AssignedCommentConsumer) ack(ctx context.Context, id string) {
	if err := c.client.XAck(ctx, events.StreamActivities, assignedCommentConsumerGroup, id).Err(); err != nil {
		c.log.Warn("assigned comment consumer: xack failed", "id", id, "err", err)
	}
}

func (c *AssignedCommentConsumer) handle(msg redis.XMessage) {
	ctx := context.Background()

	if eventType, _ := msg.Values["type"].(string); eventType != events.TopicTaskCommentAdded {
		c.ack(ctx, msg.ID)
		return
	}
	raw, _ := msg.Values["payload"].(string)
	var p assignedCommentPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		c.log.Warn("assigned comment consumer: failed to decode payload", "id", msg.ID, "err", err)
		c.ack(ctx, msg.ID)
		return
	}
	commentID, errComment := uuid.Parse(p.ID)
	taskID, errTask := uuid.Parse(p.TaskID)
	projectID, errProject := uuid.Parse(p.ProjectID)
	// No author means the platform wrote the comment (an automation's
	// add_comment), which never reaches an agent this way.
	actorMemberID, errActor := uuid.Parse(p.ActorID)
	if errComment != nil || errTask != nil || errProject != nil || errActor != nil {
		c.ack(ctx, msg.ID)
		return
	}

	queued, err := c.handler.HandleAssignedComment(ctx, projectID, taskID, commentID, actorMemberID, json.RawMessage(p.Content))
	if err != nil {
		c.log.Error("assigned comment consumer: handle comment", "id", msg.ID, "task_id", taskID, "comment_id", commentID, "err", err)
		// Not acked — the reclaimer redelivers it, then dead-letters it if it
		// keeps failing. Whatever was queued before the error still fires.
		c.queued = c.queued || queued > 0
		return
	}
	c.queued = c.queued || queued > 0
	c.ack(ctx, msg.ID)
}

// sweepDue reports whether the due batches should be fired now: a comment
// was queued since the last sweep, or the interval has passed.
func (c *AssignedCommentConsumer) sweepDue(now time.Time) bool {
	return c.queued || now.Sub(c.lastSweep) >= c.sweepInterval
}

// sweep starts the conversations of every batch whose window has elapsed.
func (c *AssignedCommentConsumer) sweep(ctx context.Context) {
	c.queued = false
	c.lastSweep = time.Now()
	fired, err := c.handler.FireDuePendingCommentTriggers(ctx)
	if err != nil {
		c.log.Error("assigned comment consumer: fire due batches", "fired", fired, "err", err)
		return
	}
	if fired > 0 {
		c.log.Info("assigned comment consumer: fired batches", "count", fired)
	}
}
