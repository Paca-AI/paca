package agentsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

func TestSendConversationMessage_RejectsRemovedGlobalAgent(t *testing.T) {
	projectID := uuid.New()
	agentID := uuid.New()
	convID := uuid.New()
	memberID := uuid.New()

	repo := &mockAgentRepo{
		findConversationByID: func(_ context.Context, id uuid.UUID) (*agentdom.AgentConversation, error) {
			if id == convID {
				return &agentdom.AgentConversation{
					ID:        convID,
					AgentID:   agentID,
					ProjectID: projectID,
					Audience:  agentdom.AudienceProjectShared,
					Status:    string(agentdom.ConversationStatusRunning),
				}, nil
			}
			return nil, agentdom.ErrConversationNotFound
		},
		findAgentByID: func(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
			return &agentdom.Agent{ID: id, AgentScope: agentdom.AgentScopeGlobal}, nil
		},
		findVisibleAgentInProject: func(_ context.Context, _, _ uuid.UUID) (*agentdom.Agent, error) {
			return nil, agentdom.ErrAgentNotFound
		},
	}

	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})
	err := svc.SendConversationMessage(context.Background(), projectID, convID, "hello", memberID, nil, "")
	assert.ErrorIs(t, err, agentdom.ErrAgentNotFound)
}

func TestSendChatMessage_RejectsRemovedGlobalAgent(t *testing.T) {
	projectID := uuid.New()
	agentID := uuid.New()
	sessionID := uuid.New()
	memberID := uuid.New()

	var created bool
	repo := &mockAgentRepo{
		findChatSessionByID: func(_ context.Context, id uuid.UUID) (*agentdom.AgentChatSession, error) {
			if id == sessionID {
				return &agentdom.AgentChatSession{
					ID:        sessionID,
					AgentID:   agentID,
					ProjectID: projectID,
					MemberID:  memberID,
				}, nil
			}
			return nil, agentdom.ErrChatSessionNotFound
		},
		findAgentByID: func(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
			return &agentdom.Agent{ID: id, AgentScope: agentdom.AgentScopeGlobal}, nil
		},
		findVisibleAgentInProject: func(_ context.Context, _, _ uuid.UUID) (*agentdom.Agent, error) {
			return nil, agentdom.ErrAgentNotFound
		},
		createConversation: func(_ context.Context, _ *agentdom.AgentConversation) error {
			created = true
			return nil
		},
	}

	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})
	conv, err := svc.SendChatMessage(context.Background(), projectID, agentID, sessionID, memberID, "hello", nil, "")
	assert.ErrorIs(t, err, agentdom.ErrAgentNotFound)
	assert.Nil(t, conv)
	assert.False(t, created)
}

func TestRetryConversation_RejectsRemovedGlobalAgent(t *testing.T) {
	f := newRetryFixture(t)
	f.repo.findAgentByID = func(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
		return &agentdom.Agent{ID: id, AgentScope: agentdom.AgentScopeGlobal}, nil
	}
	f.repo.findVisibleAgentInProject = func(_ context.Context, _, _ uuid.UUID) (*agentdom.Agent, error) {
		return nil, agentdom.ErrAgentNotFound
	}

	conv, err := f.retry()
	assert.ErrorIs(t, err, agentdom.ErrAgentNotFound)
	assert.Nil(t, conv)
	assert.Nil(t, f.created)
}

func TestRetryConversation_RejectsDisallowedProject(t *testing.T) {
	f := newRetryFixture(t)
	allowed := []uuid.UUID{uuid.New()}
	f.repo.findVisibleAgentInProject = func(_ context.Context, _, id uuid.UUID) (*agentdom.Agent, error) {
		return &agentdom.Agent{
			ID:                id,
			AgentScope:        agentdom.AgentScopeGlobal,
			AllowedProjectIDs: &allowed,
		}, nil
	}

	conv, err := f.retry()
	assert.ErrorIs(t, err, agentdom.ErrProjectNotAllowed)
	assert.Nil(t, conv)
	assert.Nil(t, f.created)
}
