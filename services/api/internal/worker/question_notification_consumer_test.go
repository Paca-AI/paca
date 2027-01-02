package worker

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

func TestIsAskQuestionResult(t *testing.T) {
	result := `{"content":[{"type":"content","content":{"text":"Question shown to the user. Stop now and wait.\n\n` + "```paca-ask" + `\n{}\n` + "```" + `","type":"text"}}]}`
	cases := []struct {
		name, eventType, payload string
		want                     bool
	}{
		{"ask result", "tool_call_update", result, true},
		{"wrong event type", "tool_call", result, false},
		{"other tool result", "tool_call_update", `{"content":"ok"}`, false},
		{"prefix without block", "tool_call_update", "Question shown to the user", false},
	}
	for _, tc := range cases {
		if got := isAskQuestionResult(tc.eventType, tc.payload); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAskedQuestion(t *testing.T) {
	text := func(body string) string {
		return "Question shown to the user. Stop now and wait.\n\n```paca-ask\n" + body + "\n```"
	}
	payload := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	ask := `{"type":"paca-ask-question","question":"Use ` + "```go```" + ` or \"TS\"?","options":[{"label":"Go"}],"multiSelect":false}`
	want := "Use ```go``` or \"TS\"?"
	cases := []struct {
		name, payload, want string
	}{
		{"content block", payload(map[string]any{"status": "completed", "content": []any{
			map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": text(ask)}},
		}}), want},
		{"raw output", payload(map[string]any{"rawOutput": text(ask)}), want},
		{"block is not JSON", payload(map[string]any{"rawOutput": text("oops")}), ""},
		{"no question in block", payload(map[string]any{"rawOutput": text("{}")}), ""},
		{"no block", payload(map[string]any{"rawOutput": "ok"}), ""},
		{"payload is not JSON", askResultPrefix + " " + askResultFence, ""},
	}
	for _, tc := range cases {
		if got := askedQuestion(tc.payload); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

type fakeQuestionConvs struct {
	conv    *agentdom.AgentConversation
	agent   *agentdom.Agent
	request *agentdom.PermissionRequest
	// closesAfterFirstLook makes the request open only once.
	closesAfterFirstLook bool
}

func (f fakeQuestionConvs) FindPermissionRequest(context.Context, uuid.UUID, string) (*agentdom.PermissionRequest, error) {
	if f.request == nil {
		return nil, agentdom.ErrPermissionRequestNotFound
	}
	seen := *f.request
	if f.closesAfterFirstLook {
		f.request.Resolved = true
	}
	return &seen, nil
}

func (f fakeQuestionConvs) FindConversationByID(context.Context, uuid.UUID) (*agentdom.AgentConversation, error) {
	return f.conv, nil
}

func (f fakeQuestionConvs) FindAgentByID(context.Context, uuid.UUID) (*agentdom.Agent, error) {
	if f.agent == nil {
		return nil, agentdom.ErrAgentNotFound
	}
	return f.agent, nil
}

// failingQuestionSvc embeds the interface so only NotifyQuestion need exist.
type failingQuestionSvc struct {
	notificationdom.Service
	err   error
	calls int
	got   notificationdom.NotifyQuestionInput

	readErr error
	read    []uuid.UUID
}

func (s *failingQuestionSvc) MarkClosed(_ context.Context, id uuid.UUID) error {
	s.read = append(s.read, id)
	return s.readErr
}

func (s *failingQuestionSvc) NotifyQuestion(_ context.Context, in notificationdom.NotifyQuestionInput) error {
	s.calls++
	s.got = in
	return s.err
}

func questionFx(t *testing.T, svc *failingQuestionSvc) (*QuestionNotificationConsumer, *redis.Client, redis.XMessage) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	if err := client.XGroupCreateMkStream(ctx, events.StreamAgentEvents, questionConsumerGroup, "0").Err(); err != nil {
		t.Fatal(err)
	}
	convID, owner := uuid.New(), uuid.New()
	if err := client.XAdd(ctx, &redis.XAddArgs{Stream: events.StreamAgentEvents, Values: map[string]any{
		"event_type":      "tool_call_update",
		"payload":         askResultPrefix + " " + askResultFence,
		"conversation_id": convID.String(),
	}}).Err(); err != nil {
		t.Fatal(err)
	}
	res, err := client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: questionConsumerGroup, Consumer: "c", Streams: []string{events.StreamAgentEvents, ">"}, Count: 1,
	}).Result()
	if err != nil || len(res) == 0 {
		t.Fatalf("read: %v %v", res, err)
	}
	c := NewQuestionNotificationConsumer(client, fakeQuestionConvs{conv: &agentdom.AgentConversation{ID: convID, ActorAccountID: &owner}}, nil, svc, discardLogger())
	return c, client, res[0].Messages[0]
}

func pendingQuestions(t *testing.T, client *redis.Client) int64 {
	t.Helper()
	p, err := client.XPending(context.Background(), events.StreamAgentEvents, questionConsumerGroup).Result()
	if err != nil {
		t.Fatal(err)
	}
	return p.Count
}

func TestQuestionConsumer_ANotificationThatCouldNotBeCreatedIsNotAcked(t *testing.T) {
	svc := &failingQuestionSvc{err: errors.New("db down")}
	c, client, msg := questionFx(t, svc)
	c.handle(msg)
	if svc.calls != 1 || pendingQuestions(t, client) != 1 {
		t.Fatalf("calls=%d pending=%d; a failed create must stay pending so the reclaimer retries it", svc.calls, pendingQuestions(t, client))
	}
}

func TestQuestionConsumer_ASuccessfulNotificationIsAcked(t *testing.T) {
	svc := &failingQuestionSvc{}
	c, client, msg := questionFx(t, svc)
	c.handle(msg)
	if svc.calls != 1 || pendingQuestions(t, client) != 0 {
		t.Fatalf("calls=%d pending=%d; a created notification must be acked", svc.calls, pendingQuestions(t, client))
	}
}

func TestQuestionConsumer_DescribesTheQuestion(t *testing.T) {
	svc := &failingQuestionSvc{}
	c, _, msg := questionFx(t, svc)
	title := "Login page"
	convs := c.repo.(fakeQuestionConvs)
	convs.conv.Title = &title
	convs.agent = &agentdom.Agent{Name: "Builder"}
	c.repo = convs
	msg.Values["payload"] = `{"rawOutput":"` + askResultPrefix + `\n` + askResultFence + `\n{\"question\":\"Which color?\"}\n` + "```" + `"}`

	c.handle(msg)

	if svc.got.AgentName != "Builder" || svc.got.ConversationTitle != title || svc.got.Question != "Which color?" {
		t.Fatalf("unexpected input: %+v", svc.got)
	}
}

// permissionEvent turns msg into the event the bridge reports for a permission
// request ("" for payload fields left out).
func permissionEvent(msg redis.XMessage, eventType, payload string) redis.XMessage {
	msg.Values["event_type"], msg.Values["payload"] = eventType, payload
	return msg
}

func TestQuestionConsumer_APermissionRequestNotifiesTheOwner(t *testing.T) {
	svc := &failingQuestionSvc{}
	c, client, msg := questionFx(t, svc)
	conv := c.repo.(fakeQuestionConvs).conv

	c.handle(permissionEvent(msg, "permission_request",
		`{"requestId":"r1","toolCall":{"toolCallId":"c1","title":"Remove the old build","rawInput":{"command":"rm -rf build"}},"options":[]}`))

	if svc.calls != 1 || pendingQuestions(t, client) != 0 {
		t.Fatalf("calls=%d pending=%d, want one notification and an ack", svc.calls, pendingQuestions(t, client))
	}
	if svc.got.RecipientAccountID != *conv.ActorAccountID || svc.got.ConversationID != conv.ID || svc.got.Question != "Remove the old build" {
		t.Errorf("unexpected input: %+v", svc.got)
	}
	// The same request read again must be the same notification, and another
	// request or conversation another one.
	want := notificationdom.PermissionRequestNotificationID(conv.ID, "r1")
	if svc.got.ID != want || want == uuid.Nil ||
		want == notificationdom.PermissionRequestNotificationID(conv.ID, "r2") ||
		want == notificationdom.PermissionRequestNotificationID(uuid.New(), "r1") {
		t.Errorf("notification id = %s, want %s and unique to the request", svc.got.ID, want)
	}
}

func TestQuestionConsumer_ALatePermissionRequestIsNotAnnouncedOnceClosed(t *testing.T) {
	for _, closed := range []bool{true, false} {
		svc := &failingQuestionSvc{}
		c, client, msg := questionFx(t, svc)
		convs := c.repo.(fakeQuestionConvs)
		convs.request = &agentdom.PermissionRequest{Resolved: closed}
		c.repo = convs
		c.handle(permissionEvent(msg, "permission_request", `{"requestId":"r1","toolCall":{"title":"`+strings.Repeat("é", 300)+`"}}`))
		if notified := svc.calls == 1; notified == closed || pendingQuestions(t, client) != 0 {
			t.Errorf("closed=%v: notified %v, pending %d", closed, notified, pendingQuestions(t, client))
		}
		// One that was announced before, and could not be marked read then, is now.
		if read := len(svc.read) == 1; read != closed {
			t.Errorf("closed=%v: marked %v read", closed, svc.read)
		}
		if want := strings.Repeat("é", 200) + "…"; !closed && svc.got.Question != want {
			t.Errorf("question = %q, want it cut at 200 characters", svc.got.Question)
		}
	}
}

// Another replica can handle the end of a request while this one is announcing
// it, before there is a notification to mark read.
func TestQuestionConsumer_ARequestClosedWhileItIsAnnouncedEndsUpRead(t *testing.T) {
	svc := &failingQuestionSvc{}
	c, client, msg := questionFx(t, svc)
	convs := c.repo.(fakeQuestionConvs)
	convs.request, convs.closesAfterFirstLook = &agentdom.PermissionRequest{}, true
	c.repo = convs
	c.handle(permissionEvent(msg, "permission_request", `{"requestId":"r1"}`))
	want := notificationdom.PermissionRequestNotificationID(convs.conv.ID, "r1")
	if svc.calls != 1 || len(svc.read) != 1 || svc.read[0] != want || pendingQuestions(t, client) != 0 {
		t.Fatalf("calls=%d read=%v pending=%d, want it announced and marked read", svc.calls, svc.read, pendingQuestions(t, client))
	}
}

func TestQuestionConsumer_AClosedPermissionRequestMarksItsNotificationRead(t *testing.T) {
	for name, tc := range map[string]struct {
		err         error
		wantPending int64
	}{
		"read":                 {nil, 0},
		"the database is down": {errors.New("db down"), 1},
	} {
		t.Run(name, func(t *testing.T) {
			svc := &failingQuestionSvc{readErr: tc.err}
			c, client, msg := questionFx(t, svc)
			conv := c.repo.(fakeQuestionConvs).conv
			// Whoever was told: an automation's run may be over by now, and with
			// it the way to the person who made the automation.
			conv.ActorAccountID = nil

			c.handle(permissionEvent(msg, "permission_resolved", `{"requestId":"r1","outcome":"cancelled"}`))

			want := notificationdom.PermissionRequestNotificationID(conv.ID, "r1")
			if svc.calls != 0 || len(svc.read) != 1 || svc.read[0] != want {
				t.Errorf("notified %d times, marked %v read, want %v", svc.calls, svc.read, want)
			}
			if got := pendingQuestions(t, client); got != tc.wantPending {
				t.Errorf("pending = %d, want %d", got, tc.wantPending)
			}
		})
	}
}

// An event without a request id names no request.
func TestQuestionConsumer_PermissionEventsWithoutARequestAreSkipped(t *testing.T) {
	for name, payload := range map[string]string{"no request": `{}`, "not JSON": `x`} {
		for _, eventType := range []string{"permission_request", "permission_resolved"} {
			t.Run(name+"/"+eventType, func(t *testing.T) {
				svc := &failingQuestionSvc{}
				c, client, msg := questionFx(t, svc)
				c.handle(permissionEvent(msg, eventType, payload))
				if svc.calls != 0 || len(svc.read) != 0 || pendingQuestions(t, client) != 0 {
					t.Errorf("calls=%d read=%v pending=%d, want nothing but an ack", svc.calls, svc.read, pendingQuestions(t, client))
				}
			})
		}
	}
}

// fakeQuestionAutomations is an automation whose run waits for the fixture's
// conversation, made by member, and who may read what.
type fakeQuestionAutomations struct {
	memberReader
	wait      *automationdom.PendingAgentWait
	made      *automationdom.Automation
	member    *projectdom.ProjectMember
	allowed   bool
	waitErr   error
	madeErr   error
	memberErr error
	authzErr  error
	authzSeen []string
}

func (f *fakeQuestionAutomations) FindPendingAgentWait(context.Context, uuid.UUID) (*automationdom.PendingAgentWait, error) {
	return f.wait, f.waitErr
}

func (f *fakeQuestionAutomations) FindAutomationByID(context.Context, uuid.UUID) (*automationdom.Automation, error) {
	if f.madeErr != nil {
		return nil, f.madeErr
	}
	return f.made, nil
}

func (f *fakeQuestionAutomations) FindMemberByID(context.Context, uuid.UUID) (*projectdom.ProjectMember, error) {
	if f.memberErr != nil {
		return nil, f.memberErr
	}
	return f.member, nil
}

func (f *fakeQuestionAutomations) AuthorizeThrough(_ context.Context, p iam.Principal, action, resource, through string) (iam.Result, error) {
	f.authzSeen = []string{p.Type, p.ID, action, resource, through}
	return iam.Result{Allowed: f.allowed}, f.authzErr
}

// An agent that an automation started has no person behind its conversation, so
// its questions and permission requests go to whoever made the automation.
func TestQuestionConsumer_AnAutomationsAgentAsksThePersonWhoMadeTheAutomation(t *testing.T) {
	account := uuid.New()
	for name, tc := range map[string]struct {
		change      func(f *fakeQuestionAutomations)
		wantCalls   int
		wantPending int64
	}{
		"told":                         {func(*fakeQuestionAutomations) {}, 1, 0},
		"may not read it any more":     {func(f *fakeQuestionAutomations) { f.allowed = false }, 0, 0},
		"nobody is known to have made": {func(f *fakeQuestionAutomations) { f.made.CreatedBy = nil }, 0, 0},
		"no such member":               {func(f *fakeQuestionAutomations) { f.memberErr = projectdom.ErrMemberNotFound }, 0, 0},
		"made by an agent":             {func(f *fakeQuestionAutomations) { f.member.UserID = uuid.Nil }, 0, 0},
		"automation deleted":           {func(f *fakeQuestionAutomations) { f.madeErr = automationdom.ErrNotFound }, 0, 0},
		"not an automation's":          {func(f *fakeQuestionAutomations) { f.wait = nil }, 0, 0},
		"the wait can't be read":       {func(f *fakeQuestionAutomations) { f.waitErr = errors.New("db down") }, 0, 1},
		"the automation can't be read": {func(f *fakeQuestionAutomations) { f.madeErr = errors.New("db down") }, 0, 1},
		"the member can't be read":     {func(f *fakeQuestionAutomations) { f.memberErr = errors.New("db down") }, 0, 1},
		"the permission can't be read": {func(f *fakeQuestionAutomations) { f.authzErr = errors.New("db down") }, 0, 1},
	} {
		for eventType, payload := range map[string]string{
			"permission_request": `{"requestId":"r1","toolCall":{"title":"Remove the old build"}}`,
			"tool_call_update":   askResultPrefix + " " + askResultFence,
		} {
			t.Run(name+"/"+eventType, func(t *testing.T) {
				madeBy := uuid.New()
				f := &fakeQuestionAutomations{
					wait:    &automationdom.PendingAgentWait{AutomationID: uuid.New()},
					made:    &automationdom.Automation{CreatedBy: &madeBy},
					member:  &projectdom.ProjectMember{ID: madeBy, AccountID: account, UserID: account, MemberType: "human"},
					allowed: true,
				}
				tc.change(f)
				svc := &failingQuestionSvc{}
				c, client, msg := questionFx(t, svc)
				conv := c.repo.(fakeQuestionConvs).conv
				conv.ActorAccountID, conv.ProjectID, conv.AgentID = nil, uuid.New(), uuid.New()
				c.memberRepo = f
				c.WithAutomations(f, f)

				c.handle(permissionEvent(msg, eventType, payload))

				if got := pendingQuestions(t, client); svc.calls != tc.wantCalls || got != tc.wantPending {
					t.Fatalf("notified %d times, %d pending; want %d and %d", svc.calls, got, tc.wantCalls, tc.wantPending)
				}
				if tc.wantCalls == 0 {
					return
				}
				if svc.got.RecipientAccountID != account || svc.got.ConversationID != conv.ID {
					t.Errorf("unexpected input: %+v", svc.got)
				}
				project := "project/" + conv.ProjectID.String()
				want := []string{"user", account.String(), "conversations:read", project + "/conversation/" + conv.ID.String(), project + "/agent/" + conv.AgentID.String()}
				if !slices.Equal(f.authzSeen, want) {
					t.Errorf("asked for %v, want %v", f.authzSeen, want)
				}
			})
		}
	}
}

// A conversation that a person started stays theirs, also inside an automation.
func TestQuestionConsumer_WhoStartedTheConversationComesFirst(t *testing.T) {
	starter, member := uuid.New(), uuid.New()
	for name, start := range map[string]func(conv *agentdom.AgentConversation){
		"an account": func(conv *agentdom.AgentConversation) { conv.ActorAccountID = &starter },
		"a member":   func(conv *agentdom.AgentConversation) { conv.ActorAccountID, conv.TriggeredByMemberID = nil, &member },
	} {
		t.Run(name, func(t *testing.T) {
			svc := &failingQuestionSvc{}
			c, _, msg := questionFx(t, svc)
			start(c.repo.(fakeQuestionConvs).conv)
			f := &fakeQuestionAutomations{waitErr: errors.New("must not be asked"), member: &projectdom.ProjectMember{AccountID: starter}}
			c.memberRepo = f
			c.WithAutomations(f, f)
			c.handle(msg)
			if svc.calls != 1 || svc.got.RecipientAccountID != starter {
				t.Fatalf("notified %d times, recipient %s, want %s", svc.calls, svc.got.RecipientAccountID, starter)
			}
		})
	}
}

// The event of a request can be read once more after the automation's run has
// ended, when there is no way to its person any more.
func TestQuestionConsumer_ARequestReadAgainAfterTheRunIsStillMarkedRead(t *testing.T) {
	svc := &failingQuestionSvc{}
	c, client, msg := questionFx(t, svc)
	convs := c.repo.(fakeQuestionConvs)
	convs.conv.ActorAccountID, convs.request = nil, &agentdom.PermissionRequest{Resolved: true}
	c.repo = convs
	f := &fakeQuestionAutomations{}
	c.WithAutomations(f, f)
	c.handle(permissionEvent(msg, "permission_request", `{"requestId":"r1"}`))
	want := []uuid.UUID{notificationdom.PermissionRequestNotificationID(convs.conv.ID, "r1")}
	if svc.calls != 0 || !slices.Equal(svc.read, want) || pendingQuestions(t, client) != 0 {
		t.Fatalf("calls=%d read=%v pending=%d, want only %v marked read", svc.calls, svc.read, pendingQuestions(t, client), want)
	}
}
