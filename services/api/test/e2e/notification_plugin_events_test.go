package e2e_test

import (
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/messaging"
	pgRepo "github.com/Paca-AI/api/internal/repository/postgres"
	notificationsvc "github.com/Paca-AI/api/internal/service/notification"
	"github.com/Paca-AI/api/internal/worker"
)

// notifyPublicURL is the public URL the links in plugin events start with.
const notifyPublicURL = "https://paca.example"

// newPluginPublishingNotifier is the notification service wired as bootstrap
// does, so its plugin events land on the real stream.
func newPluginPublishingNotifier(env *e2eEnv, log *slog.Logger) *notificationsvc.Svc {
	return notificationsvc.New(pgRepo.NewNotificationRepository(env.db), env.projectRepo, messaging.NewPublisher(env.redisClient, log)).
		WithEventPublishing(env.userRepo, notifyPublicURL).
		WithTitleLookup(env.taskRepo, nil)
}

// assertPluginNotification waits for the plugin events addressed to recipient
// and requires exactly one, on topic, with the given fields. The stream is
// shared by every test, so only the recipient's own events are looked at.
func assertPluginNotification(t *testing.T, env *e2eEnv, recipient uuid.UUID, topic string, want map[string]string) {
	t.Helper()
	type event struct {
		topic   string
		payload map[string]string
	}
	var got []event
	waitFor(t, 20*time.Second, topic+" plugin event", func() bool {
		got = nil
		entries, err := env.redisClient.XRange(env.ctx, events.StreamPluginEvents, "-", "+").Result()
		if err != nil {
			return false
		}
		for _, e := range entries {
			raw, _ := e.Values["payload"].(string)
			var payload map[string]string
			// Other events hold values that are not strings; they are not ours.
			if json.Unmarshal([]byte(raw), &payload) != nil || payload["recipient_account_id"] != recipient.String() {
				continue
			}
			typ, _ := e.Values["type"].(string)
			got = append(got, event{typ, payload})
		}
		return len(got) > 0
	})
	if len(got) != 1 || got[0].topic != topic {
		t.Fatalf("expected one %s event, got %+v", topic, got)
	}
	for key, value := range want {
		if actual, ok := got[0].payload[key]; !ok || actual != value {
			t.Errorf("%s = %q (present: %v), want %q", key, actual, ok, value)
		}
	}
}

