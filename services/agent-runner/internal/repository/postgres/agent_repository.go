package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/hooks"
	"github.com/Paca-AI/agent-runner/internal/secret"
)

// ErrNotLLMAgent is returned by FindByID for an agent that exists but isn't
// agent_type='llm' or 'provider_cli' — this service only ever executes
// those two types (both run through the same goose-serve-over-ACP path;
// acp-type agents stay entirely on apps/cli instead), so a caller
// that reaches this for an acp agent has a routing bug upstream, not a
// data problem to paper over here. Name kept as-is despite now covering
// two types, not one — provider_cli reuses this exact same execution path
// and error handling, so "not (llm or provider_cli)" reads naturally
// enough as "not an [llm-serving-mechanism] agent" without a rename.
var ErrNotLLMAgent = errors.New("postgres: agent is not agent_type=llm or provider_cli")

type agentRecord struct {
	ID              uuid.UUID `db:"id"`
	Name            string    `db:"name"`
	Handle          string    `db:"handle"`
	AgentScope      string    `db:"agent_scope"`
	AgentType       string    `db:"agent_type"`
	LLMProvider     string    `db:"llm_provider"`
	LLMModel        string    `db:"llm_model"`
	LLMAPIKeySecret string    `db:"llm_api_key_secret"`
	LLMBaseURL      string    `db:"llm_base_url"`
	// CLIProvider/CLIModel/CLIAuthMode/CLIAPIKeySecret are provider_cli-only
	// — see agent.Config.CLIProvider's doc comment.
	CLIProvider       *string `db:"cli_provider"`
	CLIModel          string  `db:"cli_model"`
	CLIAuthMode       string  `db:"cli_auth_mode"`
	CLIAPIKeySecret   string  `db:"cli_api_key_secret"`
	SystemPrompt      string  `db:"system_prompt"`
	MaxIterations     int     `db:"max_iterations"`
	TimeoutMinutes    int     `db:"timeout_minutes"`
	GitCommitterName  string  `db:"git_committer_name"`
	GitCommitterEmail string  `db:"git_committer_email"`
	DockerEnabled     bool    `db:"docker_enabled"`
}

type mcpServerRecord struct {
	ServerName string          `db:"server_name"`
	Transport  string          `db:"transport"`
	Command    *string         `db:"command"`
	Args       json.RawMessage `db:"args"`
	URL        *string         `db:"url"`
	Env        json.RawMessage `db:"env"`
	Headers    json.RawMessage `db:"headers"`
	IsEnabled  bool            `db:"is_enabled"`
}

type skillRecord struct {
	SkillName    string          `db:"skill_name"`
	SkillContent string          `db:"skill_content"`
	Triggers     json.RawMessage `db:"triggers"`
	IsEnabled    bool            `db:"is_enabled"`
}

type envVarRecord struct {
	Key            string `db:"key"`
	EncryptedValue string `db:"encrypted_value"`
}

type hookRecord struct {
	ID             string `db:"id"`
	Event          string `db:"event"`
	Matcher        string `db:"matcher"`
	Command        string `db:"command"`
	TimeoutSeconds int    `db:"timeout_seconds"`
	Blocking       bool   `db:"blocking"`
	OnError        string `db:"on_error"`
	Enabled        bool   `db:"enabled"`
	Position       int    `db:"position"`
}

// AgentRepository reads llm-type agent configuration. Read-only — agent
// CRUD stays owned by services/api (see docs/architecture/service-
// boundaries.md's Boundary Rule); this service only ever reads what it
// needs to run a conversation.
type AgentRepository struct {
	db        *sqlx.DB
	encryptor *secret.Encryptor
}

// WithEncryptor decrypts the MCP env and header values services/api stores
// encrypted.
func (r *AgentRepository) WithEncryptor(enc *secret.Encryptor) *AgentRepository {
	r.encryptor = enc
	return r
}

// openValues decrypts every value of an MCP server's env or headers.
func (r *AgentRepository) openValues(values map[string]string) error {
	for name, stored := range values {
		plain, err := r.encryptor.Open(stored)
		if err != nil {
			return fmt.Errorf("decrypt %q: %w", name, err)
		}
		values[name] = plain
	}
	return nil
}

