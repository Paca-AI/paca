package messaging

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// Publisher writes to the three Valkey destinations a conversation's
// lifecycle needs — see topics.go's doc comments for what each one is
// actually for (verified against services/ai-agent's real Python source,
// not the docs, which conflated StreamAgentEvents with the realtime path).
type Publisher struct {
	client *redis.Client
	// eventStreamMaxLen approximately caps StreamAgentEvents; 0 means
	// unbounded. See WithEventStreamMaxLen.
	eventStreamMaxLen int64
	// statusStreamMaxLen approximately caps StreamAgentConversationStatus;
	// 0 means unbounded. See WithStatusStreamMaxLen.
	statusStreamMaxLen int64
}

// DefaultEventStreamMaxLen is how many entries StreamAgentEvents is
// approximately capped to when a Publisher is built without
// WithEventStreamMaxLen. The stream is an event history: conversation history
// shown in the UI is served from the database, and the only reader is
// services/api's QuestionNotificationConsumer, which reads new entries
// through its own consumer group. Without a cap the stream grows for the
// lifetime of the Valkey instance and, since Valkey holds the whole dataset
// in memory, eventually exhausts it. Tradeoff: a consumer that falls behind
// by more than the cap (for example the API being down during very heavy
// event volume) can have unread entries trimmed; the default leaves ample
// headroom for that.
const DefaultEventStreamMaxLen = 100_000

// DefaultStatusStreamMaxLen is how many entries StreamAgentConversationStatus
// is approximately capped to when a Publisher is built without
// WithStatusStreamMaxLen. The stream records terminal conversation transitions
// consumed by services/api (e.g. automation resume); 50,000 entries provides
// ample headroom for lagging consumer groups while preventing unbounded growth.
const DefaultStatusStreamMaxLen = 50_000

// PublisherOption configures a Publisher.
type PublisherOption func(*Publisher)

// WithEventStreamMaxLen sets the approximate maximum length of
// StreamAgentEvents. Valkey trims in whole macro-nodes (`XADD … MAXLEN ~`),
// so the stream may briefly exceed n by up to one node's worth of entries.
// n <= 0 disables trimming entirely.
func WithEventStreamMaxLen(n int64) PublisherOption {
	return func(p *Publisher) {
		if n < 0 {
			n = 0
		}
		p.eventStreamMaxLen = n
	}
}

// WithStatusStreamMaxLen sets the approximate maximum length of
// StreamAgentConversationStatus. Valkey trims in whole macro-nodes
// (`XADD … MAXLEN ~`), so the stream may briefly exceed n by up to one node's
// worth of entries. n <= 0 disables trimming entirely.
func WithStatusStreamMaxLen(n int64) PublisherOption {
	return func(p *Publisher) {
		if n < 0 {
			n = 0
		}
		p.statusStreamMaxLen = n
	}
}

// NewPublisher builds a Publisher writing through the given Valkey client.
func NewPublisher(client *redis.Client, opts ...PublisherOption) *Publisher {
	p := &Publisher{
		client:             client,
		eventStreamMaxLen:  DefaultEventStreamMaxLen,
		statusStreamMaxLen: DefaultStatusStreamMaxLen,
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// PublishEvent appends one conversation event to the durable
// StreamAgentEvents log. payload should be the raw JSON of the underlying
// update (e.g. an acp.Event's Raw field) — passed through as-is, matching
// how executor.py's _persist_event forwards event.model_dump_json()
// untouched.
func (p *Publisher) PublishEvent(
	ctx context.Context,
	conversationID, projectID uuid.UUID,
	eventType, eventSource string,
	eventIndex int,
	payload []byte,
	status string,
) error {
	fields := map[string]any{
		"conversation_id": conversationID.String(),
		"event_type":      eventType,
		"event_source":    eventSource,
		"event_index":     eventIndex,
		"payload":         string(payload),
		"status":          status,
	}
	if projectID != uuid.Nil {
		fields["project_id"] = projectID.String()
	}

	if err := p.client.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamAgentEvents,
		Values: fields,
		MaxLen: p.eventStreamMaxLen,
		Approx: p.eventStreamMaxLen > 0,
	}).Err(); err != nil {
		return fmt.Errorf("messaging: publish event for conversation %s: %w", conversationID, err)
	}
	return nil
}

