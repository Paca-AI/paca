package notificationsvc

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"

	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/events"
)

type pluginEventFx struct {
	members   *fakeMemberRepo
	pub       *fakePublisher
	svc       *Svc
	project   uuid.UUID
	recipient uuid.UUID
	member    uuid.UUID
	actor     uuid.UUID
}

func newPluginEventFx(t *testing.T, repo notificationdom.Repository) *pluginEventFx {
	t.Helper()
	f := &pluginEventFx{
		members: newFakeMemberRepo(), pub: &fakePublisher{},
		project: uuid.New(), recipient: uuid.New(), member: uuid.New(), actor: uuid.New(),
	}
	email := "alice@example.com"
	users := newFakeUserRepo()
	users.byID[f.recipient] = &userdom.User{ID: f.recipient, FullName: "Alice", Email: &email}
	users.byID[f.actor] = &userdom.User{ID: f.actor, FullName: "Ann"}
	f.members.add(&projectdom.ProjectMember{ID: f.member, ProjectID: f.project, UserID: f.recipient, AccountID: f.recipient, Username: "alice"})
	// The trailing slash must not end up doubled in the links.
	f.svc = New(repo, f.members, f.pub).
		WithEventPublishing(users, "https://paca.example/").
		WithTitleLookup(&fakeTaskRepo{title: "Ship the landing page"}, nil)
	return f
}

func (f *pluginEventFx) wantEvent(t *testing.T, topic string, payload map[string]any) {
	t.Helper()
	if len(f.pub.appends) != 1 {
		t.Fatalf("expected exactly one plugin event, got %+v", f.pub.appends)
	}
	ev := f.pub.appends[0]
	if ev.stream != events.StreamPluginEvents || ev.eventType != topic {
		t.Fatalf("got %s on %s, want %s on %s", ev.eventType, ev.stream, topic, events.StreamPluginEvents)
	}
	if !reflect.DeepEqual(ev.payload, payload) {
		t.Fatalf("payload:\n got %v\nwant %v", ev.payload, payload)
	}
}

func TestNotifyAutomation_PublishesPluginEvent(t *testing.T) {
	f := newPluginEventFx(t, newFakeNotificationRepo())
	taskID := uuid.New()

	if err := f.svc.NotifyAutomation(context.Background(), notificationdom.NotifyAutomationInput{
		RecipientMemberID: f.member, ProjectID: f.project, TaskID: taskID, Message: "Due tomorrow",
	}); err != nil {
		t.Fatal(err)
	}

	f.wantEvent(t, "notification.automation", map[string]any{
		"recipient_account_id": f.recipient,
		"recipient_email":      "alice@example.com",
		"recipient_name":       "Alice",
		"actor_name":           "",
		"link_url":             "https://paca.example/projects/" + f.project.String() + "/tasks/" + taskID.String(),
		"entity_title":         "Ship the landing page",
		"message":              "Due tomorrow",
	})
}

func TestNotifyQuestion_PublishesPluginEvent(t *testing.T) {
	convID := uuid.New()
	for _, tc := range []struct {
		name   string
		global bool
	}{{"project chat", false}, {"global chat", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPluginEventFx(t, newFakeNotificationRepo())
			projectID, link := f.project, "https://paca.example/projects/"+f.project.String()+"/conversations/"+convID.String()
			if tc.global {
				projectID, link = uuid.Nil, "https://paca.example/conversations/"+convID.String()
			}

			if err := f.svc.NotifyQuestion(context.Background(), notificationdom.NotifyQuestionInput{
				ConversationID: convID, ProjectID: projectID, AgentID: uuid.New(), RecipientAccountID: f.recipient,
				AgentName: "Builder", ConversationTitle: "Login page", Question: "Which color?",
			}); err != nil {
				t.Fatal(err)
			}

			f.wantEvent(t, "notification.question", map[string]any{
				"recipient_account_id": f.recipient,
				"recipient_email":      "alice@example.com",
				"recipient_name":       "Alice",
				"actor_name":           "Builder",
				"link_url":             link,
				"entity_title":         "Login page",
				"message":              "Which color?",
			})
		})
	}
}

