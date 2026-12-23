package postgres

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

func TestIsAgentHandleViolation(t *testing.T) {
	handleErr := &pgconn.PgError{Code: "23505", ConstraintName: "uq_agents_handle"}
	assert.True(t, isAgentHandleViolation(handleErr))
	assert.True(t, isAgentHandleViolation(fmt.Errorf("insert agent: %w", handleErr)))
	assert.False(t, isAgentHandleViolation(&pgconn.PgError{
		Code:           "23505",
		ConstraintName: "uq_agents_project_handle",
	}))
	assert.False(t, isAgentHandleViolation(&pgconn.PgError{
		Code:           "23503",
		ConstraintName: "uq_agents_handle",
	}))
	assert.False(t, isAgentHandleViolation(errors.New("boom")))
}

// TestAgentFromReadRow_ValidACPCommand verifies the happy path still maps
// acp_command JSONB into a string slice.
func TestAgentFromReadRow_ValidACPCommand(t *testing.T) {
	row := agentRecord{
		ID:         uuid.New().String(),
		ProjectID:  strPtr(uuid.New().String()),
		AgentType:  "acp",
		ACPCommand: []byte(`["my-server","--flag"]`),
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}

	a, err := agentFromReadRow(row)

	assert.NoError(t, err)
	assert.Equal(t, []string{"my-server", "--flag"}, a.ACPCommand)
	assert.Equal(t, agentdom.AgentScopeProject, a.AgentScope)
}

// TestAgentFromReadRow_MalformedACPCommand verifies that malformed
// acp_command JSONB surfaces as an error rather than being silently dropped
// (previously agentFromReadRow swallowed the json.Unmarshal error, returning
// an agent with an empty ACPCommand as if the column had simply been unset).
func TestAgentFromReadRow_MalformedACPCommand(t *testing.T) {
	row := agentRecord{
		ID:         uuid.New().String(),
		ProjectID:  strPtr(uuid.New().String()),
		AgentType:  "acp",
		ACPCommand: []byte(`not-valid-json`),
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}

	a, err := agentFromReadRow(row)

	assert.Error(t, err)
	assert.Nil(t, a)
}

// TestAgentFromReadRow_GlobalAgent verifies a global-scope agent row (NULL
// project_id, agent_scope='global') maps to the
// zero-value ProjectID sentinel (uuid.Nil) rather than erroring — the
// mustParseUUID(nil-safe) conversion path exercised by uuidFromNullable.
func TestAgentFromReadRow_GlobalAgent(t *testing.T) {
	row := agentRecord{
		ID:         uuid.New().String(),
		ProjectID:  nil,
		AgentScope: "global",
		AgentType:  "llm",
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}

	a, err := agentFromReadRow(row)

	assert.NoError(t, err)
	assert.Equal(t, uuid.Nil, a.ProjectID)
	assert.Equal(t, agentdom.AgentScopeGlobal, a.AgentScope)
}

// TestAgentToRecord_GlobalAgent verifies the inverse mapping: a domain Agent
// with ProjectID == uuid.Nil (global scope) serializes to a nil project_id
// record field rather than the all-zeros UUID string.
func TestAgentToRecord_GlobalAgent(t *testing.T) {
	a := &agentdom.Agent{
		ID:         uuid.New(),
		AgentScope: agentdom.AgentScopeGlobal,
		Handle:     "global-bot",
		Name:       "Global Bot",
		AgentType:  "llm",
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}

	rec, err := agentToRecord(a)

	assert.NoError(t, err)
	assert.Nil(t, rec.ProjectID)
}

// TestAgentTriggerTypesRoundTrip verifies the allowed_trigger_types JSONB
// column round-trips: nil stays NULL ("every trigger allowed"), a list is
// stored as a JSON array and read back as a non-nil list (an empty one
// included, which disables every trigger).
func TestAgentTriggerTypesRoundTrip(t *testing.T) {
	policy := []string{agentdom.TriggerChatMessage, agentdom.TriggerTaskAssigned}
	a := &agentdom.Agent{ID: uuid.New(), Handle: "bot", AgentType: "llm", AllowedTriggerTypes: &policy}

	rec, err := agentToRecord(a)
	assert.NoError(t, err)
	assert.JSONEq(t, `["chat_message","task_assigned"]`, string(rec.AllowedTriggerTypes))

	rec.ProjectID = strPtr(uuid.New().String())
	back, err := agentFromReadRow(rec)
	assert.NoError(t, err)
	assert.NotNil(t, back.AllowedTriggerTypes)
	assert.Equal(t, policy, *back.AllowedTriggerTypes)

	none := []string{}
	a.AllowedTriggerTypes = &none
	rec, err = agentToRecord(a)
	assert.NoError(t, err)
	back, err = agentFromReadRow(rec)
	assert.NoError(t, err)
	assert.NotNil(t, back.AllowedTriggerTypes)
	assert.Empty(t, *back.AllowedTriggerTypes)

	a.AllowedTriggerTypes = nil
	rec, err = agentToRecord(a)
	assert.NoError(t, err)
	assert.Nil(t, rec.AllowedTriggerTypes)
	back, err = agentFromReadRow(rec)
	assert.NoError(t, err)
	assert.Nil(t, back.AllowedTriggerTypes)
}

// TestAgentFromReadRow_MalformedTriggerTypes verifies an unreadable policy
// fails loudly instead of reading as "every trigger allowed".
func TestAgentFromReadRow_MalformedTriggerTypes(t *testing.T) {
	row := agentRecord{
		ID:                  uuid.New().String(),
		ProjectID:           strPtr(uuid.New().String()),
		AgentType:           "llm",
		AllowedTriggerTypes: []byte(`not-valid-json`),
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	a, err := agentFromReadRow(row)

	assert.Error(t, err)
	assert.Nil(t, a)
}
