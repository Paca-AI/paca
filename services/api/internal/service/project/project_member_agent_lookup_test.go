package projectsvc

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
)

func TestAddMember_ReturnsHandleLookupError(t *testing.T) {
	projectID, agentID, roleID := uuid.New(), uuid.New(), uuid.New()
	lookupErr := errors.New("agent lookup unavailable")
	agent := &agentdom.Agent{ID: agentID, AgentScope: agentdom.AgentScopeGlobal, Handle: "dev-bot"}

	repo := &memberServiceRepoMock{
		findByID: func(_ context.Context, id uuid.UUID) (*projectdom.Project, error) {
			return &projectdom.Project{ID: id}, nil
		},
		findMember: func(_ context.Context, _, _ uuid.UUID) (*projectdom.ProjectMember, error) {
			return nil, projectdom.ErrMemberNotFound
		},
	}
	agents := &memberServiceAgentLookupMock{
		findAgentByID: func(_ context.Context, _ uuid.UUID) (*agentdom.Agent, error) { return agent, nil },
		findAgentByHandle: func(_ context.Context, _ uuid.UUID, _ string) (*agentdom.Agent, error) {
			return nil, lookupErr
		},
	}
	svc := New(repo, nil, agents)

	_, err := svc.AddMember(context.Background(), projectID, projectdom.AddMemberInput{
		AgentID: &agentID,
		RoleIDs: []uuid.UUID{roleID},
	})

	require.ErrorIs(t, err, lookupErr)
	assert.False(t, errors.Is(err, projectdom.ErrAgentHandleConflict))
}
