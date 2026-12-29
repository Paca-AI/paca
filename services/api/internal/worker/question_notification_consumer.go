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

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	"github.com/Paca-AI/api/internal/events"
)

const (
	questionConsumerGroup = "api.question_notifier"
	questionReadBlock     = 5 * time.Second
	questionReadCount     = 100

	// The ask_user_question MCP tool (apps/mcp/src/tools/ask-tools.ts) answers
	// a chat question with this text followed by a ```paca-ask block carrying
	// the question — present in the tool call's result whatever the agent
	// runtime does with the call's own input, so it is what is matched.
	askResultPrefix = "Question shown to the user"
	askResultFence  = "```paca-ask"

	// maxActionRunes cuts what a permission request is about: some agents put
	// the whole command in its title.
	maxActionRunes = 200
)

type questionConversationFinder interface {
	FindConversationByID(ctx context.Context, id uuid.UUID) (*agentdom.AgentConversation, error)
	FindAgentByID(ctx context.Context, id uuid.UUID) (*agentdom.Agent, error)
	FindPermissionRequest(ctx context.Context, conversationID uuid.UUID, requestID string) (*agentdom.PermissionRequest, error)
}

// QuestionNotificationConsumer watches the conversation event stream for what
// waits for the conversation's owner, and notifies them: an agent's
// ask_user_question result, and the permission requests of an acp agent whose
// auto-approve is off. The notification of a permission request is marked read
// once the request is closed. It reads StreamAgentEvents through its own
// consumer group (the realtime service has another), starting from new events
// only.
type QuestionNotificationConsumer struct {
	client          *redis.Client
	repo            questionConversationFinder
	memberRepo      memberReader
	notificationSvc notificationdom.Service
	log             *slog.Logger
	consumerName    string
	reclaim         *streamReclaimer
	stopCh          chan struct{}
	doneCh          chan struct{}
}

// NewQuestionNotificationConsumer creates a consumer that is ready to be started.
func NewQuestionNotificationConsumer(client *redis.Client, repo questionConversationFinder, memberRepo memberReader, notificationSvc notificationdom.Service, log *slog.Logger) *QuestionNotificationConsumer {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = uuid.New().String()
	}
	consumerName := fmt.Sprintf("%s.%s", questionConsumerGroup, hostname)
	return &QuestionNotificationConsumer{
		client:          client,
		repo:            repo,
		memberRepo:      memberRepo,
		notificationSvc: notificationSvc,
		log:             log,
		consumerName:    consumerName,
		reclaim:         newStreamReclaimer(client, log, events.StreamAgentEvents, questionConsumerGroup, consumerName),
		stopCh:          make(chan struct{}),
		doneCh:          make(chan struct{}),
	}
}

// Start creates the consumer group if needed and reads in the background.
func (c *QuestionNotificationConsumer) Start(ctx context.Context) {
	if err := c.ensureGroup(ctx); err != nil {
		c.log.Warn("question notification consumer: could not create consumer group, will retry on first read", "err", err)
	}
	go c.run()
}

// ensureGroup starts at "$": a question asked before this consumer existed is
// not worth notifying about after the fact, and replaying the whole event
// stream would be expensive.
func (c *QuestionNotificationConsumer) ensureGroup(ctx context.Context) error {
	err := c.client.XGroupCreateMkStream(ctx, events.StreamAgentEvents, questionConsumerGroup, "$").Err()
	if err != nil && err.Error() != "BUSYGROUP Consumer Group name already exists" {
		return err
	}
	return nil
}

// Stop signals the consumer to stop and waits for the goroutine to exit.
func (c *QuestionNotificationConsumer) Stop() {
	close(c.stopCh)
	<-c.doneCh
}

func (c *QuestionNotificationConsumer) run() {
	defer close(c.doneCh)
	c.log.Info("question notification consumer: started", "stream", events.StreamAgentEvents)

	_ = c.read("0", 0) // redeliver anything left unacked by a previous run; errors are logged in read

	for {
		select {
		case <-c.stopCh:
			c.log.Info("question notification consumer: stopping")
			return
		default:
		}
		if c.reclaim.due(time.Now()) {
			c.reclaim.run(context.Background(), c.handle)
		}
		if err := c.read(">", questionReadBlock); err != nil {
			if strings.Contains(err.Error(), "NOGROUP") {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = c.ensureGroup(ctx)
				cancel()
			}
			time.Sleep(2 * time.Second)
		}
	}
}

