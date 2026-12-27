package agentsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

// allTriggersEnabled turns every trigger switch on for a — the agents table's
// own default (migration 000114) — so a fixture that predates the switches, or
// one that only cares about the agent's identity, still starts conversations.
func allTriggersEnabled(a *agentdom.Agent) *agentdom.Agent {
	a.TriggerTaskAssigned = true
	a.TriggerCommentMention = true
	a.TriggerDescriptionWrite = true
	a.TriggerAutomationMessage = true
	a.TriggerChatMessage = true
	return a
}

// triggerSpy counts the side effects a trigger may have: a conversation row, a
// chat session row, a saved trigger payload (what every dispatch path writes
// first — see dispatchOrEnqueue) and a claimed conversation status.
type triggerSpy struct {
	conversations int
	sessions      int
	triggers      int
	claims        int
}

// repo returns a mock repository that serves agent for every lookup and counts
// those side effects.
func (spy *triggerSpy) repo(agent *agentdom.Agent) *mockAgentRepo {
	return &mockAgentRepo{
		findAgentByID: func(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
			a := *agent
			a.ID = id
			return &a, nil
		},
		createConversation: func(_ context.Context, _ *agentdom.AgentConversation) error {
			spy.conversations++
			return nil
		},
		createChatSession: func(_ context.Context, _ *agentdom.AgentChatSession) error {
			spy.sessions++
			return nil
		},
		saveConversationTrigger: func(_ context.Context, _ uuid.UUID, _ string, _ map[string]string) error {
			spy.triggers++
			return nil
		},
		claimConversationStatus: func(_ context.Context, _ uuid.UUID, _, _ string) (bool, error) {
			spy.claims++
			return true, nil
		},
	}
}

// assertNoSideEffects is the whole point of a switched-off trigger: no
// conversation, no chat session, nothing dispatched, nothing claimed.
func (spy *triggerSpy) assertNoSideEffects(t *testing.T) {
	t.Helper()
	assert.Zero(t, spy.conversations, "no conversation row")
	assert.Zero(t, spy.sessions, "no chat session row")
	assert.Zero(t, spy.triggers, "no trigger dispatched")
	assert.Zero(t, spy.claims, "no conversation claimed")
}

func TestTriggerTaskAssigned_SwitchedOffIsANoOp(t *testing.T) {
	projectID, agentID, taskID, memberID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	agent := allTriggersEnabled(&agentdom.Agent{})
	agent.TriggerTaskAssigned = false

	spy := &triggerSpy{}
	svc := New(spy.repo(agent), &mockProjectRepo{}, nil, &mockPluginRepo{})

	conv, err := svc.TriggerTaskAssigned(context.Background(), projectID, agentID, taskID, &memberID, "")

	assert.NoError(t, err)
	assert.Nil(t, conv)
	spy.assertNoSideEffects(t)
}

func TestTriggerTaskAssigned_OtherTypesSwitchedOffStillFires(t *testing.T) {
	projectID, agentID, taskID, memberID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	agent := allTriggersEnabled(&agentdom.Agent{})
	agent.TriggerChatMessage = false
	agent.TriggerAutomationMessage = false

	spy := &triggerSpy{}
	svc := New(spy.repo(agent), &mockProjectRepo{}, nil, &mockPluginRepo{})

	conv, err := svc.TriggerTaskAssigned(context.Background(), projectID, agentID, taskID, &memberID, "")

	require.NoError(t, err)
	require.NotNil(t, conv)
	assert.Equal(t, agentdom.TriggerTypeTaskAssigned, conv.TriggerType)
	assert.Equal(t, 1, spy.conversations)
}

func TestTriggerDirectMessage_SwitchedOffIsANoOp(t *testing.T) {
	projectID, agentID := uuid.New(), uuid.New()
	agent := allTriggersEnabled(&agentdom.Agent{})
	agent.TriggerAutomationMessage = false

	spy := &triggerSpy{}
	svc := New(spy.repo(agent), &mockProjectRepo{}, nil, &mockPluginRepo{})

	conv, err := svc.TriggerDirectMessage(context.Background(), projectID, agentID, nil, "do the thing")

	assert.NoError(t, err)
	assert.Nil(t, conv)
	spy.assertNoSideEffects(t)
}

func TestTriggerCommentMention_SwitchedOffIsANoOp(t *testing.T) {
	projectID, agentID := uuid.New(), uuid.New()
	taskID, commentID, memberID := uuid.New(), uuid.New(), uuid.New()
	agent := allTriggersEnabled(&agentdom.Agent{})
	agent.TriggerCommentMention = false

	spy := &triggerSpy{}
	svc := New(spy.repo(agent), &mockProjectRepo{}, nil, &mockPluginRepo{})

	conv, err := svc.TriggerCommentMention(context.Background(), projectID, agentID, taskID, commentID, memberID, "hi")

	assert.NoError(t, err)
	assert.Nil(t, conv)
	spy.assertNoSideEffects(t)
}