// NewAgentRepository builds an AgentRepository backed by db.
func NewAgentRepository(db *sqlx.DB) *AgentRepository {
	return &AgentRepository{db: db}
}

// FindByID loads one agent's full llm-type or provider_cli-type
// conversation config — the base row plus its MCP servers, skills,
// environment variables, and hooks (the same tables, and the same rows,
// regardless of which of those two types the agent is — see
// agent.Config.MCPServers' doc comment on why). Returns ErrNotLLMAgent for
// an acp-type agent and sql.ErrNoRows (via the underlying Get) for a
// missing/deleted one.
func (r *AgentRepository) FindByID(ctx context.Context, id uuid.UUID) (*agent.Config, error) {
	var rec agentRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT a.id, ac.name, a.handle,
		       CASE WHEN a.project_id IS NULL THEN 'global' ELSE 'project' END AS agent_scope,
		       a.agent_type, a.llm_provider, a.llm_model,
		       a.llm_api_key_secret, a.llm_base_url, a.system_prompt,
		       a.max_iterations, a.timeout_minutes,
		       a.git_committer_name, a.git_committer_email, a.docker_enabled,
		       a.cli_provider, a.cli_model, a.cli_auth_mode, a.cli_api_key_secret
		FROM agents a
		JOIN accounts ac ON ac.id = a.id
		WHERE a.id = $1 AND ac.deleted_at IS NULL
	`, id)
	if err != nil {
		return nil, fmt.Errorf("postgres: find agent %s: %w", id, err)
	}
	if rec.AgentType != agent.AgentTypeLLM && rec.AgentType != agent.AgentTypeProviderCLI {
		return nil, fmt.Errorf("postgres: agent %s: %w", id, ErrNotLLMAgent)
	}

	mcpServers, err := r.listMCPServers(ctx, id)
	if err != nil {
		return nil, err
	}
	skills, err := r.listSkills(ctx, id)
	if err != nil {
		return nil, err
	}
	envVars, err := r.listEnvVars(ctx, id)
	if err != nil {
		return nil, err
	}
	agentHooks, err := r.listHooks(ctx, id)
	if err != nil {
		return nil, err
	}

	return &agent.Config{
		ID:                rec.ID,
		Name:              rec.Name,
		Handle:            rec.Handle,
		AgentScope:        rec.AgentScope,
		AgentType:         rec.AgentType,
		LLMProvider:       rec.LLMProvider,
		LLMModel:          rec.LLMModel,
		LLMAPIKeySecret:   rec.LLMAPIKeySecret,
		LLMBaseURL:        rec.LLMBaseURL,
		CLIProvider:       derefOr(rec.CLIProvider, ""),
		CLIModel:          rec.CLIModel,
		CLIAuthMode:       rec.CLIAuthMode,
		CLIAPIKeySecret:   rec.CLIAPIKeySecret,
		SystemPrompt:      rec.SystemPrompt,
		MaxIterations:     rec.MaxIterations,
		TimeoutMinutes:    rec.TimeoutMinutes,
		GitCommitterName:  rec.GitCommitterName,
		GitCommitterEmail: rec.GitCommitterEmail,
		DockerEnabled:     rec.DockerEnabled,
		MCPServers:        mcpServers,
		Skills:            skills,
		EnvVars:           envVars,
		Hooks:             agentHooks,
	}, nil
}

func (r *AgentRepository) listMCPServers(ctx context.Context, agentID uuid.UUID) ([]agent.MCPServer, error) {
	var recs []mcpServerRecord
	err := r.db.SelectContext(ctx, &recs, `
		SELECT server_name, transport, command, args, url, env, headers, is_enabled
		FROM agent_mcp_servers WHERE agent_id = $1
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list mcp servers for agent %s: %w", agentID, err)
	}

	out := make([]agent.MCPServer, 0, len(recs))
	for _, rec := range recs {
		var args []string
		_ = json.Unmarshal(rec.Args, &args)
		var env map[string]string
		_ = json.Unmarshal(rec.Env, &env)
		var headers map[string]string
		_ = json.Unmarshal(rec.Headers, &headers)
		for _, values := range []map[string]string{env, headers} {
			if err := r.openValues(values); err != nil {
				return nil, fmt.Errorf("postgres: mcp server %q of agent %s: %w", rec.ServerName, agentID, err)
			}
		}
		out = append(out, agent.MCPServer{
			ServerName: rec.ServerName,
			Transport:  rec.Transport,
			Command:    derefOr(rec.Command, ""),
			Args:       args,
			URL:        derefOr(rec.URL, ""),
			Env:        env,
			Headers:    headers,
			IsEnabled:  rec.IsEnabled,
		})
	}
	return out, nil
}

