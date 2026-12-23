package agentsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

func globalAgentRepo(allowed ...uuid.UUID) *mockAgentRepo {
	return &mockAgentRepo{
		findAgentByID: func(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
			return allTriggersEnabled(&agentdom.Agent{
				ID:                id,
				AgentScope:        agentdom.AgentScopeGlobal,
				AllowedProjectIDs: &allowed,
			}), nil
		},
	}
}

func TestAllowlist_BlocksTurnsInOtherProjects(t *testing.T) {
	svc := New(globalAgentRepo(uuid.New()), &mockProjectRepo{}, nil, &mockPluginRepo{})
	ctx, projectID, agentID := context.Background(), uuid.New(), uuid.New()
	by := uuid.New()

	_, err := svc.TriggerTaskAssigned(ctx, projectID, agentID, uuid.New(), &by, "")
	assert.ErrorIs(t, err, agentdom.ErrProjectNotAllowed)

	_, err = svc.TriggerCommentMention(ctx, projectID, agentID, uuid.New(), uuid.New(), by, "hi")
	assert.ErrorIs(t, err, agentdom.ErrProjectNotAllowed)

	_, _, err = svc.StartChatSession(ctx, projectID, agentID, by, "hi", nil, nil, nil, "")
	assert.ErrorIs(t, err, agentdom.ErrProjectNotAllowed)
}

func TestAllowlist_UpdateGlobalAgent(t *testing.T) {
	var stored []*[]uuid.UUID
	repo := globalAgentRepo()
	repo.setAllowedProjectIDs = func(_ context.Context, _ uuid.UUID, ids *[]uuid.UUID) error {
		stored = append(stored, ids)
		return nil
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})
	name := "n"

	_, err := svc.UpdateGlobalAgent(context.Background(), uuid.New(), agentdom.UpdateAgentInput{Name: &name})
	assert.NoError(t, err)
	assert.Empty(t, stored, "an update that omits the allowlist must not write it")

	a, err := svc.UpdateGlobalAgent(context.Background(), uuid.New(),
		agentdom.UpdateAgentInput{AllowedProjectIDs: &agentdom.ProjectAllowlist{}})
	assert.NoError(t, err)
	assert.Equal(t, []*[]uuid.UUID{nil}, stored)
	assert.Nil(t, a.AllowedProjectIDs)
}
