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

// accessChanges records the accounts whose project group access changed.
type accessChanges []uuid.UUID

func (c *accessChanges) Change(_ context.Context, accountID uuid.UUID, change func() error) error {
	*c = append(*c, accountID)
	return change()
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

	remove := agentdom.UpdateAgentInput{AllowedProjectIDs: &agentdom.ProjectAllowlist{}}
	_, err = svc.UpdateGlobalAgent(context.Background(), uuid.New(), remove)
	assert.Error(t, err, "nothing would follow the change in the agent's groups")
	assert.Empty(t, stored)

	var changes accessChanges
	a, err := svc.WithGroupAccess(&changes).UpdateGlobalAgent(context.Background(), uuid.New(), remove)
	assert.NoError(t, err)
	assert.Equal(t, accessChanges{a.ID}, changes)
	assert.Equal(t, []*[]uuid.UUID{nil}, stored)
	assert.Nil(t, a.AllowedProjectIDs)
}
