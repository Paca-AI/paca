package agentsvc

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

func TestUpdateGlobalAgent_RejectsHandleUsedInInvitedProject(t *testing.T) {
	agentID := uuid.New()
	projectID := uuid.New()
	projectAgentID := uuid.New()
	renamed := "taken-handle"
	updated := false

	repo := &mockAgentRepo{
		findAgentByID: func(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
			return &agentdom.Agent{
				ID:         id,
				AgentScope: agentdom.AgentScopeGlobal,
				Handle:     "old-handle",
			}, nil
		},
		findGlobalAgentByHandle: func(_ context.Context, _ string) (*agentdom.Agent, error) {
			return nil, agentdom.ErrAgentNotFound
		},
		listInvitedProjectIDs: func(_ context.Context, id uuid.UUID) ([]uuid.UUID, error) {
			assert.Equal(t, agentID, id)
			return []uuid.UUID{projectID}, nil
		},
		findAgentByHandle: func(_ context.Context, project uuid.UUID, handle string) (*agentdom.Agent, error) {
			assert.Equal(t, projectID, project)
			assert.Equal(t, renamed, handle)
			return &agentdom.Agent{ID: projectAgentID, Handle: renamed}, nil
		},
		updateAgent: func(_ context.Context, _ *agentdom.Agent) error {
			updated = true
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	_, err := svc.UpdateGlobalAgent(context.Background(), agentID, agentdom.UpdateAgentInput{
		Handle: &renamed,
	})

	assert.ErrorIs(t, err, agentdom.ErrAgentHandleTaken)
	assert.False(t, updated)
}

func TestUpdateGlobalAgent_AllowsUniqueHandleAcrossInvitedProjects(t *testing.T) {
	agentID := uuid.New()
	projectID := uuid.New()
	renamed := "new-handle"
	updatedHandle := ""

	repo := &mockAgentRepo{
		findAgentByID: func(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
			return &agentdom.Agent{
				ID:         id,
				AgentScope: agentdom.AgentScopeGlobal,
				Handle:     "old-handle",
			}, nil
		},
		findGlobalAgentByHandle: func(_ context.Context, _ string) (*agentdom.Agent, error) {
			return nil, agentdom.ErrAgentNotFound
		},
		listInvitedProjectIDs: func(_ context.Context, _ uuid.UUID) ([]uuid.UUID, error) {
			return []uuid.UUID{projectID}, nil
		},
		findAgentByHandle: func(_ context.Context, _ uuid.UUID, _ string) (*agentdom.Agent, error) {
			return nil, agentdom.ErrAgentNotFound
		},
		updateAgent: func(_ context.Context, a *agentdom.Agent) error {
			updatedHandle = a.Handle
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	result, err := svc.UpdateGlobalAgent(context.Background(), agentID, agentdom.UpdateAgentInput{
		Handle: &renamed,
	})

	require.NoError(t, err)
	assert.Equal(t, renamed, result.Handle)
	assert.Equal(t, renamed, updatedHandle)
}

func TestUpdateGlobalAgent_HandleCheckPropagatesProjectLookupError(t *testing.T) {
	lookupErr := errors.New("project lookup unavailable")
	renamed := "new-handle"
	repo := &mockAgentRepo{
		findAgentByID: func(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
			return &agentdom.Agent{
				ID:         id,
				AgentScope: agentdom.AgentScopeGlobal,
				Handle:     "old-handle",
			}, nil
		},
		findGlobalAgentByHandle: func(_ context.Context, _ string) (*agentdom.Agent, error) {
			return nil, agentdom.ErrAgentNotFound
		},
		listInvitedProjectIDs: func(_ context.Context, _ uuid.UUID) ([]uuid.UUID, error) {
			return nil, lookupErr
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	_, err := svc.UpdateGlobalAgent(context.Background(), uuid.New(), agentdom.UpdateAgentInput{
		Handle: &renamed,
	})

	assert.ErrorIs(t, err, lookupErr)
}