func (c *QuestionNotificationConsumer) read(startID string, block time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), block+5*time.Second)
	defer cancel()
	msgs, err := c.client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group:    questionConsumerGroup,
		Consumer: c.consumerName,
		Streams:  []string{events.StreamAgentEvents, startID},
		Count:    questionReadCount,
		Block:    block,
	}).Result()
	if err != nil {
		if err == redis.Nil {
			return nil
		}
		c.log.Error("question notification consumer: xreadgroup error", "err", err)
		return err
	}
	for _, stream := range msgs {
		for _, msg := range stream.Messages {
			c.handle(msg)
		}
	}
	return nil
}

func (c *QuestionNotificationConsumer) ack(ctx context.Context, id string) {
	if err := c.client.XAck(ctx, events.StreamAgentEvents, questionConsumerGroup, id).Err(); err != nil {
		c.log.Warn("question notification consumer: xack failed", "id", id, "err", err)
	}
}

// isAskQuestionResult reports whether an event is the result of an
// ask_user_question call. Checked on the raw payload so the common case (any
// other event) costs two substring scans and no JSON decoding.
func isAskQuestionResult(eventType, payload string) bool {
	return eventType == "tool_call_update" &&
		strings.Contains(payload, askResultPrefix) &&
		strings.Contains(payload, askResultFence)
}

// askedQuestion returns the question in an ask_user_question result, or "" when
// it can't be read. The text holding the paca-ask block sits at a different
// depth depending on the agent runtime, so every string in the payload is
// looked at.
func askedQuestion(payload string) string {
	var root any
	if err := json.Unmarshal([]byte(payload), &root); err != nil {
		return ""
	}
	return findAskedQuestion(root)
}

func findAskedQuestion(v any) string {
	switch v := v.(type) {
	case string:
		_, block, found := strings.Cut(v, askResultFence)
		if !found {
			return ""
		}
		var ask struct {
			Question string `json:"question"`
		}
		// A Decoder stops after the JSON value, so the closing fence (and any
		// backticks inside the question) need no handling.
		if err := json.NewDecoder(strings.NewReader(block)).Decode(&ask); err != nil {
			return ""
		}
		return strings.TrimSpace(ask.Question)
	case []any:
		for _, item := range v {
			if q := findAskedQuestion(item); q != "" {
				return q
			}
		}
	case map[string]any:
		for _, item := range v {
			if q := findAskedQuestion(item); q != "" {
				return q
			}
		}
	}
	return ""
}

// permissionRequest reads a permission_request or permission_resolved event:
// the request's id and, while it is asked, what the agent wants to do.
func permissionRequest(payload string) (id, action string) {
	var p struct {
		RequestID string `json:"requestId"`
		ToolCall  struct {
			Title string `json:"title"`
		} `json:"toolCall"`
	}
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return "", ""
	}
	action = strings.TrimSpace(p.ToolCall.Title)
	if r := []rune(action); len(r) > maxActionRunes {
		action = string(r[:maxActionRunes]) + "…"
	}
	return p.RequestID, action
}