func (r *AgentRepository) listSkills(ctx context.Context, agentID uuid.UUID) ([]agent.Skill, error) {
	var recs []skillRecord
	err := r.db.SelectContext(ctx, &recs, `
		SELECT skill_name, skill_content, triggers, is_enabled
		FROM agent_skills WHERE agent_id = $1
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list skills for agent %s: %w", agentID, err)
	}

	out := make([]agent.Skill, 0, len(recs))
	for _, rec := range recs {
		var triggers []string
		_ = json.Unmarshal(rec.Triggers, &triggers)
		out = append(out, agent.Skill{
			SkillName:    rec.SkillName,
			SkillContent: rec.SkillContent,
			Triggers:     triggers,
			IsEnabled:    rec.IsEnabled,
		})
	}
	return out, nil
}

func (r *AgentRepository) listHooks(ctx context.Context, agentID uuid.UUID) ([]hooks.Hook, error) {
	var recs []hookRecord
	err := r.db.SelectContext(ctx, &recs, `
		SELECT id::text, event, matcher, command, timeout_seconds, blocking, on_error, enabled, position
		FROM agent_hooks WHERE agent_id = $1
		ORDER BY position, id
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list hooks for agent %s: %w", agentID, err)
	}

	out := make([]hooks.Hook, 0, len(recs))
	for _, rec := range recs {
		out = append(out, hookFromRecord(rec))
	}
	return out, nil
}

func hookFromRecord(rec hookRecord) hooks.Hook {
	return hooks.Hook{
		ID:             rec.ID,
		Event:          hooks.Event(rec.Event),
		Matcher:        rec.Matcher,
		Command:        rec.Command,
		TimeoutSeconds: rec.TimeoutSeconds,
		Blocking:       rec.Blocking,
		OnError:        hooks.OnError(rec.OnError),
		Enabled:        rec.Enabled,
		Position:       rec.Position,
	}
}

func (r *AgentRepository) listEnvVars(ctx context.Context, agentID uuid.UUID) ([]agent.EnvVar, error) {
	var recs []envVarRecord
	err := r.db.SelectContext(ctx, &recs, `
		SELECT key, encrypted_value FROM agent_environment_variables WHERE agent_id = $1
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list env vars for agent %s: %w", agentID, err)
	}

	out := make([]agent.EnvVar, 0, len(recs))
	for _, rec := range recs {
		out = append(out, agent.EnvVar{Key: rec.Key, EncryptedValue: rec.EncryptedValue})
	}
	return out, nil
}

func derefOr(s *string, fallback string) string {
	if s == nil {
		return fallback
	}
	return *s
}

type acpAgentRecord struct {
	ID             uuid.UUID       `db:"id"`
	ProjectID      *uuid.UUID      `db:"project_id"`
	ACPProvider    *string         `db:"acp_provider"`
	ACPCommand     json.RawMessage `db:"acp_command"`
	ACPModel       string          `db:"acp_model"`
	ACPEffort      string          `db:"acp_effort"`
	ACPAutoApprove bool            `db:"acp_auto_approve"`
	TimeoutMinutes int             `db:"timeout_minutes"`
}

// FindByBridgeTokenHash resolves the acp-type agent whose current bridge
// token hashes to tokenHash — mirrors
// find_agent_by_bridge_token_hash, used to authenticate an incoming
// /agent-bridge/ws connection (see internal/acpbridge/server.go). Returns
// (nil, nil) — not an error — for a hash miss, a non-acp agent, or a
// soft-deleted one; sql.ErrNoRows is deliberately swallowed here rather
// than surfaced, since "no match" is an ordinary, expected outcome for an
// unauthenticated caller, not a data-layer failure.
func (r *AgentRepository) FindByBridgeTokenHash(ctx context.Context, tokenHash string) (*agent.ACPConfig, error) {
	var rec acpAgentRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT a.id, a.project_id, a.acp_provider, a.acp_command, a.acp_model, a.acp_effort, a.acp_auto_approve, a.timeout_minutes
		FROM agents a
		JOIN accounts ac ON ac.id = a.id AND ac.deleted_at IS NULL
		WHERE a.acp_bridge_token_hash = $1 AND a.agent_type = 'acp'
	`, tokenHash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("postgres: find agent by bridge token hash: %w", err)
	}
	return rec.toACPConfig()
}