func TestTriggerDocCommentMention_SwitchedOffIsANoOp(t *testing.T) {
	projectID, agentID := uuid.New(), uuid.New()
	documentID, commentID, memberID := uuid.New(), uuid.New(), uuid.New()
	agent := allTriggersEnabled(&agentdom.Agent{})
	agent.TriggerCommentMention = false

	spy := &triggerSpy{}
	svc := New(spy.repo(agent), &mockProjectRepo{}, nil, &mockPluginRepo{})

	conv, err := svc.TriggerDocCommentMention(context.Background(), projectID, agentID, documentID, commentID, memberID, "hi")

	assert.NoError(t, err)
	assert.Nil(t, conv)
	spy.assertNoSideEffects(t)
}

func TestTriggerDescriptionWrite_SwitchedOffIsANoOp(t *testing.T) {
	projectID, agentID, taskID, memberID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	agent := allTriggersEnabled(&agentdom.Agent{})
	agent.TriggerDescriptionWrite = false

	spy := &triggerSpy{}
	svc := New(spy.repo(agent), &mockProjectRepo{}, nil, &mockPluginRepo{})

	conv, err := svc.TriggerDescriptionWrite(context.Background(), projectID, agentID, taskID, memberID)

	assert.NoError(t, err)
	assert.Nil(t, conv)
	spy.assertNoSideEffects(t)
}

func TestStartChatSession_SwitchedOffIsANoOp(t *testing.T) {
	projectID, agentID, memberID := uuid.New(), uuid.New(), uuid.New()
	agent := allTriggersEnabled(&agentdom.Agent{})
	agent.TriggerChatMessage = false

	spy := &triggerSpy{}
	svc := New(spy.repo(agent), &mockProjectRepo{}, nil, &mockPluginRepo{})

	session, conv, err := svc.StartChatSession(context.Background(), projectID, agentID, memberID, "hi", nil, nil, nil, "")

	assert.NoError(t, err)
	assert.Nil(t, session)
	assert.Nil(t, conv)
	spy.assertNoSideEffects(t)
}

