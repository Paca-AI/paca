package worker

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/Paca-AI/api/internal/events"
)

// fakeAssignedCommentHandler records what the consumer hands it.
type fakeAssignedCommentHandler struct {
	queued    int   // returned by HandleAssignedComment
	handleErr error // returned by HandleAssignedComment
	handled   []assignedCommentCall
	sweeps    int
}

type assignedCommentCall struct {
	projectID, taskID, commentID, actorMemberID uuid.UUID
	content                                     string
}

func (f *fakeAssignedCommentHandler) HandleAssignedComment(_ context.Context, projectID, taskID, commentID, actorMemberID uuid.UUID, content json.RawMessage) (int, error) {
	f.handled = append(f.handled, assignedCommentCall{projectID, taskID, commentID, actorMemberID, string(content)})
	return f.queued, f.handleErr
}

func (f *fakeAssignedCommentHandler) FireDuePendingCommentTriggers(context.Context) (int, error) {
	f.sweeps++
	return 0, nil
}

// commentEvent is a task comment's stream entry as events.Fanout writes it.
func commentEvent(t *testing.T, eventType string, payload map[string]any) map[string]any {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"type": eventType, "payload": string(body), "entity_type": string(events.EntityTask)}
}

// assignedCommentFx delivers one stream entry to a consumer group and
// returns the consumer, still holding the entry unacked.
func assignedCommentFx(t *testing.T, h *fakeAssignedCommentHandler, values map[string]any) (*AssignedCommentConsumer, *redis.Client, redis.XMessage) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	if err := client.XGroupCreateMkStream(ctx, events.StreamActivities, assignedCommentConsumerGroup, "0").Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.XAdd(ctx, &redis.XAddArgs{Stream: events.StreamActivities, Values: values}).Err(); err != nil {
		t.Fatal(err)
	}
	res, err := client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: assignedCommentConsumerGroup, Consumer: "c", Streams: []string{events.StreamActivities, ">"}, Count: 1,
	}).Result()
	if err != nil || len(res) == 0 {
		t.Fatalf("read: %v %v", res, err)
	}
	return NewAssignedCommentConsumer(client, h, discardLogger()), client, res[0].Messages[0]
}

func pendingAssignedComments(t *testing.T, client *redis.Client) int64 {
	t.Helper()
	p, err := client.XPending(context.Background(), events.StreamActivities, assignedCommentConsumerGroup).Result()
	if err != nil {
		t.Fatal(err)
	}
	return p.Count
}

func TestAssignedCommentConsumer_ACommentIsHandedOverAndAcked(t *testing.T) {
	commentID, taskID, projectID, actorID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	content := `[{"type":"paragraph","content":[{"type":"text","text":"hello"}]}]`
	h := &fakeAssignedCommentHandler{queued: 1}
	c, client, msg := assignedCommentFx(t, h, commentEvent(t, events.TopicTaskCommentAdded, map[string]any{
		"id": commentID, "task_id": taskID, "project_id": projectID, "actor_id": actorID.String(),
		"activity_type": "comment", "content": content,
	}))

	c.handle(msg)

	want := assignedCommentCall{projectID, taskID, commentID, actorID, content}
	if len(h.handled) != 1 || h.handled[0] != want {
		t.Fatalf("handled %+v, want one call with %+v", h.handled, want)
	}
	if pendingAssignedComments(t, client) != 0 {
		t.Error("a handled comment must be acked")
	}
}

func TestAssignedCommentConsumer_AFailedCommentIsNotAcked(t *testing.T) {
	h := &fakeAssignedCommentHandler{handleErr: errors.New("db down")}
	c, client, msg := assignedCommentFx(t, h, commentEvent(t, events.TopicTaskCommentAdded, map[string]any{
		"id": uuid.New(), "task_id": uuid.New(), "project_id": uuid.New(), "actor_id": uuid.New().String(), "content": "[]",
	}))

	c.handle(msg)

	if len(h.handled) != 1 || pendingAssignedComments(t, client) != 1 {
		t.Fatalf("handled=%d pending=%d; a failed comment must stay pending so the reclaimer retries it", len(h.handled), pendingAssignedComments(t, client))
	}
}

