package agentdom

import "github.com/google/uuid"

// ImportAgent is one Agent of a configuration-bundle import: the agent row
// together with everything that must be created with it in the same
// database transaction (membership, roles, MCP servers, skills).
type ImportAgent struct {
	Agent      *Agent
	MemberID   uuid.UUID
	ProjectID  uuid.UUID
	RoleIDs    []uuid.UUID
	CreatedBy  *uuid.UUID
	MCPServers []*AgentMCPServer
	Skills     []*AgentSkill
	EnvVars    []*AgentEnvironmentVariable
}