func TestSendChatMessage_SwitchedOffIsANoOp(t *testing.T) {
	projectID, agentID, sessionID, memberID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	agent := allTriggersEnabled(&agentdom.Agent{})
	agent.TriggerChatMessage = false

	spy := &triggerSpy{}
	repo := spy.repo(agent)
	repo.findChatSessionByID = func(_ context.Context, id uuid.UUID) (*agentdom.AgentChatSession, error) {
		return &agentdom.AgentChatSession{ID: id, AgentID: agentID, ProjectID: projectID, MemberID: memberID}, nil
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	conv, err := svc.SendChatMessage(context.Background(), projectID, agentID, sessionID, memberID, "hi", nil, "")

	assert.NoError(t, err)
	assert.Nil(t, conv)
	spy.assertNoSideEffects(t)
}

func TestStartGlobalChatSession_SwitchedOffIsANoOp(t *testing.T) {
	agentID, actorAccountID := uuid.New(), uuid.New()
	agent := allTriggersEnabled(&agentdom.Agent{AgentScope: agentdom.AgentScopeGlobal})
	agent.TriggerChatMessage = false

	spy := &triggerSpy{}
	svc := New(spy.repo(agent), &mockProjectRepo{}, nil, &mockPluginRepo{})

	session, conv, err := svc.StartGlobalChatSession(context.Background(), agentID, actorAccountID, "hi", nil, "")

	assert.NoError(t, err)
	assert.Nil(t, session)
	assert.Nil(t, conv)
	spy.assertNoSideEffects(t)
}

func TestSendGlobalChatMessage_SwitchedOffIsANoOp(t *testing.T) {
	agentID, sessionID, actorAccountID := uuid.New(), uuid.New(), uuid.New()
	agent := allTriggersEnabled(&agentdom.Agent{AgentScope: agentdom.AgentScopeGlobal})
	agent.TriggerChatMessage = false

	spy := &triggerSpy{}
	repo := spy.repo(agent)
	repo.findChatSessionByID = func(_ context.Context, id uuid.UUID) (*agentdom.AgentChatSession, error) {
		return &agentdom.AgentChatSession{ID: id, AgentID: agentID, ActorAccountID: &actorAccountID}, nil
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	conv, err := svc.SendGlobalChatMessage(context.Background(), sessionID, actorAccountID, "hi", nil, "")

	assert.NoError(t, err)
	assert.Nil(t, conv)
	spy.assertNoSideEffects(t)
}

func TestCreateAgent_TriggerTogglesDefaultToEnabled(t *testing.T) {
	var created *agentdom.Agent
	repo := &mockAgentRepo{
		createAgentWithMembership: func(_ context.Context, a *agentdom.Agent, _, _, _ uuid.UUID) error {
			created = a
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	_, err := svc.CreateAgent(context.Background(), uuid.New(), agentdom.CreateAgentInput{
		Name:      "Bot",
		Handle:    "bot",
		AgentType: agentdom.AgentTypeLLM,
		RoleIDs:   []uuid.UUID{uuid.New()},
	})

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.True(t, created.TriggerTaskAssigned)
	assert.True(t, created.TriggerCommentMention)
	assert.True(t, created.TriggerDescriptionWrite)
	assert.True(t, created.TriggerAutomationMessage)
	assert.True(t, created.TriggerChatMessage)
}

func TestCreateAgent_TriggerTogglesHonourExplicitValues(t *testing.T) {
	var created *agentdom.Agent
	repo := &mockAgentRepo{
		createAgentWithMembership: func(_ context.Context, a *agentdom.Agent, _, _, _ uuid.UUID) error {
			created = a
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	_, err := svc.CreateAgent(context.Background(), uuid.New(), agentdom.CreateAgentInput{
		Name:                     "Bot",
		Handle:                   "bot",
		AgentType:                agentdom.AgentTypeLLM,
		RoleIDs:                  []uuid.UUID{uuid.New()},
		TriggerChatMessage:       new(false),
		TriggerAutomationMessage: new(false),
	})

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.False(t, created.TriggerChatMessage)
	assert.False(t, created.TriggerAutomationMessage)
	assert.True(t, created.TriggerTaskAssigned)
	assert.True(t, created.TriggerCommentMention)
	assert.True(t, created.TriggerDescriptionWrite)
}

func TestCreateGlobalAgent_TriggerTogglesDefaultToEnabled(t *testing.T) {
	var created *agentdom.Agent
	repo := &mockAgentRepo{
		createGlobalAgent: func(_ context.Context, a *agentdom.Agent) error {
			created = a
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	_, err := svc.CreateGlobalAgent(context.Background(), agentdom.CreateGlobalAgentInput{
		Name:      "Bot",
		Handle:    "bot",
		AgentType: agentdom.AgentTypeLLM,
	})

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.True(t, created.TriggerTaskAssigned)
	assert.True(t, created.TriggerCommentMention)
	assert.True(t, created.TriggerDescriptionWrite)
	assert.True(t, created.TriggerAutomationMessage)
	assert.True(t, created.TriggerChatMessage)
}

func TestUpdateAgent_TriggerTogglesPatch(t *testing.T) {
	projectID, agentID := uuid.New(), uuid.New()
	existing := allTriggersEnabled(&agentdom.Agent{ID: agentID, ProjectID: projectID, AgentType: agentdom.AgentTypeLLM})

	var updated *agentdom.Agent
	repo := &mockAgentRepo{
		findVisibleAgentInProject: func(_ context.Context, _, _ uuid.UUID) (*agentdom.Agent, error) {
			a := *existing
			return &a, nil
		},
		updateAgent: func(_ context.Context, a *agentdom.Agent) error {
			updated = a
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	// An update that mentions no switch leaves all of them alone.
	_, err := svc.UpdateAgent(context.Background(), projectID, agentID, agentdom.UpdateAgentInput{})
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.True(t, updated.TriggerTaskAssigned)
	assert.True(t, updated.TriggerCommentMention)
	assert.True(t, updated.TriggerDescriptionWrite)
	assert.True(t, updated.TriggerAutomationMessage)
	assert.True(t, updated.TriggerChatMessage)

	// A switch that is named is applied; the others keep their value.
	_, err = svc.UpdateAgent(context.Background(), projectID, agentID, agentdom.UpdateAgentInput{
		TriggerChatMessage:    new(false),
		TriggerTaskAssigned:   new(true),
		TriggerCommentMention: new(false),
	})
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.False(t, updated.TriggerChatMessage)
	assert.False(t, updated.TriggerCommentMention)
	assert.True(t, updated.TriggerTaskAssigned)
	assert.True(t, updated.TriggerDescriptionWrite)
	assert.True(t, updated.TriggerAutomationMessage)
}

func TestAllowsTriggerType(t *testing.T) {
	a := allTriggersEnabled(&agentdom.Agent{})
	for _, triggerType := range []string{
		agentdom.TriggerTypeTaskAssigned,
		agentdom.TriggerTypeCommentMention,
		agentdom.TriggerTypeDescriptionWrite,
		agentdom.TriggerTypeAutomationMessage,
		agentdom.TriggerTypeChatMessage,
	} {
		assert.True(t, a.AllowsTriggerType(triggerType), triggerType)
	}
	// A trigger type with no switch of its own is always allowed.
	assert.True(t, a.AllowsTriggerType("something_new"))

	a.TriggerChatMessage = false
	assert.False(t, a.AllowsTriggerType(agentdom.TriggerTypeChatMessage))
	assert.True(t, a.AllowsTriggerType(agentdom.TriggerTypeTaskAssigned))
}
