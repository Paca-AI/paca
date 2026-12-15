package agentsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

func TestUpdateGlobalAgent_HandleTaken(t *testing.T) {
	agentID := uuid.New()
	renamed := "taken-handle"
	repo := &mockAgentRepo{
		findAgentByID: func(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
			return &agentdom.Agent{
				ID:         id,
				AgentScope: agentdom.AgentScopeGlobal,
				Handle:     "old-handle",
			}, nil
		},
		updateAgent: func(_ context.Context, a *agentdom.Agent) error {
			assert.Equal(t, renamed, a.Handle)
			return agentdom.ErrAgentHandleTaken
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	_, err := svc.UpdateGlobalAgent(context.Background(), agentID, agentdom.UpdateAgentInput{
		Handle: &renamed,
	})

	assert.ErrorIs(t, err, agentdom.ErrAgentHandleTaken)
}