// Neither the recipient nor the actor has to be a member of the project, and a
// declined request, which has no actor, does not tell the project's name.
func TestNotifyAccess_StoresAndPublishes(t *testing.T) {
	for _, tc := range []struct {
		typ                         notificationdom.NotificationType
		actor, message, title, path string
	}{
		{notificationdom.NotificationTypeAccessRequested, "Ann", "I review the designs", "Secret", "/team"},
		{notificationdom.NotificationTypeAccessApproved, "Ann", "", "Secret", ""},
		{notificationdom.NotificationTypeAccessDeclined, "", "", "", ""},
	} {
		t.Run(string(tc.typ), func(t *testing.T) {
			repo := newFakeNotificationRepo()
			f := newPluginEventFx(t, repo)
			f.svc.memberRepo = newFakeMemberRepo()
			var actor *uuid.UUID
			if tc.actor != "" {
				actor = &f.actor
			}
			if err := f.svc.NotifyAccess(context.Background(), notificationdom.NotifyAccessInput{
				Type: tc.typ, ProjectID: f.project, ProjectName: "Secret", RecipientAccountID: f.recipient, ActorAccountID: actor, Message: tc.message,
			}); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{
				"recipient_account_id": f.recipient,
				"recipient_email":      "alice@example.com",
				"recipient_name":       "Alice",
				"actor_name":           tc.actor,
				"link_url":             "https://paca.example/projects/" + f.project.String() + tc.path,
				"entity_title":         tc.title,
			}
			if tc.message != "" {
				want["message"] = tc.message
			}
			f.wantEvent(t, "notification."+string(tc.typ), want)
			items, _, err := repo.ListForUser(context.Background(), f.recipient, 10, nil)
			if err != nil || len(items) != 1 || items[0].Type != tc.typ || items[0].ActorAccountID != actor || items[0].ProjectID != f.project {
				t.Fatalf("stored %+v, %v", items, err)
			}
		})
	}
}

// A kind with no text of its own keeps the payload it always had.
func TestNotifyAssigned_PluginEventHasNoMessage(t *testing.T) {
	f := newPluginEventFx(t, newFakeNotificationRepo())
	if err := f.svc.NotifyAssigned(context.Background(), notificationdom.NotifyAssignedInput{
		TaskID: uuid.New(), ProjectID: f.project, NewAssigneeMemberID: f.member, ActorID: uuid.New(),
	}); err != nil {
		t.Fatal(err)
	}
	ev, _ := f.pub.lastAppend()
	if _, ok := ev.payload.(map[string]any)["message"]; ok || ev.eventType != events.TopicNotificationAssigned {
		t.Fatalf("unexpected event: %+v", ev)
	}
}

func TestNotifyQuestionAndAutomation_NoPluginEventWithoutNotification(t *testing.T) {
	ctx := context.Background()
	agent, agentMember := uuid.New(), uuid.New()

	t.Run("recipient has no inbox", func(t *testing.T) {
		f := newPluginEventFx(t, newFakeNotificationRepo())
		f.members.add(&projectdom.ProjectMember{ID: agentMember, ProjectID: f.project, AccountID: agent, MemberType: "agent"})
		if err := f.svc.NotifyAutomation(ctx, notificationdom.NotifyAutomationInput{RecipientMemberID: agentMember, ProjectID: f.project, TaskID: uuid.New(), Message: "hi"}); err != nil {
			t.Fatal(err)
		}
		if err := f.svc.NotifyQuestion(ctx, notificationdom.NotifyQuestionInput{ConversationID: uuid.New(), AgentID: agent, RecipientAccountID: agent}); err != nil {
			t.Fatal(err)
		}
		if len(f.pub.appends) != 0 {
			t.Fatalf("expected no plugin events, got %+v", f.pub.appends)
		}
	})

	// The caller's stream redelivers after an error, so an event published
	// before the row is stored would reach the plugin once per attempt.
	t.Run("insert fails", func(t *testing.T) {
		f := newPluginEventFx(t, &errCreateRepo{newFakeNotificationRepo()})
		if err := f.svc.NotifyAutomation(ctx, notificationdom.NotifyAutomationInput{RecipientMemberID: f.member, ProjectID: f.project, TaskID: uuid.New(), Message: "hi"}); err == nil {
			t.Fatal("expected the automation insert to fail")
		}
		if err := f.svc.NotifyQuestion(ctx, notificationdom.NotifyQuestionInput{ConversationID: uuid.New(), AgentID: agent, RecipientAccountID: f.recipient}); err == nil {
			t.Fatal("expected the question insert to fail")
		}
		if len(f.pub.appends) != 0 {
			t.Fatalf("expected no plugin events, got %+v", f.pub.appends)
		}
	})
}
