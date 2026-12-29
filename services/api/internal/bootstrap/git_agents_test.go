package bootstrap

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/messaging"
)

type fakeConvDirectory struct {
	convs     map[uuid.UUID]*agentdom.AgentConversation
	failCalls int
}

func (f *fakeConvDirectory) ListAllAgents(context.Context, uuid.UUID, agentdom.AgentScope) ([]*agentdom.Agent, error) {
	return nil, nil
}

func (f *fakeConvDirectory) FindConversationByID(_ context.Context, id uuid.UUID) (*agentdom.AgentConversation, error) {
	if c, ok := f.convs[id]; ok {
		return c, nil
	}
	return nil, agentdom.ErrConversationNotFound
}

func (f *fakeConvDirectory) FailTimedOutConversation(_ context.Context, id uuid.UUID, errorMessage, interruptReason string) (bool, bool, error) {
	f.failCalls++
	c := f.convs[id]
	if c == nil || (c.Status != "running" && c.Status != "queued") {
		return false, false, nil
	}
	wasRunning := c.Status == "running"
	c.Status = "failed"
	msg, reason := errorMessage, interruptReason
	c.ErrorMessage, c.InterruptReason = &msg, &reason
	return true, wasRunning, nil
}

func TestGitAgentDirectory_FailTimedOutConversationPublishesAndRetries(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatal(err)
	}
	defer mr.Close()
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	publisher := messaging.NewPublisher(client, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx := t.Context()

	conv := &agentdom.AgentConversation{ID: uuid.New(), ProjectID: uuid.New(), Status: "running"}
	repo := &fakeConvDirectory{convs: map[uuid.UUID]*agentdom.AgentConversation{conv.ID: conv}}
	dir := gitAgentDirectory{repo: repo, failer: repo, publisher: publisher}

	sub := client.Subscribe(ctx, events.ChannelRealtime)
	defer sub.Close()
	if _, err := sub.Receive(ctx); err != nil {
		t.Fatalf("subscribe realtime: %v", err)
	}

	failed, err := dir.FailTimedOutConversation(ctx, conv.ID, "The run timed out.")
	if err != nil || !failed {
		t.Fatalf("FailTimedOutConversation = %v, %v; want true, nil", failed, err)
	}
	if repo.failCalls != 1 {
		t.Fatalf("failCalls = %d, want 1", repo.failCalls)
	}
	triggers, err := client.XRange(ctx, events.StreamAgentTriggers, "-", "+").Result()
	if err != nil || len(triggers) != 1 || triggers[0].Values["type"] != events.TopicAgentStop || triggers[0].Values["conversation_id"] != conv.ID.String() {
		t.Fatalf("trigger stream = %+v, err = %v", triggers, err)
	}
	statuses, err := client.XRange(ctx, events.StreamAgentConversationStatus, "-", "+").Result()
	if err != nil || len(statuses) != 1 || statuses[0].Values["conversation_id"] != conv.ID.String() || statuses[0].Values["status"] != "failed" {
		t.Fatalf("status stream = %+v, err = %v", statuses, err)
	}
	realtimeMsg, err := sub.ReceiveMessage(ctx)
	if err != nil {
		t.Fatalf("receive realtime: %v", err)
	}
	if !containsAll(realtimeMsg.Payload, events.TopicAgentConversationFailed, conv.ID.String()) {
		t.Fatalf("realtime payload = %s", realtimeMsg.Payload)
	}

	// A failed publish is retried by the next router pass without re-failing
	// the row in the repository.
	failed, err = dir.FailTimedOutConversation(ctx, conv.ID, "The run timed out.")
	if err != nil || !failed {
		t.Fatalf("retry FailTimedOutConversation = %v, %v; want true, nil", failed, err)
	}
	if repo.failCalls != 1 {
		t.Fatalf("retry called repository failer: failCalls = %d, want 1", repo.failCalls)
	}
	triggers, _ = client.XRange(ctx, events.StreamAgentTriggers, "-", "+").Result()
	statuses, _ = client.XRange(ctx, events.StreamAgentConversationStatus, "-", "+").Result()
	if len(triggers) != 2 || len(statuses) != 2 {
		t.Fatalf("retry streams = %d triggers, %d statuses; want 2, 2", len(triggers), len(statuses))
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		found := false
		for i := 0; i+len(p) <= len(s); i++ {
			if s[i:i+len(p)] == p {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

type fakeAgentFinder struct {
	agents  map[uuid.UUID]*agentdom.Agent
	convs   map[uuid.UUID]*agentdom.AgentConversation
	members map[uuid.UUID][]uuid.UUID // project id to the agents that are members of it
	err     error
}

func (f fakeAgentFinder) FindVisibleAgentInProject(ctx context.Context, projectID, agentID uuid.UUID) (*agentdom.Agent, error) {
	if f.err != nil {
		return nil, f.err
	}
	if !slices.Contains(f.members[projectID], agentID) {
		return nil, agentdom.ErrAgentNotFound
	}
	return f.FindAgentByID(ctx, agentID)
}

func (f fakeAgentFinder) FindAgentByID(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
	if a, ok := f.agents[id]; ok {
		return a, nil
	}
	return nil, agentdom.ErrAgentNotFound
}

func (f fakeAgentFinder) FindConversationByID(_ context.Context, id uuid.UUID) (*agentdom.AgentConversation, error) {
	if c, ok := f.convs[id]; ok {
		return c, nil
	}
	return nil, agentdom.ErrConversationNotFound
}

func TestGitAgentLookup(t *testing.T) {
	project, other := uuid.New(), uuid.New()
	mine := &agentdom.Agent{ID: uuid.New(), ProjectID: project, AgentScope: agentdom.AgentScopeProject, Name: "Dev"}
	foreign := &agentdom.Agent{ID: uuid.New(), ProjectID: other, AgentScope: agentdom.AgentScopeProject, Name: "Other"}
	invited := &agentdom.Agent{ID: uuid.New(), AgentScope: agentdom.AgentScopeGlobal, Name: "Global"}
	elsewhere := &agentdom.Agent{ID: uuid.New(), AgentScope: agentdom.AgentScopeGlobal, Name: "Elsewhere"}
	l := gitAgentLookup{repo: fakeAgentFinder{
		agents:  map[uuid.UUID]*agentdom.Agent{mine.ID: mine, foreign.ID: foreign, invited.ID: invited, elsewhere.ID: elsewhere},
		members: map[uuid.UUID][]uuid.UUID{project: {mine.ID, invited.ID}, other: {foreign.ID, elsewhere.ID}},
	}}

	for _, a := range []*agentdom.Agent{mine, invited} {
		if name, ok, err := l.AgentInProject(t.Context(), project, a.ID); err != nil || !ok || name != a.Name {
			t.Errorf("%s must resolve: %q %v %v", a.Name, name, ok, err)
		}
	}
	for label, id := range map[string]uuid.UUID{
		"another project's agent":                     foreign.ID,
		"a global agent not invited into the project": elsewhere.ID,
		"an unknown id":                               uuid.New(),
	} {
		if _, ok, err := l.AgentInProject(t.Context(), project, id); err != nil || ok {
			t.Errorf("%s must not resolve: %v %v", label, ok, err)
		}
	}
}

func TestGitAgentLookup_ReportsAFailedLookup(t *testing.T) {
	broken := errors.New("database is down")
	l := gitAgentLookup{repo: fakeAgentFinder{err: broken}}
	if _, ok, err := l.AgentInProject(t.Context(), uuid.New(), uuid.New()); !errors.Is(err, broken) || ok {
		t.Errorf("got %v %v, want the lookup error", ok, err)
	}
}

func TestGitAgentLookup_NamesAndVouchesForConversations(t *testing.T) {
	project, agent, other := uuid.New(), uuid.New(), uuid.New()
	conv := &agentdom.AgentConversation{ID: uuid.New(), AgentID: agent, ProjectID: project}
	l := gitAgentLookup{repo: fakeAgentFinder{
		agents: map[uuid.UUID]*agentdom.Agent{agent: {ID: agent, Name: "Dev"}},
		convs:  map[uuid.UUID]*agentdom.AgentConversation{conv.ID: conv},
	}}
	if got := l.AgentName(t.Context(), agent); got != "Dev" {
		t.Errorf("name = %q", got)
	}
	if got := l.AgentName(t.Context(), other); got != "" {
		t.Errorf("unknown agent name = %q", got)
	}
	if !l.OwnsConversation(t.Context(), project, agent, conv.ID) {
		t.Error("the owner's conversation must be vouched for")
	}
	if l.OwnsConversation(t.Context(), project, other, conv.ID) || l.OwnsConversation(t.Context(), other, agent, conv.ID) || l.OwnsConversation(t.Context(), project, agent, uuid.New()) {
		t.Error("another agent's, another project's or an unknown conversation must not be vouched for")
	}
}