func (c *QuestionNotificationConsumer) handle(msg redis.XMessage) {
	ctx := context.Background()

	eventType, _ := msg.Values["event_type"].(string)
	payload, _ := msg.Values["payload"].(string)
	question, requestID := "", ""
	switch {
	case isAskQuestionResult(eventType, payload):
		question = askedQuestion(payload)
	case eventType == "permission_request" || eventType == "permission_resolved":
		if requestID, question = permissionRequest(payload); requestID == "" {
			c.ack(ctx, msg.ID)
			return
		}
	default:
		c.ack(ctx, msg.ID)
		return
	}
	convID, err := uuid.Parse(fmt.Sprint(msg.Values["conversation_id"]))
	if err != nil {
		c.ack(ctx, msg.ID)
		return
	}
	conv, err := c.repo.FindConversationByID(ctx, convID)
	if err != nil {
		c.log.Error("question notification consumer: find conversation", "conversation_id", convID, "err", err)
		return // not acked — the reclaimer redelivers it, then dead-letters it if it keeps failing
	}

	recipient := c.owner(ctx, conv)
	if recipient == uuid.Nil {
		c.ack(ctx, msg.ID)
		return
	}
	switch {
	case eventType == "permission_resolved":
		// Answered, by anyone, or cancelled: nothing waits for the owner any more.
		err = c.markRead(ctx, conv.ID, requestID, recipient)
	case requestID != "":
		err = c.notifyRequest(ctx, conv, recipient, requestID, question)
	default:
		err = c.notify(ctx, conv, recipient, uuid.Nil, question)
	}
	if err != nil {
		// Not acked: the reclaimer redelivers it and dead-letters it if it keeps
		// failing, instead of dropping a question the owner never hears about.
		c.log.Error("question notification consumer: notify", "conversation_id", convID, "event_type", eventType, "err", err)
		return
	}
	c.ack(ctx, msg.ID)
}

// notifyRequest tells the owner about a permission request. One that is closed
// by now, because the event is read late or once more, is not announced.
func (c *QuestionNotificationConsumer) notifyRequest(ctx context.Context, conv *agentdom.AgentConversation, recipient uuid.UUID, requestID, action string) error {
	closed, err := c.requestClosed(ctx, conv.ID, requestID)
	if err == nil && !closed {
		if err := c.notify(ctx, conv, recipient, notificationdom.PermissionRequestNotificationID(conv.ID, requestID), action); err != nil {
			return err
		}
		// Another replica may have handled its end in between, and found no
		// notification to mark read.
		closed, err = c.requestClosed(ctx, conv.ID, requestID)
	}
	if err != nil || !closed {
		return err
	}
	return c.markRead(ctx, conv.ID, requestID, recipient)
}

func (c *QuestionNotificationConsumer) markRead(ctx context.Context, conversationID uuid.UUID, requestID string, recipient uuid.UUID) error {
	err := c.notificationSvc.MarkAsRead(ctx, notificationdom.PermissionRequestNotificationID(conversationID, requestID), recipient)
	if errors.Is(err, notificationdom.ErrNotificationNotFound) {
		return nil
	}
	return err
}

// requestClosed reports whether a permission request was answered or cancelled.
func (c *QuestionNotificationConsumer) requestClosed(ctx context.Context, conversationID uuid.UUID, requestID string) (bool, error) {
	req, err := c.repo.FindPermissionRequest(ctx, conversationID, requestID)
	if errors.Is(err, agentdom.ErrPermissionRequestNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return req.Resolved, nil
}

// owner is the account of the person the conversation belongs to, or uuid.Nil
// for a run that no person started.
func (c *QuestionNotificationConsumer) owner(ctx context.Context, conv *agentdom.AgentConversation) uuid.UUID {
	switch {
	case conv.ActorAccountID != nil:
		return *conv.ActorAccountID
	case conv.TriggeredByMemberID != nil && c.memberRepo != nil:
		if m, err := c.memberRepo.FindMemberByID(ctx, *conv.TriggeredByMemberID); err == nil {
			return m.AccountID
		}
	}
	return uuid.Nil
}

func (c *QuestionNotificationConsumer) notify(ctx context.Context, conv *agentdom.AgentConversation, recipient, id uuid.UUID, question string) error {
	// The name and title only describe the question to plugins, so a missing
	// one doesn't hold the notification back.
	agentName, title := "", ""
	if agent, err := c.repo.FindAgentByID(ctx, conv.AgentID); err == nil {
		agentName = agent.Name
	}
	if conv.Title != nil {
		title = *conv.Title
	}
	return c.notificationSvc.NotifyQuestion(ctx, notificationdom.NotifyQuestionInput{
		ID:                 id,
		ConversationID:     conv.ID,
		ProjectID:          conv.ProjectID,
		AgentID:            conv.AgentID,
		RecipientAccountID: recipient,
		AgentName:          agentName,
		ConversationTitle:  title,
		Question:           question,
	})
}