// An agent's ask_user_question result on the conversation event stream tells
// plugins who was asked, by which agent, what, and where to answer.
func TestE2EQuestionNotification_ReachesThePluginStream(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)
	_, _, projID, agentID, memberID := seedConversationFixture(t, env)
	conversationID := createConversationAt(t, env, projID, agentID, memberID, "running", time.Now())
	owner, err := env.projectRepo.FindMemberByID(env.ctx, memberID)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := env.agentRepo.FindAgentByID(env.ctx, agentID)
	if err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	consumer := worker.NewQuestionNotificationConsumer(env.redisClient, env.agentRepo, env.projectRepo, newPluginPublishingNotifier(env, log), log)
	consumer.Start(env.ctx)
	t.Cleanup(consumer.Stop)

	// The text apps/mcp's ask_user_question tool answers with, in the ACP
	// update agent-runner forwards.
	payload, err := json.Marshal(map[string]any{
		"sessionUpdate": "tool_call_update", "status": "completed",
		"content": []any{map[string]any{"type": "content", "content": map[string]any{
			"type": "text",
			"text": "Question shown to the user. Stop now and wait: their choice will arrive as their next message.\n\n```paca-ask\n" +
				`{"type":"paca-ask-question","question":"Which color?","options":[{"label":"Red"}],"multiSelect":false}` + "\n```",
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.redisClient.XAdd(env.ctx, &redis.XAddArgs{Stream: events.StreamAgentEvents, Values: map[string]any{
		"event_type": "tool_call_update", "conversation_id": conversationID, "payload": string(payload),
	}}).Err(); err != nil {
		t.Fatal(err)
	}

	assertPluginNotification(t, env, owner.AccountID, events.TopicNotificationQuestion, map[string]string{
		"recipient_name": owner.FullName,
		"actor_name":     agent.Name,
		"entity_title":   "", // not titled yet
		"message":        "Which color?",
		"link_url":       notifyPublicURL + "/projects/" + projID + "/conversations/" + conversationID,
	})
}

// A permission request of an agent reaches the conversation's owner like a
// question, once however often the event is read, and is off their unread list
// as soon as the request is closed.
//
// Not parallel: every QuestionNotificationConsumer reads through one consumer
// group, so another test's would take some of these events.
func TestE2EPermissionRequestNotification_LastsAsLongAsTheRequest(t *testing.T) {
	env := newE2EEnv(t)
	_, _, projID, agentID, memberID := seedConversationFixture(t, env)
	conversationID := createConversationAt(t, env, projID, agentID, memberID, "running", time.Now())
	owner, err := env.projectRepo.FindMemberByID(env.ctx, memberID)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	svc := newPluginPublishingNotifier(env, log)
	consumer := worker.NewQuestionNotificationConsumer(env.redisClient, env.agentRepo, env.projectRepo, svc, log)
	consumer.Start(env.ctx)
	t.Cleanup(consumer.Stop)

	send := func(eventType, payload string) {
		t.Helper()
		if err := env.redisClient.XAdd(env.ctx, &redis.XAddArgs{Stream: events.StreamAgentEvents, Values: map[string]any{
			"event_type": eventType, "conversation_id": conversationID, "payload": payload,
		}}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	// list returns the owner's notifications and how many are unread.
	list := func() (all []*notificationdom.Notification, unread int64) {
		t.Helper()
		all, _, err := svc.ListNotifications(env.ctx, owner.AccountID, 10, nil)
		if err != nil {
			t.Fatal(err)
		}
		if unread, err = svc.UnreadCount(env.ctx, owner.AccountID); err != nil {
			t.Fatal(err)
		}
		return all, unread
	}

	send("permission_request", `{"requestId":"r1","toolCall":{"toolCallId":"c1","title":"Remove the old build"},"options":[]}`)
	assertPluginNotification(t, env, owner.AccountID, events.TopicNotificationQuestion, map[string]string{
		"message":  "Remove the old build",
		"link_url": notifyPublicURL + "/projects/" + projID + "/conversations/" + conversationID,
	})
	all, unread := list()
	if len(all) != 1 || unread != 1 || all[0].Type != notificationdom.NotificationTypeQuestion || all[0].ConversationID.String() != conversationID {
		t.Fatalf("notifications %+v (%d unread), want one unread question about the conversation", all, unread)
	}

	if err := svc.NotifyQuestion(env.ctx, notificationdom.NotifyQuestionInput{
		ID: all[0].ID, ConversationID: *all[0].ConversationID, ProjectID: all[0].ProjectID, AgentID: agentID, RecipientAccountID: owner.AccountID,
	}); err != nil {
		t.Fatalf("the same request once more: %v", err)
	}
	// It is not sent again either.
	assertPluginNotification(t, env, owner.AccountID, events.TopicNotificationQuestion, nil)
	send("permission_request", `{"requestId":"r2","toolCall":{"title":"Push the branch"}}`)
	send("permission_resolved", `{"requestId":"r1","outcome":"selected","optionId":"no"}`)
	waitFor(t, 20*time.Second, "the first request's notification to be read", func() bool {
		all, unread := list()
		return len(all) == 2 && unread == 1
	})
	all, _ = list()
	for _, n := range all {
		closed := n.ID == notificationdom.PermissionRequestNotificationID(*n.ConversationID, "r1")
		if closed != (n.ReadAt != nil) {
			t.Errorf("notification %s: read at %v, want only the closed request's one read", n.ID, n.ReadAt)
		}
	}
}

// An agent that an automation started has no person behind its conversation. Its
// request goes to whoever made the automation, and is off their unread list
// once it is closed, also when the run ended first.
//
// Not parallel, like the test above.
func TestE2EPermissionRequestNotification_OfAnAutomationGoesToWhoMadeIt(t *testing.T) {
	env := newE2EEnv(t)
	startAutomationConsumer(t, env)
	_, _, projID, automationID, _, _, conversationID := setupTriggerAIAgentPauseFixture(t, env, "automation-asks")
	automation, err := env.automationRepo.FindAutomationByID(env.ctx, uuid.MustParse(automationID))
	if err != nil {
		t.Fatal(err)
	}
	maker, err := env.projectRepo.FindMemberByID(env.ctx, *automation.CreatedBy)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	svc := newPluginPublishingNotifier(env, log)
	consumer := worker.NewQuestionNotificationConsumer(env.redisClient, env.agentRepo, env.projectRepo, svc, log).
		WithAutomations(env.automationRepo, env.authz)
	consumer.Start(env.ctx)
	t.Cleanup(consumer.Stop)
	send := func(eventType, payload string) {
		t.Helper()
		if err := env.redisClient.XAdd(env.ctx, &redis.XAddArgs{Stream: events.StreamAgentEvents, Values: map[string]any{
			"event_type": eventType, "conversation_id": conversationID, "payload": payload,
		}}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	runWaits := func() bool {
		wait, err := env.automationRepo.FindPendingAgentWait(env.ctx, uuid.MustParse(conversationID))
		if err != nil {
			t.Fatal(err)
		}
		return wait != nil
	}
	unread := func() int64 {
		t.Helper()
		n, err := svc.UnreadCount(env.ctx, maker.AccountID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	waitFor(t, 20*time.Second, "the run to wait for the agent", runWaits)
	send("permission_request", `{"requestId":"r1","toolCall":{"title":"Remove the old build"}}`)
	assertPluginNotification(t, env, maker.AccountID, events.TopicNotificationQuestion, map[string]string{
		"recipient_name": maker.FullName,
		"message":        "Remove the old build",
		"link_url":       notifyPublicURL + "/projects/" + projID + "/conversations/" + conversationID,
	})
	if n := unread(); n != 1 {
		t.Fatalf("%d unread notifications, want 1", n)
	}

	publishAgentConversationStatusViaRedis(t, env, conversationID, "stopped")
	waitFor(t, 20*time.Second, "the run to end", func() bool { return !runWaits() })
	send("permission_resolved", `{"requestId":"r1","outcome":"cancelled"}`)
	waitFor(t, 20*time.Second, "the closed request's notification to be read", func() bool { return unread() == 0 })
}
