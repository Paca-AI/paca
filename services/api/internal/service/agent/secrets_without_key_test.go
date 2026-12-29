package agentsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

// GHSA-q6g7-6rw4-r4ff MED-03: without ENCRYPTION_KEY a secret is refused, not
// stored in plaintext.
func TestAddSecretsWithoutEncryptionKeyIsRefused(t *testing.T) {
	agentID := uuid.New()
	repo := &mockAgentRepo{findAgentByID: findAgentByIDReturning(agentdom.AgentTypeLLM)}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	_, err := svc.AddMCPServer(context.Background(), agentID, agentdom.AddMCPServerInput{
		ServerName: "tools", Transport: "http", Headers: map[string]string{"Authorization": "token"},
	})
	assert.Error(t, err, "MCP header")

	_, err = svc.AddEnvVar(context.Background(), agentID, agentdom.AddEnvVarInput{Key: "TOKEN", Value: "token"})
	assert.Error(t, err, "environment variable")
}