func TestAssignedCommentConsumer_OtherEntriesAreAckedUntouched(t *testing.T) {
	ids := func() map[string]any {
		return map[string]any{"id": uuid.New(), "task_id": uuid.New(), "project_id": uuid.New(), "content": "[]"}
	}
	withActor := ids()
	withActor["actor_id"] = uuid.New().String()
	cases := map[string]map[string]any{
		"another topic":            commentEvent(t, "task.updated", withActor),
		"an edited comment":        commentEvent(t, events.TopicTaskCommentUpdated, withActor),
		"a comment with no author": commentEvent(t, events.TopicTaskCommentAdded, ids()),
		"an undecodable payload":   {"type": events.TopicTaskCommentAdded, "payload": "{"},
	}
	for name, values := range cases {
		h := &fakeAssignedCommentHandler{}
		c, client, msg := assignedCommentFx(t, h, values)

		c.handle(msg)

		if len(h.handled) != 0 || pendingAssignedComments(t, client) != 0 {
			t.Errorf("%s: handled=%d pending=%d; it must be acked without reaching the handler", name, len(h.handled), pendingAssignedComments(t, client))
		}
	}
}

func TestAssignedCommentConsumer_SweepsAfterQueueingAndOnTheInterval(t *testing.T) {
	h := &fakeAssignedCommentHandler{queued: 1}
	c, _, msg := assignedCommentFx(t, h, commentEvent(t, events.TopicTaskCommentAdded, map[string]any{
		"id": uuid.New(), "task_id": uuid.New(), "project_id": uuid.New(), "actor_id": uuid.New().String(), "content": "[]",
	}))
	now := time.Now()
	c.lastSweep = now

	if c.sweepDue(now) {
		t.Fatal("nothing was queued and the interval has not passed: no sweep is due")
	}

	// A comment that joined a batch asks for a sweep right away, so a zero
	// window does not wait for the interval.
	c.handle(msg)
	if !c.sweepDue(now) {
		t.Fatal("a queued comment must make a sweep due")
	}
	c.sweep(context.Background())
	if h.sweeps != 1 || c.sweepDue(c.lastSweep) {
		t.Fatalf("sweeps=%d; the sweep must run once and clear the request", h.sweeps)
	}

	if !c.sweepDue(c.lastSweep.Add(c.sweepInterval)) {
		t.Error("an idle consumer must sweep again once the interval has passed")
	}
}

func TestAssignedCommentConsumer_RunHandlesNewCommentsAndSweeps(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	handled := make(chan struct{}, 1)
	h := &notifyingAssignedCommentHandler{handled: handled}
	c := NewAssignedCommentConsumer(client, h, discardLogger())
	c.Start(context.Background())
	t.Cleanup(c.Stop)

	// Posted after the group exists: the group starts at "$".
	if err := client.XAdd(context.Background(), &redis.XAddArgs{Stream: events.StreamActivities, Values: commentEvent(t, events.TopicTaskCommentAdded, map[string]any{
		"id": uuid.New(), "task_id": uuid.New(), "project_id": uuid.New(), "actor_id": uuid.New().String(), "content": "[]",
	})}).Err(); err != nil {
		t.Fatal(err)
	}

	select {
	case <-handled:
	case <-time.After(10 * time.Second):
		t.Fatal("the running consumer never handled the comment")
	}
}

// notifyingAssignedCommentHandler signals the first comment it is handed.
// It is called from the consumer's goroutine, so it shares nothing with the
// test but the channel.
type notifyingAssignedCommentHandler struct {
	handled chan struct{}
}

func (h *notifyingAssignedCommentHandler) HandleAssignedComment(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, json.RawMessage) (int, error) {
	select {
	case h.handled <- struct{}{}:
	default:
	}
	return 0, nil
}

func (h *notifyingAssignedCommentHandler) FireDuePendingCommentTriggers(context.Context) (int, error) {
	return 0, nil
}