// PublishRealtime is the actual live-UI-update path (it replaced the Python
// publish_realtime this mirrored field-for-field). Called both per
// individual conversation event (so the UI streams tool calls/messages as
// they happen) and on every status transition (started/finished/failed/
// paused/stopped).
//
// projectID zero (uuid.Nil) is a global-chat conversation and is omitted
// from the payload entirely, matching Python's `if project_id is not
// None:` — not sent as an empty string. actorAccountID is nil for a
// project-scoped conversation; services/realtime's routeEvent needs at
// least one of project_id/actor_account_id present to know which room to
// fan this out to (see the Python doc comment this mirrors).
//
// conversationID zero (uuid.Nil), unlike projectID, is sent as a literal
// empty string rather than omitted — matching internal/acpbridge's status
// event, the one caller with no real conversation to report
// (publish_realtime's own Python callers pass conversation_id="" for that
// same event; Python's str type has no separate "unset" to omit).
func (p *Publisher) PublishRealtime(
	ctx context.Context,
	projectID uuid.UUID,
	conversationID uuid.UUID,
	eventType string,
	extraPayload map[string]any,
	actorAccountID *uuid.UUID,
) error {
	conversationIDStr := conversationID.String()
	if conversationID == uuid.Nil {
		conversationIDStr = ""
	}
	payload := map[string]any{"conversation_id": conversationIDStr}
	if projectID != uuid.Nil {
		payload["project_id"] = projectID.String()
	}
	if actorAccountID != nil {
		payload["actor_account_id"] = actorAccountID.String()
	}
	for k, v := range extraPayload {
		payload[k] = v
	}

	envelope := map[string]any{"type": eventType, "payload": payload}
	if authz, ok := conversationAuthz(projectID, conversationID, actorAccountID); ok {
		envelope["authz"] = authz
	}
	message, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("messaging: marshal realtime event: %w", err)
	}
	if err := p.client.Publish(ctx, ChannelRealtime, message).Err(); err != nil {
		return fmt.Errorf("messaging: publish realtime event for conversation %s: %w", conversationID, err)
	}
	return nil
}

// conversationAuthz is what IAM must allow before a client sees a project
// conversation's event: conversations:read on that conversation, in the same
// terms the API's events.AuthzFor uses for its own events, so services/realtime
// checks each viewer on the conversation instead of trusting the room. It is
// absent where the event is not a project-shared conversation's: a global
// chat or an owner-private conversation (actor_account_id set) goes to its
// owner's own room, and an event with no project or no conversation (the ACP
// bridge status) has no conversation to check.
func conversationAuthz(projectID, conversationID uuid.UUID, actorAccountID *uuid.UUID) (map[string]string, bool) {
	if projectID == uuid.Nil || conversationID == uuid.Nil || actorAccountID != nil {
		return nil, false
	}
	return map[string]string{
		"action":   "conversations:read",
		"resource": "project/" + projectID.String() + "/conversation/" + conversationID.String(),
	}, true
}

// PublishConversationStatus durably records that conversationID reached a
// terminal status (finished/failed/stopped — never "paused", which isn't
// terminal). Mirrors core/streams.py's publish_conversation_status; see
// StreamAgentConversationStatus's doc comment for who consumes this and
// why it can't just be PublishRealtime's fire-and-forget pub/sub.
func (p *Publisher) PublishConversationStatus(ctx context.Context, conversationID uuid.UUID, status string) error {
	if err := p.client.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamAgentConversationStatus,
		Values: map[string]any{
			"conversation_id": conversationID.String(),
			"status":          status,
		},
		MaxLen: p.statusStreamMaxLen,
		Approx: p.statusStreamMaxLen > 0,
	}).Err(); err != nil {
		return fmt.Errorf("messaging: publish conversation status for %s: %w", conversationID, err)
	}
	return nil
}