// AgentGrantLive reports whether the OAuth grant still lets someone run the
// agent: its tokens are there and in use, and neither the agent nor the user
// who approved it has been deleted. services/api owns the table; revoking a
// sign-in deletes its rows. An expired token still counts, as a connection
// outlives the token that opened it.
func (r *AgentRepository) AgentGrantLive(ctx context.Context, agentID uuid.UUID, grantID string) (bool, error) {
	var live bool
	err := r.db.GetContext(ctx, &live, `
		SELECT EXISTS (
			SELECT 1 FROM oauth_tokens t
			JOIN accounts agent ON agent.id = t.account_id AND agent.deleted_at IS NULL
			JOIN accounts approver ON approver.id = t.granted_by AND approver.deleted_at IS NULL
			WHERE t.request_id = $1 AND t.account_id = $2 AND t.active
				AND t.kind IN ('access_token', 'refresh_token')
		)`, grantID, agentID)
	if err != nil {
		return false, fmt.Errorf("postgres: check grant of agent %s: %w", agentID, err)
	}
	return live, nil
}

// FindACPByID loads one acp-type agent's dispatch configuration by ID —
// used by acpdispatch to resolve the agent a trigger names, after the
// caller has already established (via handler.Handler's own agent_type
// lookup) that this agent is acp-type. Returns sql.ErrNoRows, via the
// underlying Get, for a missing/deleted agent or one that turns out not to
// be acp-type after all — that second case is a routing bug upstream, not
// something this method distinguishes from "not found".
func (r *AgentRepository) FindACPByID(ctx context.Context, id uuid.UUID) (*agent.ACPConfig, error) {
	var rec acpAgentRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT a.id, a.project_id, a.acp_provider, a.acp_command, a.acp_model, a.acp_effort, a.acp_auto_approve, a.timeout_minutes
		FROM agents a
		JOIN accounts ac ON ac.id = a.id AND ac.deleted_at IS NULL
		WHERE a.id = $1 AND a.agent_type = 'acp'
	`, id)
	if err != nil {
		return nil, fmt.Errorf("postgres: find acp agent %s: %w", id, err)
	}
	return rec.toACPConfig()
}

func (rec acpAgentRecord) toACPConfig() (*agent.ACPConfig, error) {
	var acpCommand []string
	if len(rec.ACPCommand) > 0 {
		if err := json.Unmarshal(rec.ACPCommand, &acpCommand); err != nil {
			return nil, fmt.Errorf("postgres: decode acp_command for agent %s: %w", rec.ID, err)
		}
	}
	return &agent.ACPConfig{
		ID:             rec.ID,
		ProjectID:      rec.ProjectID,
		ACPProvider:    derefOr(rec.ACPProvider, ""),
		ACPCommand:     acpCommand,
		ACPModel:       rec.ACPModel,
		ACPEffort:      rec.ACPEffort,
		ACPAutoApprove: rec.ACPAutoApprove,
		TimeoutMinutes: rec.TimeoutMinutes,
	}, nil
}
