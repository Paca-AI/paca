package worker

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/messaging"
	notificationsvc "github.com/Paca-AI/api/internal/service/notification"
)

type nopNotificationRepo struct{ notificationdom.Repository }

func (nopNotificationRepo) Create(context.Context, *notificationdom.Notification) error { return nil }
func (nopNotificationRepo) MarkDelivered(context.Context, uuid.UUID, notificationdom.DeliveryChannel) error {
	return nil
}

type oneMember struct{ m *projectdom.ProjectMember }

func (o oneMember) FindMemberByID(context.Context, uuid.UUID) (*projectdom.ProjectMember, error) {
	return o.m, nil
}
func (o oneMember) FindMember(context.Context, uuid.UUID, uuid.UUID) (*projectdom.ProjectMember, error) {
	return o.m, nil
}
func (o oneMember) ListAllMembers(context.Context, uuid.UUID) ([]*projectdom.ProjectMember, error) {
	return []*projectdom.ProjectMember{o.m}, nil
}

type oneUser struct{ u *userdom.User }

func (o oneUser) FindByID(context.Context, uuid.UUID) (*userdom.User, error) { return o.u, nil }

// recordingEmitter stands in for the plugin runtime and keeps what a subscribed
// plugin would be handed, as JSON.
type recordingEmitter struct {
	topic   string
	payload map[string]string
}

func (e *recordingEmitter) DeliverEvent(_ context.Context, topic string, payload any, _ []string) []plugindom.EventDelivery {
	e.topic = topic
	raw, err := json.Marshal(payload)
	if err == nil {
		err = json.Unmarshal(raw, &e.payload)
	}
	return []plugindom.EventDelivery{{Plugin: "com.example.chat", Err: err}}
}

// An agent's question and an automation's message travel from the notification
// service through the plugin event stream to the plugin runtime.
func TestQuestionAndAutomationNotificationsReachPlugins(t *testing.T) {
	ctx := context.Background()
	project, conv, task, owner := uuid.New(), uuid.New(), uuid.New(), uuid.New()

	for _, tc := range []struct {
		topic, actor, message, link string
		notify                      func(svc *notificationsvc.Svc, client *redis.Client) error
	}{
		{
			topic: "notification.question", actor: "Builder", message: "Which color?",
			link: "https://paca.example/projects/" + project.String() + "/conversations/" + conv.String(),
			notify: func(svc *notificationsvc.Svc, client *redis.Client) error {
				convs := fakeQuestionConvs{
					conv:  &agentdom.AgentConversation{ID: conv, ProjectID: project, AgentID: uuid.New(), ActorAccountID: &owner},
					agent: &agentdom.Agent{Name: "Builder"},
				}
				c := NewQuestionNotificationConsumer(client, convs, nil, svc, discardLogger())
				c.handle(redis.XMessage{ID: "1-0", Values: map[string]any{
					"event_type":      "tool_call_update",
					"conversation_id": conv.String(),
					"payload":         `{"rawOutput":"` + askResultPrefix + `\n` + askResultFence + `\n{\"question\":\"Which color?\"}\n` + "```" + `"}`,
				}})
				return nil
			},
		},
		{
			topic: "notification.automation", actor: "", message: "Due tomorrow",
			link: "https://paca.example/projects/" + project.String() + "/tasks/" + task.String(),
			notify: func(svc *notificationsvc.Svc, _ *redis.Client) error {
				return svc.NotifyAutomation(ctx, notificationdom.NotifyAutomationInput{
					RecipientMemberID: uuid.New(), ProjectID: project, TaskID: task, Message: "Due tomorrow",
				})
			},
		},
	} {
		t.Run(tc.topic, func(t *testing.T) {
			client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
			t.Cleanup(func() { _ = client.Close() })
			svc := notificationsvc.New(nopNotificationRepo{}, oneMember{&projectdom.ProjectMember{ID: uuid.New(), AccountID: owner}}, messaging.NewPublisher(client, discardLogger())).
				WithEventPublishing(oneUser{&userdom.User{ID: owner, FullName: "Alice"}}, "https://paca.example")

			if err := tc.notify(svc, client); err != nil {
				t.Fatal(err)
			}
			entries, err := client.XRange(ctx, events.StreamPluginEvents, "-", "+").Result()
			if err != nil || len(entries) != 1 {
				t.Fatalf("expected one plugin event, got %v (%v)", entries, err)
			}
			em := &recordingEmitter{}
			NewPluginEventConsumer(client, em, discardLogger()).handle(entries[0])

			if em.topic != tc.topic {
				t.Fatalf("topic = %q, want %q", em.topic, tc.topic)
			}
			for key, want := range map[string]string{
				"recipient_account_id": owner.String(), "recipient_name": "Alice",
				"actor_name": tc.actor, "link_url": tc.link, "message": tc.message,
			} {
				if got, ok := em.payload[key]; !ok || got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
		})
	}
}
