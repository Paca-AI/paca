package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	roledom "github.com/Paca-AI/api/internal/domain/role"
)

// isAgentHandleViolation reports whether err is the workspace-wide agent
// handle uniqueness trigger's unique violation.
func isAgentHandleViolation(err error) bool {
	constraint, ok := uniqueViolationConstraint(err)
	return ok && constraint == "uq_agents_handle"
}

// -------------------------------------------------------------------------
// sqlx record types
// -------------------------------------------------------------------------

type agentRecord struct {
	ID                 string  `db:"id"`
	ProjectID          *string `db:"project_id"` // NULL for global-scope agents
	AgentScope         string  `db:"agent_scope"`
	Name               string  `db:"name"`
	Handle             string  `db:"handle"`
	Description        string  `db:"description"`
	AvatarKey          *string `db:"avatar_key"`
	AvatarThumbKey     *string `db:"avatar_thumb_key"`
	AgentType          string  `db:"agent_type"`
	LLMProvider        string  `db:"llm_provider"`
	LLMModel           string  `db:"llm_model"`
	LLMAPIKeySecret    string  `db:"llm_api_key_secret"`
	LLMBaseURL         string  `db:"llm_base_url"`
	ACPProvider        *string `db:"acp_provider"`
	ACPCommand         []byte  `db:"acp_command"`
	ACPModel           string  `db:"acp_model"`
	ACPEffort          string  `db:"acp_effort"`
	ACPAutoApprove     bool    `db:"acp_auto_approve"`
	ACPBridgeTokenHash *string `db:"acp_bridge_token_hash"`
	// HasMCPAPIKey is derived: the agent has an active person-generated key
	// (an api_keys row named 'MCP key'); keys the agent-runner derives for the
	// agent itself are not counted.
	HasMCPAPIKey bool `db:"has_mcp_api_key"`
	// CLIProvider/CLIModel/CLIAuthMode/CLIAPIKeySecret/CLILoginVerifiedAt
	// are provider_cli-only — see agentdom.Agent.CLIProvider's doc comment.
	CLIProvider        *string    `db:"cli_provider"`
	CLIModel           string     `db:"cli_model"`
	CLIAuthMode        string     `db:"cli_auth_mode"`
	CLIAPIKeySecret    string     `db:"cli_api_key_secret"`
	CLILoginVerifiedAt *time.Time `db:"cli_login_verified_at"`
	SystemPrompt       string     `db:"system_prompt"`
	MaxIterations      int        `db:"max_iterations"`
	TimeoutMinutes     int        `db:"timeout_minutes"`
	GitCommitterName   string     `db:"git_committer_name"`
	GitCommitterEmail  string     `db:"git_committer_email"`
	DockerEnabled      bool       `db:"docker_enabled"`
	ParallelismLimit   int        `db:"parallelism_limit"`
	// DefaultEnvironmentID references environments(id) — see
	// agentdom.Agent.DefaultEnvironmentID's doc comment. NULL for global-scope
	// agents (enforced by the service layer, not a DB constraint).
	DefaultEnvironmentID *string `db:"default_environment_id"`
	// DefaultFolderID references environment_folders(id) — see
	// agentdom.Agent.DefaultFolderID's doc comment. NULL unless
	// DefaultEnvironmentID is also set (enforced by the service layer, not
	// a DB constraint).
	DefaultFolderID *string    `db:"default_folder_id"`
	CreatedBy       *string    `db:"created_by"`
	CreatedAt       time.Time  `db:"created_at"`
	UpdatedAt       time.Time  `db:"updated_at"`
	DeletedAt       *time.Time `db:"deleted_at"`
	MemberID        *string    `db:"member_id"` // populated when joining with project_members

	// AssignedCommentTrigger/AssignedCommentWindowMinutes — see
	// agentdom.Agent's fields of the same names (migration 000100).
	AssignedCommentTrigger       bool `db:"assigned_comment_trigger"`
	AssignedCommentWindowMinutes int  `db:"assigned_comment_window_minutes"`

	// Per-trigger-type switches — see agentdom.Agent's fields of the same
	// names (migration 000114).
	TriggerTaskAssigned      bool `db:"trigger_task_assigned"`
	TriggerCommentMention    bool `db:"trigger_comment_mention"`
	TriggerDescriptionWrite  bool `db:"trigger_description_write"`
	TriggerAutomationMessage bool `db:"trigger_automation_message"`
	TriggerChatMessage       bool `db:"trigger_chat_message"`

	AllowedProjectIDs []byte `db:"allowed_project_ids"`
}

type agentMCPServerRecord struct {
	ID         string    `db:"id"`
	AgentID    string    `db:"agent_id"`
	ServerName string    `db:"server_name"`
	Transport  string    `db:"transport"`
	Command    *string   `db:"command"`
	Args       []byte    `db:"args"`
	URL        *string   `db:"url"`
	Env        []byte    `db:"env"`
	Headers    []byte    `db:"headers"`
	IsEnabled  bool      `db:"is_enabled"`
	CreatedAt  time.Time `db:"created_at"`
	UpdatedAt  time.Time `db:"updated_at"`
}

type agentEnvVarRecord struct {
	ID             string    `db:"id"`
	AgentID        string    `db:"agent_id"`
	Key            string    `db:"key"`
	EncryptedValue string    `db:"encrypted_value"`
	CreatedAt      time.Time `db:"created_at"`
	UpdatedAt      time.Time `db:"updated_at"`
}

type agentSkillRecord struct {
	ID           string    `db:"id"`
	AgentID      string    `db:"agent_id"`
	SkillName    string    `db:"skill_name"`
	SkillSource  string    `db:"skill_source"`
	SkillContent string    `db:"skill_content"`
	SourceURL    *string   `db:"source_url"`
	Triggers     []byte    `db:"triggers"`
	IsEnabled    bool      `db:"is_enabled"`
	CreatedAt    time.Time `db:"created_at"`
	UpdatedAt    time.Time `db:"updated_at"`
}

type agentHookRecord struct {
	ID             string    `db:"id"`
	AgentID        string    `db:"agent_id"`
	Event          string    `db:"event"`
	Matcher        string    `db:"matcher"`
	Command        string    `db:"command"`
	TimeoutSeconds int       `db:"timeout_seconds"`
	Blocking       bool      `db:"blocking"`
	OnError        string    `db:"on_error"`
	Enabled        bool      `db:"enabled"`
	Position       int       `db:"position"`
	CreatedAt      time.Time `db:"created_at"`
	UpdatedAt      time.Time `db:"updated_at"`
}

type agentConversationRecord struct {
	ID                  string  `db:"id"`
	AgentID             string  `db:"agent_id"`
	ProjectID           *string `db:"project_id"` // NULL for a global-chat conversation
	TriggerType         string  `db:"trigger_type"`
	TaskID              *string `db:"task_id"`
	CommentID           *string `db:"comment_id"`
	ChatSessionID       *string `db:"chat_session_id"`
	TriggeredByMemberID *string `db:"triggered_by_member_id"`
	ActorAccountID      *string `db:"actor_account_id"`
	Audience            string  `db:"audience"`
	Status              string  `db:"status"`
	// EnvironmentID/EnvironmentFolderID replace the old container_id/
	// host_port/repo_clone_url/branch_name/persistence_dir columns (migration
	// 000042_add_environments.sql) — see
	// agentdom.AgentConversation.EnvironmentID's doc comment.
	EnvironmentID       *string    `db:"environment_id"`
	EnvironmentFolderID *string    `db:"environment_folder_id"`
	IterationCount      int64      `db:"iteration_count"`
	InputTokens         int64      `db:"input_tokens"`
	OutputTokens        int64      `db:"output_tokens"`
	TotalTokens         int64      `db:"total_tokens"`
	CostUSD             *float64   `db:"cost_usd"`
	ErrorMessage        *string    `db:"error_message"`
	InterruptReason     *string    `db:"interrupt_reason"`
	RetryOfConvID       *string    `db:"retry_of_conversation_id"`
	RepoPluginID        *string    `db:"repo_plugin_id"`
	PRUrl               *string    `db:"pr_url"`
	Title               *string    `db:"title"`
	TitleSetByUser      bool       `db:"title_set_by_user"`
	DeletedAt           *time.Time `db:"deleted_at"`
	StartedAt           *time.Time `db:"started_at"`
	FinishedAt          *time.Time `db:"finished_at"`
	CreatedAt           time.Time  `db:"created_at"`
	UpdatedAt           time.Time  `db:"updated_at"`
}

type agentConversationEventRecord struct {
	ID             string    `db:"id"`
	ConversationID string    `db:"conversation_id"`
	EventIndex     int       `db:"event_index"`
	EventType      string    `db:"event_type"`
	EventSource    string    `db:"event_source"`
	Payload        []byte    `db:"payload"`
	CreatedAt      time.Time `db:"created_at"`
}

type agentChatSessionRecord struct {
	ID             string     `db:"id"`
	AgentID        string     `db:"agent_id"`
	ProjectID      *string    `db:"project_id"` // NULL for a global chat session
	MemberID       *string    `db:"member_id"`  // NULL for a global chat session
	ActorAccountID *string    `db:"actor_account_id"`
	Title          *string    `db:"title"`
	LastMessageAt  *time.Time `db:"last_message_at"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
}

// -------------------------------------------------------------------------
// Repository
// -------------------------------------------------------------------------

// AgentRepository is the sqlx implementation of agentdom.Repository.
type AgentRepository struct {
	db *sqlx.DB
}

// NewAgentRepository returns a new AgentRepository.
func NewAgentRepository(db *sqlx.DB) *AgentRepository {
	return &AgentRepository{db: db}
}

// agentSelectColsBase reads an agent: its own columns from agents (alias a)
// and the shared identity (name, avatar, timestamps, soft-delete) from the
// accounts row (alias ac), so every query using it must FROM agentFrom.
// agent_scope is derived from project_id (NULL = global agent).
const agentSelectColsBase = `a.id, a.project_id,
	CASE WHEN a.project_id IS NULL THEN 'global' ELSE 'project' END AS agent_scope,
	ac.name, a.handle, ac.avatar_key, ac.avatar_thumb_key, a.agent_type, a.llm_provider, a.llm_model,
	a.llm_api_key_secret, a.llm_base_url, a.acp_provider, a.acp_command, a.acp_model, a.acp_effort, a.acp_auto_approve, a.acp_bridge_token_hash,
	EXISTS (SELECT 1 FROM api_keys k WHERE k.account_id = a.id AND k.name = 'MCP key' AND k.revoked_at IS NULL) AS has_mcp_api_key,
	a.system_prompt,
	a.max_iterations, a.timeout_minutes, a.parallelism_limit,
	a.assigned_comment_trigger, a.assigned_comment_window_minutes,
	a.trigger_task_assigned, a.trigger_comment_mention, a.trigger_description_write,
	a.trigger_automation_message, a.trigger_chat_message,
	a.git_committer_name, a.git_committer_email, a.docker_enabled, a.default_environment_id, a.default_folder_id, ac.created_by, ac.created_at, ac.updated_at, ac.deleted_at,
	a.cli_provider, a.cli_model, a.cli_auth_mode, a.cli_api_key_secret, a.cli_login_verified_at, ac.description, a.allowed_project_ids`

// agentFrom is the FROM clause of every agent read: the extension row joined
// to its account.
const agentFrom = `agents a JOIN accounts ac ON ac.id = a.id`

// agentSelectCols is used with a JOIN/LEFT JOIN against project_members
// aliased pm, populating member_id from that join.
const agentSelectCols = agentSelectColsBase + `, pm.id AS member_id`

// agentSelectColsNoMember is used when there is no single project_members
// row to join against (a global agent listed/looked-up outside any one
// project's context) — member_id is meaningless there.
const agentSelectColsNoMember = agentSelectColsBase + `, NULL::uuid AS member_id`

// uuidFromNullable converts a nullable DB string column to uuid.UUID, using
// uuid.Nil for NULL — the zero-value sentinel this package uses for "no
// project" / "no member" (see Agent.ProjectID, AgentChatSession.MemberID),
// mirroring the existing ProjectMember.UserID convention.
func uuidFromNullable(s *string) uuid.UUID {
	if s == nil {
		return uuid.Nil
	}
	return mustParseUUID(*s)
}

// nullableUUIDString converts a uuid.UUID to a nullable DB string column,
// treating uuid.Nil as NULL — the inverse of uuidFromNullable.
func nullableUUIDString(id uuid.UUID) *string {
	if id == uuid.Nil {
		return nil
	}
	s := id.String()
	return &s
}

// uuidOrNil dereferences an optional *uuid.UUID (the domain layer's own
// "unset" convention for a field like PendingTrigger.EnvironmentFolderID),
// returning uuid.Nil for a nil pointer — pairs with nullableUUIDString to
// round-trip an optional UUID field through a nullable DB column in one
// expression, e.g. nullableUUIDString(uuidOrNil(folderID)).
func uuidOrNil(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

// -------------------------------------------------------------------------
// Agents
// -------------------------------------------------------------------------

// defaultAgentPageSize is the page size agent lists use when none is given.
const defaultAgentPageSize = 30

// agentFilterSQL appends the search and id conditions of f to a query whose
// agent and account rows are aliased a and ac, adding their arguments to sink.
func agentFilterSQL(f agentdom.AgentFilter, sink *argList) string {
	var q string
	for _, word := range strings.Fields(f.Search) {
		p := sink.addArg("%" + escapeLike(word) + "%")
		q += ` AND (LOWER(ac.name) LIKE LOWER(` + p + `) ESCAPE '\' OR LOWER(a.handle) LIKE LOWER(` + p + `) ESCAPE '\' OR LOWER(COALESCE(ac.description, '')) LIKE LOWER(` + p + `) ESCAPE '\')`
	}
	if len(f.IDs) > 0 {
		ids := make([]string, len(f.IDs))
		for i, id := range f.IDs {
			ids[i] = id.String()
		}
		q += ` AND a.id = ANY(` + sink.addArg(ids) + `::uuid[])`
	}
	if f.AllowedInProject != nil {
		q += ` AND (a.allowed_project_ids IS NULL OR a.allowed_project_ids @> to_jsonb(` + sink.addArg(f.AllowedInProject.String()) + `::text))`
	}
	return q
}

// agentCursorSQL resumes the (LOWER(name), id) ordering after the cursor.
func agentCursorSQL(cursorAfter *string, sink *argList) (string, error) {
	if cursorAfter == nil {
		return "", nil
	}
	name, id, err := agentdom.DecodeAgentCursor(*cursorAfter)
	if err != nil {
		return "", err
	}
	return ` AND (LOWER(ac.name), a.id) > (LOWER(` + sink.addArg(name) + `::text), ` + sink.addArg(id.String()) + `::uuid)`, nil
}

// ListAgents returns one page of the agents visible in the given project: its
// own project-scoped agents, plus any global agents currently invited into it
// (i.e. with an active project_members row there). Filtering through the
// project_members join rather than agents.project_id directly is what makes
// invited global agents show up here — a global agent's own project_id is
// always NULL. Pages are ordered by (LOWER(name), id).
//
// filter.Scope narrows the result to just that AgentScope; the zero value
// applies no filter and returns both.
func (r *AgentRepository) ListAgents(ctx context.Context, projectID uuid.UUID, filter agentdom.AgentFilter, cursorAfter *string, limit int) ([]*agentdom.Agent, bool, error) {
	if limit <= 0 {
		limit = defaultAgentPageSize
	}
	return r.listAgents(ctx, projectID, filter, cursorAfter, &limit)
}

// ListAllAgents returns every agent visible in the given project, optionally
// narrowed to one scope. Not exposed over the API.
func (r *AgentRepository) ListAllAgents(ctx context.Context, projectID uuid.UUID, scope agentdom.AgentScope) ([]*agentdom.Agent, error) {
	agents, _, err := r.listAgents(ctx, projectID, agentdom.AgentFilter{Scope: scope}, nil, nil)
	return agents, err
}

// listAgents is the shared project listing: a nil limit returns every match.
func (r *AgentRepository) listAgents(ctx context.Context, projectID uuid.UUID, filter agentdom.AgentFilter, cursorAfter *string, limit *int) ([]*agentdom.Agent, bool, error) {
	query := `
		SELECT ` + agentSelectCols + `
		FROM ` + agentFrom + `
		JOIN project_members pm ON pm.account_id = a.id AND pm.deleted_at IS NULL AND pm.project_id = $1
		WHERE ac.deleted_at IS NULL`
	sink := &argList{args: []any{projectID.String()}}
	if filter.Scope != "" {
		query += " AND (CASE WHEN a.project_id IS NULL THEN 'global' ELSE 'project' END) = " + sink.addArg(string(filter.Scope))
	}
	// The caller's IAM scope narrows the query itself, so an agent the caller
	// may not read never leaves the database.
	clause, none, err := scopeSQL(ctx, "agent", agentScopeColumns, sink)
	if err != nil {
		return nil, false, err
	}
	if none {
		return []*agentdom.Agent{}, false, nil
	}
	if clause != "" {
		query += " AND " + clause
	}
	query += agentFilterSQL(filter, sink)
	if limit != nil {
		cur, err := agentCursorSQL(cursorAfter, sink)
		if err != nil {
			return nil, false, err
		}
		query += cur
	}
	query += ` ORDER BY LOWER(ac.name), a.id`
	if limit != nil {
		query += ` LIMIT ` + sink.addArg(*limit+1)
	}

	var rows []agentRecord
	if err := r.db.SelectContext(ctx, &rows, query, sink.args...); err != nil {
		return nil, false, err
	}
	hasMore := false
	if limit != nil && len(rows) > *limit {
		hasMore = true
		rows = rows[:*limit]
	}
	result := make([]*agentdom.Agent, 0, len(rows))
	for _, row := range rows {
		a, err := agentFromReadRow(row)
		if err != nil {
			return nil, false, err
		}
		result = append(result, a)
	}
	return result, hasMore, nil
}

// ListGlobalAgents returns one page of the global-scope agents (agent_scope =
// 'global'), ordered by (LOWER(name), id), with their platform roles.
func (r *AgentRepository) ListGlobalAgents(ctx context.Context, filter agentdom.AgentFilter, cursorAfter *string, limit int) ([]*agentdom.Agent, bool, error) {
	if limit <= 0 {
		limit = defaultAgentPageSize
	}
	return r.listGlobalAgents(ctx, filter, cursorAfter, &limit)
}

// ListAllGlobalAgents returns every global-scope agent within the caller's
// scope, when one is attached to ctx. Not exposed over the API.
func (r *AgentRepository) ListAllGlobalAgents(ctx context.Context) ([]*agentdom.Agent, error) {
	agents, _, err := r.listGlobalAgents(ctx, agentdom.AgentFilter{}, nil, nil)
	return agents, err
}

func (r *AgentRepository) listGlobalAgents(ctx context.Context, filter agentdom.AgentFilter, cursorAfter *string, limit *int) ([]*agentdom.Agent, bool, error) {
	query := `
		SELECT ` + agentSelectColsNoMember + `
		FROM ` + agentFrom + `
		WHERE a.project_id IS NULL AND ac.deleted_at IS NULL`
	sink := &argList{}
	// As in listAgents. Auto mode and the chat picker attach the agents the
	// caller may chat with.
	clause, none, err := scopeSQL(ctx, "agent", agentScopeColumns, sink)
	if err != nil {
		return nil, false, err
	}
	if none {
		return []*agentdom.Agent{}, false, nil
	}
	if clause != "" {
		query += " AND " + clause
	}
	query += agentFilterSQL(filter, sink)
	if limit != nil {
		cur, err := agentCursorSQL(cursorAfter, sink)
		if err != nil {
			return nil, false, err
		}
		query += cur
	}
	query += ` ORDER BY LOWER(ac.name), a.id`
	if limit != nil {
		query += ` LIMIT ` + sink.addArg(*limit+1)
	}

	var rows []agentRecord
	if err := r.db.SelectContext(ctx, &rows, query, sink.args...); err != nil {
		return nil, false, err
	}
	hasMore := false
	if limit != nil && len(rows) > *limit {
		hasMore = true
		rows = rows[:*limit]
	}
	result := make([]*agentdom.Agent, 0, len(rows))
	for _, row := range rows {
		a, err := agentFromReadRow(row)
		if err != nil {
			return nil, false, err
		}
		result = append(result, a)
	}
	if err := r.loadGlobalAgentRoles(ctx, result); err != nil {
		return nil, false, err
	}
	return result, hasMore, nil
}

// loadGlobalAgentRoles fills Roles on global agents: the platform roles
// attached to each, sorted by name.
func (r *AgentRepository) loadGlobalAgentRoles(ctx context.Context, agents []*agentdom.Agent) error {
	if len(agents) == 0 {
		return nil
	}
	ids := make([]string, len(agents))
	byID := make(map[string]*agentdom.Agent, len(agents))
	for i, a := range agents {
		ids[i] = a.ID.String()
		byID[a.ID.String()] = a
		a.Roles = []roledom.Summary{}
	}
	var rows []struct {
		AgentID string `db:"agent_id"`
		ID      string `db:"id"`
		Name    string `db:"name"`
	}
	if err := r.db.SelectContext(ctx, &rows, `
		SELECT ra.account_id::text AS agent_id, ro.id::text AS id, ro.name
		FROM role_attachments ra JOIN roles ro ON ro.id = ra.role_id
		WHERE ra.project_id IS NULL AND ra.account_id = ANY($1::uuid[])
		ORDER BY ro.name, ro.id`, ids); err != nil {
		return err
	}
	for _, row := range rows {
		if a := byID[row.AgentID]; a != nil {
			a.Roles = append(a.Roles, roledom.Summary{ID: mustParseUUID(row.ID), Name: row.Name})
		}
	}
	return nil
}

// FindAgentByID returns a single agent with its MCP servers and skills.
// member_id is only meaningful for a project-scoped agent (which has at
// most one active project_members row); a global agent can have many, so
// this arbitrarily picks one via LIMIT 1 rather than leaving row order
// undefined — callers resolving a global agent's project membership should
// use ListInvitedProjectIDs instead of this method's MemberID field.
func (r *AgentRepository) FindAgentByID(ctx context.Context, id uuid.UUID) (*agentdom.Agent, error) {
	var row agentRecord
	err := r.db.GetContext(ctx, &row, `
		SELECT `+agentSelectCols+`
		FROM `+agentFrom+`
		LEFT JOIN project_members pm ON pm.account_id = a.id AND pm.deleted_at IS NULL
		WHERE a.id = $1 AND ac.deleted_at IS NULL
		LIMIT 1`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, agentdom.ErrAgentNotFound
	}
	if err != nil {
		return nil, err
	}
	agent, err := agentFromReadRow(row)
	if err != nil {
		return nil, err
	}
	// Load MCP servers and skills
	mcpServers, err := r.ListMCPServers(ctx, id)
	if err != nil {
		return nil, err
	}
	skills, err := r.ListSkills(ctx, id)
	if err != nil {
		return nil, err
	}
	envVars, err := r.ListEnvVars(ctx, id)
	if err != nil {
		return nil, err
	}
	hooks, err := r.ListHooks(ctx, id)
	if err != nil {
		return nil, err
	}
	agent.MCPServers = mcpServers
	agent.Skills = skills
	agent.EnvVars = envVars
	agent.Hooks = hooks
	if agent.AgentScope == agentdom.AgentScopeGlobal {
		if err := r.loadGlobalAgentRoles(ctx, []*agentdom.Agent{agent}); err != nil {
			return nil, err
		}
	}
	return agent, nil
}

// FindVisibleAgentInProject returns a single agent by ID, restricted to
// those visible in projectID: its own project-scoped agent, or a global
// agent currently invited into it — same project_members join as
// ListAgents (see its doc comment for why joining, not filtering on
// a.project_id, is what makes an invited global agent resolvable here).
func (r *AgentRepository) FindVisibleAgentInProject(ctx context.Context, projectID, agentID uuid.UUID) (*agentdom.Agent, error) {
	var row agentRecord
	err := r.db.GetContext(ctx, &row, `
		SELECT `+agentSelectCols+`
		FROM `+agentFrom+`
		JOIN project_members pm ON pm.account_id = a.id AND pm.deleted_at IS NULL AND pm.project_id = $1
		WHERE a.id = $2 AND ac.deleted_at IS NULL`,
		projectID.String(), agentID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, agentdom.ErrAgentNotFound
	}
	if err != nil {
		return nil, err
	}
	agent, err := agentFromReadRow(row)
	if err != nil {
		return nil, err
	}
	mcpServers, err := r.ListMCPServers(ctx, agentID)
	if err != nil {
		return nil, err
	}
	skills, err := r.ListSkills(ctx, agentID)
	if err != nil {
		return nil, err
	}
	envVars, err := r.ListEnvVars(ctx, agentID)
	if err != nil {
		return nil, err
	}
	hooks, err := r.ListHooks(ctx, agentID)
	if err != nil {
		return nil, err
	}
	agent.MCPServers = mcpServers
	agent.Skills = skills
	agent.EnvVars = envVars
	agent.Hooks = hooks
	return agent, nil
}

// FindAgentByHandle returns an agent by its handle among those visible in a
// project: its own project-scoped agents, plus any global agents currently
// invited into it — resolved via the project_members join (see ListAgents'
// doc comment for why joining rather than filtering on a.project_id
// directly matters for global agents). Used for @mention resolution.
func (r *AgentRepository) FindAgentByHandle(ctx context.Context, projectID uuid.UUID, handle string) (*agentdom.Agent, error) {
	var row agentRecord
	err := r.db.GetContext(ctx, &row, `
		SELECT `+agentSelectCols+`
		FROM `+agentFrom+`
		JOIN project_members pm ON pm.account_id = a.id AND pm.deleted_at IS NULL AND pm.project_id = $1
		WHERE a.handle = $2 AND ac.deleted_at IS NULL`,
		projectID.String(), handle)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, agentdom.ErrAgentNotFound
	}
	if err != nil {
		return nil, err
	}
	return agentFromReadRow(row)
}

// CreateAgent inserts a new agent: its account row and its agents row.
func (r *AgentRepository) CreateAgent(ctx context.Context, a *agentdom.Agent) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		return insertAgentTx(ctx, tx, a)
	})
}

// insertAgentTx writes the account and the agents row of a new agent.
func insertAgentTx(ctx context.Context, tx *sqlx.Tx, a *agentdom.Agent) error {
	row, err := agentRow(a)
	if err != nil {
		return err
	}
	if err := insertAccount(ctx, tx, accountInsert{
		ID: a.ID, Kind: accountdom.KindAgent, Name: a.Name, Description: a.Description,
		AvatarKey: a.AvatarKey, ThumbKey: a.AvatarThumbKey, CreatedBy: a.CreatedBy,
		CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}); err != nil {
		return err
	}
	err = insertRows(ctx, tx, insertAgentsSQL, "", [][]any{row})
	if err != nil && isAgentHandleViolation(err) {
		return agentdom.ErrAgentHandleTaken
	}
	return err
}

const insertAgentsSQL = `
	INSERT INTO agents (id, project_id, handle, agent_type, llm_provider, llm_model,
		  llm_api_key_secret, llm_base_url, acp_provider, acp_command, system_prompt,
		  max_iterations, timeout_minutes, parallelism_limit,
		  git_committer_name, git_committer_email, docker_enabled, default_environment_id, default_folder_id,
		  cli_provider, cli_model, cli_auth_mode, cli_api_key_secret, cli_login_verified_at,
		  acp_model, acp_effort, assigned_comment_trigger, assigned_comment_window_minutes,
		  trigger_task_assigned, trigger_comment_mention, trigger_description_write,
		  trigger_automation_message, trigger_chat_message, allowed_project_ids, acp_auto_approve)
	VALUES `

// agentRow is a's values in insertAgentsSQL's column order.
func agentRow(a *agentdom.Agent) ([]any, error) {
	rec, err := agentToRecord(a)
	if err != nil {
		return nil, err
	}
	allowlist, err := allowlistJSON(a.AllowedProjectIDs)
	if err != nil {
		return nil, err
	}
	return []any{
		rec.ID, rec.ProjectID, rec.Handle, rec.AgentType,
		rec.LLMProvider, rec.LLMModel, rec.LLMAPIKeySecret, rec.LLMBaseURL,
		rec.ACPProvider, rec.ACPCommand,
		rec.SystemPrompt,
		rec.MaxIterations, rec.TimeoutMinutes, rec.ParallelismLimit,
		rec.GitCommitterName, rec.GitCommitterEmail, rec.DockerEnabled, rec.DefaultEnvironmentID, rec.DefaultFolderID,
		rec.CLIProvider, rec.CLIModel, rec.CLIAuthMode, rec.CLIAPIKeySecret, rec.CLILoginVerifiedAt,
		rec.ACPModel, rec.ACPEffort, rec.AssignedCommentTrigger, rec.AssignedCommentWindowMinutes,
		rec.TriggerTaskAssigned, rec.TriggerCommentMention, rec.TriggerDescriptionWrite,
		rec.TriggerAutomationMessage, rec.TriggerChatMessage, allowlist, rec.ACPAutoApprove,
	}, nil
}

// UpdateAgent patches the mutable fields of an existing agent.
// The API keys are written in the same transaction as the rest of the fields,
// so no partial update is possible; an empty key clears the stored one.
func (r *AgentRepository) UpdateAgent(ctx context.Context, a *agentdom.Agent) error {
	rec, err := agentToRecord(a)
	if err != nil {
		return err
	}
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := updateAccountProfile(ctx, tx, a.ID, a.Name, &a.Description, a.AvatarKey, a.AvatarThumbKey, time.Now()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE agents SET
			  handle=$1, llm_provider=$2, llm_model=$3, llm_base_url=$4,
			  acp_provider=$5, acp_command=$6,
			  system_prompt=$7,
			  max_iterations=$8, timeout_minutes=$9,
			  git_committer_name=$10, git_committer_email=$11, docker_enabled=$12,
			  default_environment_id=$13, default_folder_id=$14,
			  cli_provider=$15, cli_model=$16, cli_auth_mode=$17, parallelism_limit=$18,
			  acp_model=$19, acp_effort=$20,
			  assigned_comment_trigger=$21, assigned_comment_window_minutes=$22,
			  trigger_task_assigned=$23, trigger_comment_mention=$24,
			  trigger_description_write=$25, trigger_automation_message=$26,
			  trigger_chat_message=$27, acp_auto_approve=$28
			WHERE id=$29`,
			a.Handle, a.LLMProvider, a.LLMModel, a.LLMBaseURL,
			rec.ACPProvider, rec.ACPCommand,
			a.SystemPrompt,
			a.MaxIterations, a.TimeoutMinutes,
			a.GitCommitterName, a.GitCommitterEmail, a.DockerEnabled,
			rec.DefaultEnvironmentID, rec.DefaultFolderID,
			rec.CLIProvider, rec.CLIModel, rec.CLIAuthMode, a.ParallelismLimit,
			rec.ACPModel, rec.ACPEffort,
			a.AssignedCommentTrigger, a.AssignedCommentWindowMinutes,
			a.TriggerTaskAssigned, a.TriggerCommentMention,
			a.TriggerDescriptionWrite, a.TriggerAutomationMessage,
			a.TriggerChatMessage, rec.ACPAutoApprove, a.ID.String(),
		)
		if err != nil {
			if isAgentHandleViolation(err) {
				return agentdom.ErrAgentHandleTaken
			}
			return err
		}
		// Every read loads both keys, so writing them back is safe, and an empty
		// one has to clear the stored key: the service lets the base URL or
		// provider change on that basis (GHSA-q6g7-6rw4-r4ff HIGH-04).
		//
		// cli_login_verified_at is deliberately NOT touched by the general
		// UpdateAgent path — only SetCLILoginVerifiedAt writes it, so an
		// unrelated name/model edit never resets or backdates a previously
		// verified login.
		_, err = tx.ExecContext(ctx, `UPDATE agents SET llm_api_key_secret=$1, cli_api_key_secret=$2 WHERE id=$3`,
			a.LLMAPIKeySecret, a.CLIAPIKeySecret, a.ID.String())
		return err
	})
}

// allowlistJSON encodes a project allowlist for agents.allowed_project_ids;
// nil (unrestricted) is stored as NULL.
func allowlistJSON(ids *[]uuid.UUID) (any, error) {
	if ids == nil {
		return nil, nil
	}
	b, err := json.Marshal(append([]uuid.UUID{}, *ids...))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// SetAllowedProjectIDs replaces a global agent's project allowlist. The agent
// leaves and joins the projects of its groups accordingly.
func (r *AgentRepository) SetAllowedProjectIDs(ctx context.Context, agentID uuid.UUID, ids *[]uuid.UUID) error {
	v, err := allowlistJSON(ids)
	if err != nil {
		return err
	}
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		// The account before its groups, as when somebody is put into one. That
		// also keeps the agent from joining another group meanwhile.
		if _, err := tx.ExecContext(ctx, `SELECT 1 FROM accounts WHERE id = $1 FOR NO KEY UPDATE`, agentID); err != nil {
			return err
		}
		groups, err := lockGroupsOfTx(ctx, tx, agentID)
		if err != nil {
			return err
		}
		return changeGroupAccessTx(ctx, tx, accessOfAccount, agentID, groups, func() error {
			_, err := tx.ExecContext(ctx,
				`UPDATE agents SET allowed_project_ids=$1::jsonb WHERE id=$2 AND project_id IS NULL`,
				v, agentID.String())
			return err
		})
	})
}

// SoftDeleteAgent marks the agent's account deleted.
func (r *AgentRepository) SoftDeleteAgent(ctx context.Context, id uuid.UUID) error {
	return softDeleteAccount(ctx, r.db, id, time.Now())
}

// SetACPBridgeTokenHash stores the SHA-256 hash of a newly generated
// local-bridge auth token, replacing any previous one.
func (r *AgentRepository) SetACPBridgeTokenHash(ctx context.Context, agentID uuid.UUID, hash string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE agents SET acp_bridge_token_hash=$1 WHERE id=$2`,
		hash, agentID.String(),
	)
	return err
}

// ReplaceAPIKeyHash gives the agent a single person-generated key (the 'MCP key'
// shown once in the UI): the previous one is revoked and a new one, with the
// given SHA-256 hash, is inserted, so the old key stops authenticating the
// moment this returns. Keys of other names (the agent-runner's own) are left
// alone.
func (r *AgentRepository) ReplaceAPIKeyHash(ctx context.Context, agentID uuid.UUID, hash string) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE api_keys SET revoked_at = NOW() WHERE account_id = $1 AND name = 'MCP key' AND revoked_at IS NULL`, agentID.String()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO api_keys (account_id, name, key_prefix, key_hash, created_by)
			VALUES ($1, 'MCP key', '', $2, NULL)`, agentID.String(), hash)
		return err
	})
}

// SetCLILoginVerifiedAt records that a provider_cli agent's CLI login was
// just confirmed. Deliberately its own single-column UPDATE, never folded
// into the general UpdateAgent path — see that method's own comment on
// cli_login_verified_at for why.
func (r *AgentRepository) SetCLILoginVerifiedAt(ctx context.Context, agentID uuid.UUID, t time.Time) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE agents SET cli_login_verified_at=$1 WHERE id=$2`,
		t, agentID.String(),
	)
	return err
}

// SetAgentMemberID is a no-op; membership is derived from project_members JOIN.
func (r *AgentRepository) SetAgentMemberID(_ context.Context, _, _ uuid.UUID) error {
	// Member ID is derived from the project_members table by JOIN; no separate column needed.
	return nil
}

// CreateAgentWithMembership atomically inserts the agent, its project_members
// row and the project-scoped attachments of roleIDs within a single database
// transaction. roledom.ErrNotAttachable when a role does not exist or cannot
// be attached in the project.
func (r *AgentRepository) CreateAgentWithMembership(ctx context.Context, a *agentdom.Agent, memberID, projectID uuid.UUID, roleIDs []uuid.UUID, createdBy *uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := insertAgentTx(ctx, tx, a); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO project_members (id, project_id, account_id, created_at, deleted_at)
			VALUES ($1, $2, $3, NOW(), NULL)`,
			memberID.String(), projectID.String(), a.ID.String(),
		)
		if err != nil {
			return err
		}
		_, err = attachRolesTx(ctx, tx, a.ID, &projectID, roleIDs, createdBy)
		return err
	})
}

// ImportAgents inserts every Agent of a configuration-bundle import with its
// project membership, roles, MCP servers, skills and environment variables in
// ONE transaction: either the whole bundle lands or nothing does. Each table
// is written in one statement. Role attachability is checked by
// attachRolesToAccountsTx (roledom.ErrNotAttachable).
func (r *AgentRepository) ImportAgents(ctx context.Context, imports []agentdom.ImportAgent) error {
	if len(imports) == 0 {
		return nil
	}
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		return importAgentsTx(ctx, tx, imports)
	})
}

func importAgentsTx(ctx context.Context, tx *sqlx.Tx, imports []agentdom.ImportAgent) error {
	if len(imports) == 0 {
		return nil
	}
	var accounts, agents, members, servers, skills, envVars [][]any
	ids := make([]uuid.UUID, 0, len(imports))
	for _, in := range imports {
		a := in.Agent
		ids = append(ids, a.ID)
		accounts = append(accounts, accountRow(accountInsert{
			ID: a.ID, Kind: accountdom.KindAgent, Name: a.Name, Description: a.Description,
			AvatarKey: a.AvatarKey, ThumbKey: a.AvatarThumbKey, CreatedBy: a.CreatedBy,
			CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
		}))
		row, err := agentRow(a)
		if err != nil {
			return err
		}
		agents = append(agents, row)
		members = append(members, []any{in.MemberID.String(), in.ProjectID.String(), a.ID.String(), time.Now()})
		for _, s := range in.MCPServers {
			rec, err := mcpServerToRecord(s)
			if err != nil {
				return err
			}
			servers = append(servers, []any{
				rec.ID, rec.AgentID, rec.ServerName, rec.Transport, rec.Command,
				rec.Args, rec.URL, rec.Env, rec.IsEnabled, rec.CreatedAt, rec.UpdatedAt,
			})
		}
		for _, sk := range in.Skills {
			rec, err := skillToRecord(sk)
			if err != nil {
				return err
			}
			skills = append(skills, []any{
				rec.ID, rec.AgentID, rec.SkillName, rec.SkillSource, rec.SkillContent,
				rec.SourceURL, rec.Triggers, rec.IsEnabled, rec.CreatedAt, rec.UpdatedAt,
			})
		}
		for _, v := range in.EnvVars {
			envVars = append(envVars, []any{v.ID.String(), v.AgentID.String(), v.Key, v.EncryptedValue, v.CreatedAt, v.UpdatedAt})
		}
	}
	// A bundle goes into one project, with one choice of roles and one actor.
	first := imports[0]

	if err := insertRows(ctx, tx, insertAccountsSQL, "", accounts); err != nil {
		return fmt.Errorf("insert account: %w", err)
	}
	if err := insertRows(ctx, tx, insertAgentsSQL, "", agents); err != nil {
		if isUniqueViolation(err) {
			return agentdom.ErrAgentHandleTaken
		}
		return err
	}
	if err := insertRows(ctx, tx, `INSERT INTO project_members (id, project_id, account_id, created_at) VALUES `, "", members); err != nil {
		return err
	}
	if _, err := attachRolesToAccountsTx(ctx, tx, ids, &first.ProjectID, first.RoleIDs, first.CreatedBy); err != nil {
		return err
	}
	if err := insertRows(ctx, tx, `INSERT INTO agent_mcp_servers
		(id, agent_id, server_name, transport, command, args, url, env, is_enabled, created_at, updated_at) VALUES `, "", servers); err != nil {
		return err
	}
	if err := insertRows(ctx, tx, `INSERT INTO agent_skills
		(id, agent_id, skill_name, skill_source, skill_content, source_url, triggers, is_enabled, created_at, updated_at) VALUES `, "", skills); err != nil {
		return err
	}
	return insertRows(ctx, tx, `INSERT INTO agent_environment_variables
		(id, agent_id, key, encrypted_value, created_at, updated_at) VALUES `, "", envVars)
}

// VisibleAgentIDsForProjectMembers maps project-member IDs in projectID to
// the visible Agents they represent. Non-agent members are omitted.
func (r *AgentRepository) VisibleAgentIDsForProjectMembers(ctx context.Context, projectID uuid.UUID, memberIDs []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	out := make(map[uuid.UUID]uuid.UUID)
	if len(memberIDs) == 0 {
		return out, nil
	}
	type row struct {
		MemberID string `db:"member_id"`
		AgentID  string `db:"agent_id"`
	}
	var rows []row
	if err := r.db.SelectContext(ctx, &rows, `
		SELECT pm.id AS member_id, a.id AS agent_id
		FROM project_members pm
		JOIN agents a ON a.id = pm.account_id
		JOIN accounts ac ON ac.id = a.id AND ac.deleted_at IS NULL
		WHERE pm.project_id = $1 AND pm.deleted_at IS NULL AND pm.id = ANY($2::uuid[])`,
		projectID.String(), uuidStrings(memberIDs)); err != nil {
		return nil, err
	}
	for _, rec := range rows {
		memberID, err := uuid.Parse(rec.MemberID)
		if err != nil {
			return nil, err
		}
		agentID, err := uuid.Parse(rec.AgentID)
		if err != nil {
			return nil, err
		}
		out[memberID] = agentID
	}
	return out, nil
}

// LiveHandlesTaken returns those of handles that a live agent (in any
// project, or a global agent) holds. Agent handles are unique across the whole
// workspace, so a preview cannot decide a collision from one project's visible
// agents alone.
func (r *AgentRepository) LiveHandlesTaken(ctx context.Context, handles []string) (map[string]bool, error) {
	var taken []string
	if err := r.db.SelectContext(ctx, &taken,
		`SELECT a.handle FROM `+agentFrom+` WHERE a.handle = ANY($1::text[]) AND ac.deleted_at IS NULL`, handles); err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(taken))
	for _, h := range taken {
		out[h] = true
	}
	return out, nil
}

// FindVisibleAgentsInProject is FindVisibleAgentInProject for many agents, in
// four queries. An agent not visible in the project has no entry.
func (r *AgentRepository) FindVisibleAgentsInProject(ctx context.Context, projectID uuid.UUID, agentIDs []uuid.UUID) (map[uuid.UUID]*agentdom.Agent, error) {
	ids := uuidStrings(agentIDs)
	query := `
		SELECT ` + agentSelectCols + `
		FROM ` + agentFrom + `
		JOIN project_members pm ON pm.account_id = a.id AND pm.deleted_at IS NULL AND pm.project_id = $1
		WHERE a.id = ANY($2::uuid[]) AND ac.deleted_at IS NULL`
	sink := &argList{args: []any{projectID.String(), ids}}
	clause, none, err := scopeSQL(ctx, "agent", agentScopeColumns, sink)
	if err != nil {
		return nil, err
	}
	if none {
		return map[uuid.UUID]*agentdom.Agent{}, nil
	}
	if clause != "" {
		query += " AND " + clause
	}
	var rows []agentRecord
	if err := r.db.SelectContext(ctx, &rows, query, sink.args...); err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]*agentdom.Agent, len(rows))
	for _, row := range rows {
		agent, err := agentFromReadRow(row)
		if err != nil {
			return nil, err
		}
		out[agent.ID] = agent
	}

	var servers []agentMCPServerRecord
	if err := r.db.SelectContext(ctx, &servers, `SELECT `+mcpServerCols+` FROM agent_mcp_servers WHERE agent_id = ANY($1::uuid[])`, ids); err != nil {
		return nil, err
	}
	for _, rec := range servers {
		s, err := mcpServerFromRecord(rec)
		if err != nil {
			return nil, err
		}
		if a := out[s.AgentID]; a != nil {
			a.MCPServers = append(a.MCPServers, s)
		}
	}
	var skills []agentSkillRecord
	if err := r.db.SelectContext(ctx, &skills, `SELECT `+skillCols+` FROM agent_skills WHERE agent_id = ANY($1::uuid[])`, ids); err != nil {
		return nil, err
	}
	for _, rec := range skills {
		s, err := skillFromRecord(rec)
		if err != nil {
			return nil, err
		}
		if a := out[s.AgentID]; a != nil {
			a.Skills = append(a.Skills, s)
		}
	}
	var envVars []agentEnvVarRecord
	if err := r.db.SelectContext(ctx, &envVars, `SELECT `+envVarCols+` FROM agent_environment_variables WHERE agent_id = ANY($1::uuid[]) ORDER BY key`, ids); err != nil {
		return nil, err
	}
	for _, rec := range envVars {
		v := envVarFromRecord(rec)
		if a := out[v.AgentID]; a != nil {
			a.EnvVars = append(a.EnvVars, v)
		}
	}
	var hooks []agentHookRecord
	if err := r.db.SelectContext(ctx, &hooks, `SELECT `+hookCols+` FROM agent_hooks WHERE agent_id = ANY($1::uuid[]) ORDER BY position, id`, ids); err != nil {
		return nil, err
	}
	for _, rec := range hooks {
		h := hookFromRecord(rec)
		if a := out[h.AgentID]; a != nil {
			a.Hooks = append(a.Hooks, h)
		}
	}
	return out, nil
}

// SoftDeleteAgentWithMembership atomically soft-deletes both the agent and its
// project_members row within a single database transaction.
func (r *AgentRepository) SoftDeleteAgentWithMembership(ctx context.Context, projectID, agentID uuid.UUID) error {
	now := time.Now()
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := softDeleteAccount(ctx, tx, agentID, now); err != nil {
			return err
		}
		// Soft-delete the membership row; 0 rows affected is fine for orphaned agents.
		if _, err := tx.ExecContext(ctx, `
			UPDATE project_members SET deleted_at=$1
			WHERE project_id=$2 AND account_id=$3`, now, projectID.String(), agentID.String()); err != nil {
			return err
		}
		// The agent's roles in the project go with it.
		_, err := tx.ExecContext(ctx, `
			DELETE FROM role_attachments
			WHERE account_id = $1::uuid AND project_id = $2::uuid`,
			agentID.String(), projectID.String())
		return err
	})
}

// FindGlobalAgentByHandle looks up a global agent by its instance-wide
// unique handle (enforced among live agents by the account-identifier trigger). See its doc comment in
// domain/agent/repository.go for how this differs from FindAgentByHandle.
func (r *AgentRepository) FindGlobalAgentByHandle(ctx context.Context, handle string) (*agentdom.Agent, error) {
	var row agentRecord
	err := r.db.GetContext(ctx, &row, `
		SELECT `+agentSelectColsNoMember+`
		FROM `+agentFrom+`
		WHERE a.project_id IS NULL AND a.handle = $1 AND ac.deleted_at IS NULL`, handle)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, agentdom.ErrAgentNotFound
	}
	if err != nil {
		return nil, err
	}
	return agentFromReadRow(row)
}

// CreateGlobalAgent inserts a new global-scope agent (project_id NULL, no
// project_members row — unlike CreateAgentWithMembership, a global agent
// starts with zero project invitations; it's attached to a project later,
// on demand, via the same "add a member" flow used for humans) and, in the
// same transaction, attaches the default role to it platform-wide. With no
// default role set the agent starts with no role, which is a valid state (it
// just has no platform permissions).
func (r *AgentRepository) CreateGlobalAgent(ctx context.Context, a *agentdom.Agent) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := insertAgentTx(ctx, tx, a); err != nil {
			return err
		}
		if _, err := attachDefaultRoleTx(ctx, tx, a.ID, false); err != nil {
			return err
		}
		roles, err := summariesTx(ctx, tx, a.ID, nil)
		if err != nil {
			return err
		}
		a.Roles = roles
		return nil
	})
}

// SoftDeleteGlobalAgentCascade soft-deletes the agent row and every active
// project_members row referencing it, across every project it was invited
// into, in one transaction. project_members.agent_id's ON DELETE CASCADE FK
// only fires on a hard delete, and agents are soft-deleted, so the
// membership cleanup has to happen explicitly here.
func (r *AgentRepository) SoftDeleteGlobalAgentCascade(ctx context.Context, agentID uuid.UUID) error {
	now := time.Now()
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			UPDATE accounts SET deleted_at=$1, updated_at=$1
			WHERE id=$2 AND deleted_at IS NULL AND EXISTS (SELECT 1 FROM agents WHERE id=$2 AND project_id IS NULL)`, now, agentID.String()); err != nil {
			return err
		}
		if err := leaveGroupsTx(ctx, tx, agentID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE project_members SET deleted_at=$1
			WHERE account_id=$2 AND deleted_at IS NULL`, now, agentID.String()); err != nil {
			return err
		}
		// Every role given to the agent, platform-wide and in each project.
		_, err := tx.ExecContext(ctx, `
			DELETE FROM role_attachments WHERE account_id = $1::uuid`, agentID.String())
		return err
	})
}

// ListInvitedProjectIDs returns the IDs of every project a global agent
// currently has an active project_members row in.
func (r *AgentRepository) ListInvitedProjectIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error) {
	var ids []string
	err := r.db.SelectContext(ctx, &ids, `
		SELECT project_id FROM project_members
		WHERE account_id = $1 AND deleted_at IS NULL`, agentID.String())
	if err != nil {
		return nil, err
	}
	result := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		result = append(result, mustParseUUID(id))
	}
	return result, nil
}

// -------------------------------------------------------------------------
// MCP Servers
// -------------------------------------------------------------------------

const mcpServerCols = `id, agent_id, server_name, transport, command, args, url, env, headers, is_enabled, created_at, updated_at`

// ListMCPServers returns all MCP server records for the given agent.
func (r *AgentRepository) ListMCPServers(ctx context.Context, agentID uuid.UUID) ([]*agentdom.AgentMCPServer, error) {
	var recs []agentMCPServerRecord
	if err := r.db.SelectContext(ctx, &recs, `SELECT `+mcpServerCols+` FROM agent_mcp_servers WHERE agent_id = $1`, agentID.String()); err != nil {
		return nil, err
	}
	result := make([]*agentdom.AgentMCPServer, 0, len(recs))
	for _, rec := range recs {
		s, err := mcpServerFromRecord(rec)
		if err != nil {
			return nil, err
		}
		result = append(result, s)
	}
	return result, nil
}

// FindMCPServerByID returns a single MCP server by its primary key.
func (r *AgentRepository) FindMCPServerByID(ctx context.Context, id uuid.UUID) (*agentdom.AgentMCPServer, error) {
	var rec agentMCPServerRecord
	if err := r.db.GetContext(ctx, &rec, `SELECT `+mcpServerCols+` FROM agent_mcp_servers WHERE id = $1`, id.String()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, agentdom.ErrMCPServerNotFound
		}
		return nil, err
	}
	return mcpServerFromRecord(rec)
}

// CreateMCPServer inserts a new MCP server record.
func (r *AgentRepository) CreateMCPServer(ctx context.Context, s *agentdom.AgentMCPServer) error {
	rec, err := mcpServerToRecord(s)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO agent_mcp_servers (id, agent_id, server_name, transport, command, args, url, env, headers, is_enabled, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		rec.ID, rec.AgentID, rec.ServerName, rec.Transport, rec.Command,
		rec.Args, rec.URL, rec.Env, rec.Headers, rec.IsEnabled, rec.CreatedAt, rec.UpdatedAt,
	)
	return err
}

// UpdateMCPServer saves the full MCP server record.
func (r *AgentRepository) UpdateMCPServer(ctx context.Context, s *agentdom.AgentMCPServer) error {
	rec, err := mcpServerToRecord(s)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		UPDATE agent_mcp_servers SET agent_id=$1, server_name=$2, transport=$3, command=$4,
		  args=$5, url=$6, env=$7, headers=$8, is_enabled=$9, updated_at=$10
		WHERE id=$11`,
		rec.AgentID, rec.ServerName, rec.Transport, rec.Command,
		rec.Args, rec.URL, rec.Env, rec.Headers, rec.IsEnabled, rec.UpdatedAt, rec.ID,
	)
	return err
}

// DeleteMCPServer permanently removes an MCP server record.
func (r *AgentRepository) DeleteMCPServer(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM agent_mcp_servers WHERE id = $1`, id.String())
	return err
}

// -------------------------------------------------------------------------
// Skills
// -------------------------------------------------------------------------

const skillCols = `id, agent_id, skill_name, skill_source, skill_content, source_url, triggers, is_enabled, created_at, updated_at`

// ListSkills returns all skill records for the given agent.
func (r *AgentRepository) ListSkills(ctx context.Context, agentID uuid.UUID) ([]*agentdom.AgentSkill, error) {
	var recs []agentSkillRecord
	if err := r.db.SelectContext(ctx, &recs, `SELECT `+skillCols+` FROM agent_skills WHERE agent_id = $1`, agentID.String()); err != nil {
		return nil, err
	}
	result := make([]*agentdom.AgentSkill, 0, len(recs))
	for _, rec := range recs {
		s, err := skillFromRecord(rec)
		if err != nil {
			return nil, err
		}
		result = append(result, s)
	}
	return result, nil
}

// FindSkillByID returns a single skill by its primary key.
func (r *AgentRepository) FindSkillByID(ctx context.Context, id uuid.UUID) (*agentdom.AgentSkill, error) {
	var rec agentSkillRecord
	if err := r.db.GetContext(ctx, &rec, `SELECT `+skillCols+` FROM agent_skills WHERE id = $1`, id.String()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, agentdom.ErrSkillNotFound
		}
		return nil, err
	}
	return skillFromRecord(rec)
}

// CreateSkill inserts a new skill record.
func (r *AgentRepository) CreateSkill(ctx context.Context, s *agentdom.AgentSkill) error {
	rec, err := skillToRecord(s)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO agent_skills (id, agent_id, skill_name, skill_source, skill_content, source_url, triggers, is_enabled, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		rec.ID, rec.AgentID, rec.SkillName, rec.SkillSource, rec.SkillContent,
		rec.SourceURL, rec.Triggers, rec.IsEnabled, rec.CreatedAt, rec.UpdatedAt,
	)
	return err
}

// UpdateSkill saves the full skill record.
func (r *AgentRepository) UpdateSkill(ctx context.Context, s *agentdom.AgentSkill) error {
	rec, err := skillToRecord(s)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		UPDATE agent_skills SET agent_id=$1, skill_name=$2, skill_source=$3, skill_content=$4,
		  source_url=$5, triggers=$6, is_enabled=$7, updated_at=$8
		WHERE id=$9`,
		rec.AgentID, rec.SkillName, rec.SkillSource, rec.SkillContent,
		rec.SourceURL, rec.Triggers, rec.IsEnabled, rec.UpdatedAt, rec.ID,
	)
	return err
}

// DeleteSkill permanently removes a skill record.
func (r *AgentRepository) DeleteSkill(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM agent_skills WHERE id = $1`, id.String())
	return err
}

// -------------------------------------------------------------------------
// Hooks
// -------------------------------------------------------------------------

const hookCols = `id, agent_id, event, matcher, command, timeout_seconds, blocking, on_error, enabled, position, created_at, updated_at`

// ListHooks returns all hook records for the given agent, ordered for
// execution.
func (r *AgentRepository) ListHooks(ctx context.Context, agentID uuid.UUID) ([]*agentdom.AgentHook, error) {
	var recs []agentHookRecord
	if err := r.db.SelectContext(ctx, &recs, `SELECT `+hookCols+` FROM agent_hooks WHERE agent_id = $1 ORDER BY position, id`, agentID.String()); err != nil {
		return nil, err
	}
	result := make([]*agentdom.AgentHook, 0, len(recs))
	for _, rec := range recs {
		result = append(result, hookFromRecord(rec))
	}
	return result, nil
}

// FindHookByID returns a single hook by its primary key.
func (r *AgentRepository) FindHookByID(ctx context.Context, id uuid.UUID) (*agentdom.AgentHook, error) {
	var rec agentHookRecord
	if err := r.db.GetContext(ctx, &rec, `SELECT `+hookCols+` FROM agent_hooks WHERE id = $1`, id.String()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, agentdom.ErrHookNotFound
		}
		return nil, err
	}
	return hookFromRecord(rec), nil
}

// CreateHook inserts a new hook record.
func (r *AgentRepository) CreateHook(ctx context.Context, h *agentdom.AgentHook) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO agent_hooks (id, agent_id, event, matcher, command, timeout_seconds, blocking, on_error, enabled, position, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		h.ID.String(), h.AgentID.String(), h.Event, h.Matcher, h.Command,
		h.TimeoutSeconds, h.Blocking, h.OnError, h.Enabled, h.Position, h.CreatedAt, h.UpdatedAt,
	)
	return err
}

// UpdateHook saves the mutable hook fields.
func (r *AgentRepository) UpdateHook(ctx context.Context, h *agentdom.AgentHook) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE agent_hooks SET agent_id=$1, event=$2, matcher=$3, command=$4,
		  timeout_seconds=$5, blocking=$6, on_error=$7, enabled=$8, position=$9, updated_at=$10
		WHERE id=$11`,
		h.AgentID.String(), h.Event, h.Matcher, h.Command,
		h.TimeoutSeconds, h.Blocking, h.OnError, h.Enabled, h.Position, h.UpdatedAt, h.ID.String(),
	)
	return err
}

// DeleteHook permanently removes a hook record.
func (r *AgentRepository) DeleteHook(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM agent_hooks WHERE id = $1`, id.String())
	return err
}

// -------------------------------------------------------------------------
// Environment Variables
// -------------------------------------------------------------------------

const envVarCols = `id, agent_id, key, encrypted_value, created_at, updated_at`

// ListEnvVars returns all environment variable records for the given agent.
func (r *AgentRepository) ListEnvVars(ctx context.Context, agentID uuid.UUID) ([]*agentdom.AgentEnvironmentVariable, error) {
	var recs []agentEnvVarRecord
	if err := r.db.SelectContext(ctx, &recs, `SELECT `+envVarCols+` FROM agent_environment_variables WHERE agent_id = $1 ORDER BY key`, agentID.String()); err != nil {
		return nil, err
	}
	result := make([]*agentdom.AgentEnvironmentVariable, 0, len(recs))
	for _, rec := range recs {
		result = append(result, envVarFromRecord(rec))
	}
	return result, nil
}

// FindEnvVarByID returns a single environment variable by its primary key.
func (r *AgentRepository) FindEnvVarByID(ctx context.Context, id uuid.UUID) (*agentdom.AgentEnvironmentVariable, error) {
	var rec agentEnvVarRecord
	if err := r.db.GetContext(ctx, &rec, `SELECT `+envVarCols+` FROM agent_environment_variables WHERE id = $1`, id.String()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, agentdom.ErrEnvVarNotFound
		}
		return nil, err
	}
	return envVarFromRecord(rec), nil
}

// FindEnvVarByKey returns a single environment variable by agent and key.
func (r *AgentRepository) FindEnvVarByKey(ctx context.Context, agentID uuid.UUID, key string) (*agentdom.AgentEnvironmentVariable, error) {
	var rec agentEnvVarRecord
	if err := r.db.GetContext(ctx, &rec, `SELECT `+envVarCols+` FROM agent_environment_variables WHERE agent_id = $1 AND key = $2`, agentID.String(), key); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, agentdom.ErrEnvVarNotFound
		}
		return nil, err
	}
	return envVarFromRecord(rec), nil
}

// CreateEnvVar inserts a new environment variable record.
func (r *AgentRepository) CreateEnvVar(ctx context.Context, v *agentdom.AgentEnvironmentVariable) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO agent_environment_variables (id, agent_id, key, encrypted_value, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6)`,
		v.ID.String(), v.AgentID.String(), v.Key, v.EncryptedValue, v.CreatedAt, v.UpdatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return agentdom.ErrEnvVarKeyTaken
		}
		return err
	}
	return nil
}

// UpdateEnvVar saves the full environment variable record.
func (r *AgentRepository) UpdateEnvVar(ctx context.Context, v *agentdom.AgentEnvironmentVariable) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE agent_environment_variables SET encrypted_value=$1, updated_at=$2
		WHERE id=$3`,
		v.EncryptedValue, v.UpdatedAt, v.ID.String(),
	)
	return err
}

// DeleteEnvVar permanently removes an environment variable record.
func (r *AgentRepository) DeleteEnvVar(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM agent_environment_variables WHERE id = $1`, id.String())
	return err
}

// -------------------------------------------------------------------------
// Conversations
// -------------------------------------------------------------------------

// iteration_count is computed live from agent_conversation_events (one step
// per agent turn) rather than stored: see #314 and migration
// 000026_drop_conversation_iteration_count.sql for why it's computed live at
// all. 'tool_call' is what both of today's live runtimes count as one
// "iteration": services/agent-runner's native Go ACP path
// (internal/handler/handler.go, for llm-type/Goose conversations) and
// apps/cli's own Go daemon (for acp-type conversations) both persist
// the raw ACP SessionUpdateKind directly, with no OpenHands SDK underneath
// either one — see executor.go's maxToolCalls, the same cap
// agent_service.go's MaxIterations applies against this count.
// 'ActionEvent' is kept in the IN-clause only for conversations from before
// both of those were Go: services/ai-agent and apps/acp-bridge's original
// Python/OpenHands-SDK-based daemon forwarded the SDK's own event class
// name, 'ActionEvent', one per agent step, and those historical rows still
// need to count correctly. Dropping either value from this list would leave
// the affected conversations' iteration_count stuck at (or frozen at) 0.
// input_tokens/output_tokens/total_tokens/cost_usd are likewise computed
// live rather than stored, for the identical reason iteration_count is, and
// from the identical two origins: services/agent-runner's handler.Handler
// (llm-type/Goose conversations, see its own doc comment) and
// apps/cli's runner package (acp-type conversations, see
// runner.emitTurnUsage) each persist one 'turn_usage' event per turn with a
// JSON payload of {input_tokens, output_tokens, total_tokens, cost_usd} —
// the first three are that turn's own token counts (ACP's
// PromptResponse.usage, confirmed per-turn not cumulative), so they're
// summed across every turn_usage row; cost_usd is the underlying agent's
// (goose's, or whichever local ACP CLI the user's bridge is driving) own
// session-cumulative total as of that turn (ACP's usage_update
// notification, backed by totals.accumulated_cost for goose), so only the
// latest row's value is used, not a sum — summing it would double-count
// every earlier turn's already-cumulative figure.
const conversationCols = `id, agent_id, project_id, trigger_type, task_id, comment_id, chat_session_id,
	triggered_by_member_id, actor_account_id, audience, status, environment_id, environment_folder_id,
	(SELECT COUNT(*) FROM agent_conversation_events e
	 WHERE e.conversation_id = agent_conversations.id AND e.event_type IN ('ActionEvent', 'tool_call')) AS iteration_count,
	COALESCE((SELECT SUM((e.payload->>'input_tokens')::bigint) FROM agent_conversation_events e
	 WHERE e.conversation_id = agent_conversations.id AND e.event_type = 'turn_usage'), 0) AS input_tokens,
	COALESCE((SELECT SUM((e.payload->>'output_tokens')::bigint) FROM agent_conversation_events e
	 WHERE e.conversation_id = agent_conversations.id AND e.event_type = 'turn_usage'), 0) AS output_tokens,
	COALESCE((SELECT SUM((e.payload->>'total_tokens')::bigint) FROM agent_conversation_events e
	 WHERE e.conversation_id = agent_conversations.id AND e.event_type = 'turn_usage'), 0) AS total_tokens,
	(SELECT (e.payload->>'cost_usd')::numeric FROM agent_conversation_events e
	 WHERE e.conversation_id = agent_conversations.id AND e.event_type = 'turn_usage' AND e.payload ? 'cost_usd'
	 ORDER BY e.event_index DESC LIMIT 1) AS cost_usd,
	error_message, interrupt_reason, retry_of_conversation_id,
	repo_plugin_id, pr_url,
	title, title_set_by_user, deleted_at,
	started_at, finished_at, created_at, updated_at`

// ListConversations returns a keyset-paginated page of conversations matching
// the filter, ordered newest-first. It fetches one row beyond limit to detect
// whether more pages remain, without a separate COUNT query.
func (r *AgentRepository) ListConversations(ctx context.Context, in agentdom.ListConversationsFilter, limit int) ([]*agentdom.AgentConversation, bool, error) {
	b := newQueryBuilder()

	if len(in.AgentIDs) > 0 {
		b.addInClause("agent_id", uuidSliceToStrSlice(in.AgentIDs))
	}
	if in.ProjectID != nil {
		p := b.placeholder()
		b.args = append(b.args, in.ProjectID.String())
		b.whereClauses = append(b.whereClauses, "project_id = "+p)
		// The caller's IAM scope narrows the query itself, ahead of the cursor
		// and LIMIT.
		clause, none, err := scopeSQL(ctx, "conversation", conversationScopeColumns, b)
		if err != nil {
			return nil, false, err
		}
		if none {
			return []*agentdom.AgentConversation{}, false, nil
		}
		if clause != "" {
			b.whereClauses = append(b.whereClauses, clause)
		}
		// And the agent each one belongs to, when a scope for agents is
		// attached: a Deny on an agent closes its conversations.
		clause, none, err = scopeSQL(ctx, "agent", conversationAgentScopeColumns, b)
		if err != nil {
			return nil, false, err
		}
		if none {
			return []*agentdom.AgentConversation{}, false, nil
		}
		if clause != "" {
			b.whereClauses = append(b.whereClauses, clause)
		}
	} else if in.GlobalOnly {
		b.whereClauses = append(b.whereClauses, "project_id IS NULL")
		// A global chat is authorized on its agent ("agent/<id>"), so the scope
		// attached for agents applies to the agent of each conversation.
		clause, none, err := scopeSQL(ctx, "agent", conversationAgentScopeColumns, b)
		if err != nil {
			return nil, false, err
		}
		if none {
			return []*agentdom.AgentConversation{}, false, nil
		}
		if clause != "" {
			b.whereClauses = append(b.whereClauses, clause)
		}
	}
	if in.ActorAccountID != nil {
		p := b.placeholder()
		b.args = append(b.args, in.ActorAccountID.String())
		b.whereClauses = append(b.whereClauses, "actor_account_id = "+p)
	}
	if in.ViewerMemberID != nil {
		// Audience is enforced in SQL so the search subquery never touches a
		// private conversation the caller cannot read: project-shared
		// conversations are visible to any member, owner-private ones only to
		// their chat-session owner (global chat is already excluded by
		// ProjectID above, since those rows have project_id IS NULL).
		p := b.placeholder()
		b.args = append(b.args, in.ViewerMemberID.String())
		b.whereClauses = append(b.whereClauses, fmt.Sprintf(
			"(audience = '%s' OR EXISTS (SELECT 1 FROM agent_chat_sessions cs WHERE cs.id = agent_conversations.chat_session_id AND cs.member_id = %s))",
			agentdom.AudienceProjectShared, p))
	}
	if in.TaskID != nil {
		p := b.placeholder()
		b.args = append(b.args, in.TaskID.String())
		b.whereClauses = append(b.whereClauses, "task_id = "+p)
	}
	if len(in.Statuses) > 0 {
		b.addInClause("status", in.Statuses)
	}
	if len(in.TriggerTypes) > 0 {
		b.addInClause("trigger_type", in.TriggerTypes)
	}
	if in.CreatedAfter != nil {
		p := b.placeholder()
		b.args = append(b.args, *in.CreatedAfter)
		b.whereClauses = append(b.whereClauses, "created_at >= "+p)
	}
	if in.CreatedBefore != nil {
		p := b.placeholder()
		b.args = append(b.args, *in.CreatedBefore)
		b.whereClauses = append(b.whereClauses, "created_at < "+p)
	}
	if in.Search != nil {
		if q := strings.TrimSpace(*in.Search); q != "" {
			p := b.placeholder()
			b.args = append(b.args, q)
			// Matches conversations with at least one event whose extracted
			// text (agent_conversation_event_search_text, migration 000028)
			// contains the search terms. plainto_tsquery (not to_tsquery) so
			// arbitrary user input never raises a tsquery syntax error.
			b.whereClauses = append(b.whereClauses,
				"EXISTS (SELECT 1 FROM agent_conversation_events e WHERE e.conversation_id = agent_conversations.id "+
					"AND to_tsvector('simple', agent_conversation_event_search_text(e.payload)) @@ plainto_tsquery('simple', "+p+"))")
		}
	}
	if in.Interrupted {
		b.whereClauses = append(b.whereClauses, "interrupt_reason IS NOT NULL")
	}
	if in.CursorAfter != nil {
		cur, err := agentdom.DecodeConversationCursor(*in.CursorAfter)
		if err != nil {
			return nil, false, fmt.Errorf("%w: %s", agentdom.ErrConversationInvalidCursor, err)
		}
		p1 := b.placeholder()
		p2 := b.placeholder()
		b.args = append(b.args, cur.CreatedAt, cur.ID)
		b.whereClauses = append(b.whereClauses, fmt.Sprintf("(created_at, id) < (%s, %s)", p1, p2))
	}

	limitP := b.placeholder()
	b.args = append(b.args, limit+1)

	// deleted_at IS NULL unconditionally — this is the user-facing list, and
	// a soft-deleted conversation should never appear in it (see
	// SoftDeleteConversation's doc comment). FindConversationByID below is
	// deliberately NOT filtered the same way — internal callers
	// (worker.AgentQueueConsumer) must still resolve a just-deleted row.
	whereSQL := "deleted_at IS NULL"
	if len(b.whereClauses) > 0 {
		whereSQL += " AND " + strings.Join(b.whereClauses, " AND ")
	}

	var recs []agentConversationRecord
	query := `SELECT ` + conversationCols + ` FROM agent_conversations WHERE ` + whereSQL +
		fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT %s`, limitP)
	if err := r.db.SelectContext(ctx, &recs, query, b.args...); err != nil {
		return nil, false, err
	}

	hasMore := len(recs) > limit
	if hasMore {
		recs = recs[:limit]
	}

	result := make([]*agentdom.AgentConversation, 0, len(recs))
	for _, rec := range recs {
		result = append(result, conversationFromRecord(rec))
	}
	return result, hasMore, nil
}

// FindConversationByID returns a single conversation by its primary key.
func (r *AgentRepository) FindConversationByID(ctx context.Context, id uuid.UUID) (*agentdom.AgentConversation, error) {
	var rec agentConversationRecord
	const query = `SELECT ` + conversationCols + ` FROM agent_conversations WHERE id = $1`
	if err := r.db.GetContext(ctx, &rec, query, id.String()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, agentdom.ErrConversationNotFound
		}
		return nil, err
	}
	return conversationFromRecord(rec), nil
}

// FindLatestConversationByChatSession returns the most recently created
// conversation for a chat session, or (nil, nil) if none exists yet.
func (r *AgentRepository) FindLatestConversationByChatSession(ctx context.Context, chatSessionID uuid.UUID) (*agentdom.AgentConversation, error) {
	var rec agentConversationRecord
	// deleted_at IS NULL: every caller (SendChatMessage/SendGlobalChatMessage
	// resuming a session's conversation, ListChatMessages reading its
	// events) wants the latest *active* conversation, never one the user
	// deleted — without this a deleted conversation could be claimed back
	// to running/queued and its transcript kept reading as if delete had no
	// effect. A session whose latest conversation was deleted falls back to
	// nil here, same as a session with no conversation yet — the caller's
	// existing conv == nil branch already handles that by starting a fresh
	// one.
	err := r.db.GetContext(ctx, &rec,
		`SELECT `+conversationCols+` FROM agent_conversations
		 WHERE chat_session_id = $1 AND deleted_at IS NULL ORDER BY created_at DESC LIMIT 1`,
		chatSessionID.String(),
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return conversationFromRecord(rec), nil
}

// CreateConversation inserts a new conversation record. A retry (one with
// RetryOfConversationID set) is refused with ErrConversationRetryInProgress
// while another retry of the same conversation is queued or running.
func (r *AgentRepository) CreateConversation(ctx context.Context, c *agentdom.AgentConversation) error {
	if c.RetryOfConversationID == nil {
		return insertConversation(ctx, r.db, c)
	}

	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Locking the retried conversation serialises concurrent retries of it, so
	// the check below also sees a retry inserted by whoever held the lock
	// before. NO KEY UPDATE leaves inserts that reference the row unblocked.
	if _, err := tx.ExecContext(ctx,
		`SELECT 1 FROM agent_conversations WHERE id = $1 FOR NO KEY UPDATE`,
		c.RetryOfConversationID.String()); err != nil {
		return err
	}
	active, err := hasActiveRetry(ctx, tx, *c.RetryOfConversationID)
	if err != nil {
		return err
	}
	if active {
		return agentdom.ErrConversationRetryInProgress
	}
	if err := insertConversation(ctx, tx, c); err != nil {
		return err
	}
	return tx.Commit()
}

func insertConversation(ctx context.Context, db sqlx.ExecerContext, c *agentdom.AgentConversation) error {
	rec := conversationToRecord(c)
	_, err := db.ExecContext(ctx, `
		INSERT INTO agent_conversations (id, agent_id, project_id, trigger_type, task_id, comment_id, chat_session_id,
		  triggered_by_member_id, actor_account_id, status, environment_id, environment_folder_id, error_message,
		  repo_plugin_id, pr_url,
		  started_at, finished_at, created_at, updated_at, retry_of_conversation_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)`,
		rec.ID, rec.AgentID, rec.ProjectID, rec.TriggerType, rec.TaskID, rec.CommentID, rec.ChatSessionID,
		rec.TriggeredByMemberID, rec.ActorAccountID, rec.Status, rec.EnvironmentID, rec.EnvironmentFolderID, rec.ErrorMessage,
		rec.RepoPluginID, rec.PRUrl,
		rec.StartedAt, rec.FinishedAt, rec.CreatedAt, rec.UpdatedAt, rec.RetryOfConvID,
	)
	return err
}

// UpdateConversationStatus sets the status field of a conversation.
func (r *AgentRepository) UpdateConversationStatus(ctx context.Context, id uuid.UUID, status string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE agent_conversations SET status=$1, updated_at=$2 WHERE id=$3`, status, time.Now(), id.String())
	return err
}

// FailTimedOutConversation atomically fails id when it is still running or
// queued. A queued row is failed together with deleting its pending trigger
// so the queue cannot later dequeue and dispatch a conversation already
// marked failed. It reports failed and whether the row was running (meaning
// a live agent-runner turn may need interrupting); paused/terminal rows are
// left untouched.
func (r *AgentRepository) FailTimedOutConversation(ctx context.Context, id uuid.UUID, errorMessage, interruptReason string) (failed, wasRunning bool, err error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = tx.Rollback() }()

	var status string
	err = tx.GetContext(ctx, &status, `
		SELECT status FROM agent_conversations
		WHERE id = $1 AND deleted_at IS NULL
		FOR UPDATE
	`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if status != "running" && status != "queued" {
		return false, false, nil
	}
	if status == "queued" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_pending_triggers WHERE conversation_id = $1`, id.String()); err != nil {
			return false, false, err
		}
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE agent_conversations
		SET status = 'failed', error_message = $1, interrupt_reason = NULLIF($2, ''), updated_at = now()
		WHERE id = $3 AND status = $4
	`, errorMessage, interruptReason, id.String(), status)
	if err != nil {
		return false, false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, false, err
	}
	if n != 1 {
		return false, false, nil
	}
	if err := tx.Commit(); err != nil {
		return false, false, err
	}
	return true, status == "running", nil
}

// UpdateConversationTitle sets a user-chosen title — see this method's doc
// comment on agentdom.ConversationRepository for why it's a narrow,
// single-column UPDATE rather than routed through the full-record
// UpdateConversation below.
func (r *AgentRepository) UpdateConversationTitle(ctx context.Context, id uuid.UUID, title string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE agent_conversations SET title=$1, title_set_by_user=true, updated_at=$2 WHERE id=$3`,
		title, time.Now(), id.String())
	return err
}

// FindPermissionRequest implements
// agentdom.ConversationRepository.FindPermissionRequest. A later message counts
// as an end too: the bridge of the turn that asked crashed before it could
// report one, and the conversation went on without it.
func (r *AgentRepository) FindPermissionRequest(ctx context.Context, conversationID uuid.UUID, requestID string) (*agentdom.PermissionRequest, error) {
	var row struct {
		OptionIDs []byte `db:"option_ids"`
		Resolved  bool   `db:"resolved"`
	}
	err := r.db.GetContext(ctx, &row, `
		SELECT COALESCE(jsonb_path_query_array(q.payload, '$.options[*].optionId'), '[]'::jsonb) AS option_ids,
		       EXISTS (SELECT 1 FROM agent_conversation_events a
		                WHERE a.conversation_id = q.conversation_id
		                  AND (a.event_type = 'permission_resolved' AND a.payload->>'requestId' = q.payload->>'requestId'
		                    OR a.event_type = 'user_message' AND a.event_index > q.event_index)) AS resolved
		FROM agent_conversation_events q
		WHERE q.conversation_id = $1 AND q.event_type = 'permission_request' AND q.payload->>'requestId' = $2
		LIMIT 1`, conversationID.String(), requestID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, agentdom.ErrPermissionRequestNotFound
	}
	if err != nil {
		return nil, err
	}
	req := &agentdom.PermissionRequest{Resolved: row.Resolved}
	if err := json.Unmarshal(row.OptionIDs, &req.OptionIDs); err != nil {
		return nil, fmt.Errorf("permission request %s: options: %w", requestID, err)
	}
	return req, nil
}

// SoftDeleteConversation marks a conversation deleted — see this method's
// doc comment on agentdom.ConversationRepository for why this is a soft
// delete, not a hard DELETE.
func (r *AgentRepository) SoftDeleteConversation(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE agent_conversations SET deleted_at=$1, updated_at=$1 WHERE id=$2`,
		time.Now(), id.String())
	return err
}

// ClaimConversationStatus atomically moves a conversation from fromStatus to
// toStatus. Only one caller racing on the same conversation observes true.
func (r *AgentRepository) ClaimConversationStatus(ctx context.Context, id uuid.UUID, fromStatus, toStatus string) (bool, error) {
	// deleted_at IS NULL: defense in depth alongside
	// FindLatestConversationByChatSession's own filter — a deleted
	// conversation must never be claimed back out of a terminal status by
	// any caller, present or future.
	//
	// interrupt_reason is cleared: a resumed conversation (a reply to a chat
	// left paused by a provider error, say) is no longer interrupted, even
	// while it waits in the queue before agent-runner's own status write.
	res, err := r.db.ExecContext(ctx,
		`UPDATE agent_conversations SET status=$1, interrupt_reason=NULL, updated_at=$2 WHERE id=$3 AND status=$4 AND deleted_at IS NULL`,
		toStatus, time.Now(), id.String(), fromStatus,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// ClaimQueuedForDispatch is ClaimConversationStatus's capacity-reverifying
// sibling, used specifically for the "queued" -> "running" transition a
// dispatch makes once checkParallelismCapacity has already decided there's
// a free slot (see that method's own doc comment). That decision is a
// plain read taken moments earlier, not inside this transaction — two
// concurrent dispatches for the same busy agent (a burst of task_assigned
// triggers landing at once, or two API replicas each independently
// advancing the same agent's queue off two different terminal-status
// events) could both read "running < limit" before either has actually
// claimed a row, and both proceed, briefly exceeding limit. For an
// ordinary LLM agent with its own ephemeral per-conversation sandbox that's
// a soft, low-consequence overshoot; for an ACP or environment-backed
// agent — forced to ParallelismLimit=1 by requiresSerialDispatch precisely
// because every conversation shares one working directory — it's exactly
// the same-directory race issue #462 exists to prevent, so the count is
// re-verified here, atomically, immediately before the claim.
//
// "Atomically" specifically means: lock agentID's own row first (nothing
// about the agents row itself is read or needed afterward — this is purely
// a mutex substitute, so every concurrent claim attempt for the same agent,
// regardless of which conversation it targets, serializes on the same
// lock), and only THEN issue the running-count query as its own separate
// statement. Under Postgres's Read Committed isolation (this connection's
// default — see WithTx), a lock wait only guarantees a fresh, post-wait
// snapshot for statements issued after it resolves — not for a query
// folded into the same statement as the lock (e.g. a single UPDATE ...
// FROM (SELECT ... FOR UPDATE) CTE): Postgres's EvalPlanQual re-check on a
// lock wait only re-fetches the specific row the lock blocked on, never an
// unrelated subquery over a different table evaluated in that same
// statement. Splitting the lock and the count into two sequential
// statements is what makes the second one actually observe whatever the
// previous lock holder committed, rather than racing off a snapshot taken
// before that commit.
//
// claimed=false covers two genuinely different situations the caller MUST
// tell apart, distinguished by atCapacity:
//   - atCapacity=false: conversationID simply wasn't "queued" anymore by
//     the time this ran (StopConversation, most plausibly) — it's gone for
//     good, nothing to dispatch and nothing to requeue.
//   - atCapacity=true: conversationID is STILL "queued" — the agent's own
//     free-slot count just came up short on this atomic re-check (the very
//     race this method exists to close, caught in the act). The row
//     itself was never touched. A caller that treats this the same as the
//     first case — e.g. dropping the trigger instead of persisting a
//     PendingTrigger for it — strands the conversation "queued" forever
//     with nothing left to ever advance it: it already lost its seat in
//     whatever queue it came from (a fresh dispatch has no
//     agent_pending_triggers row yet; a dequeued one already had its row
//     deleted), so this IS the only remaining record that it's still
//     waiting.
//
// This covers dispatchOrEnqueue, StartChatSession/SendChatMessage's
// fresh-conversation path, and AdvanceQueue/AdvanceFolderQueue — every
// route that claims a brand-new "queued" row into "running". It does not
// cover the paused/terminal resume-in-place branches (SendChatMessage,
// resumeConversationMessage, and their global-chat siblings), which still
// call the plain ClaimConversationStatus after their own capacity check —
// resuming an existing conversation racing a brand-new dispatch for the
// same agent at the exact same instant is a narrower, lower-frequency
// window left as the same kind of accepted soft constraint the ask-path
// race already is.
func (r *AgentRepository) ClaimQueuedForDispatch(ctx context.Context, conversationID, agentID uuid.UUID, limit int) (claimed, atCapacity bool, err error) {
	err = WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT id FROM agents WHERE id = $1 FOR UPDATE`, agentID.String()); err != nil {
			return err
		}
		var running int
		if err := tx.GetContext(ctx, &running, `SELECT count(*) FROM agent_conversations WHERE agent_id = $1 AND status = 'running'`, agentID.String()); err != nil {
			return err
		}
		if running >= limit {
			atCapacity = true
			return nil
		}
		res, err := tx.ExecContext(ctx,
			`UPDATE agent_conversations SET status='running', updated_at=$1 WHERE id=$2 AND status='queued'`,
			time.Now(), conversationID.String())
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		claimed = n == 1
		return nil
	})
	return claimed, atCapacity, err
}

// UpdateConversation saves the full conversation record.
func (r *AgentRepository) UpdateConversation(ctx context.Context, c *agentdom.AgentConversation) error {
	rec := conversationToRecord(c)
	_, err := r.db.ExecContext(ctx, `
		UPDATE agent_conversations SET
		  agent_id=$1, project_id=$2, trigger_type=$3, task_id=$4, comment_id=$5, chat_session_id=$6,
		  triggered_by_member_id=$7, status=$8, environment_id=$9, environment_folder_id=$10,
		  error_message=$11, repo_plugin_id=$12, pr_url=$13,
		  started_at=$14, finished_at=$15, updated_at=$16
		WHERE id=$17`,
		rec.AgentID, rec.ProjectID, rec.TriggerType, rec.TaskID, rec.CommentID, rec.ChatSessionID,
		rec.TriggeredByMemberID, rec.Status, rec.EnvironmentID, rec.EnvironmentFolderID,
		rec.ErrorMessage, rec.RepoPluginID, rec.PRUrl,
		rec.StartedAt, rec.FinishedAt, rec.UpdatedAt, rec.ID,
	)
	return err
}

// SaveConversationTrigger stores the trigger a conversation was dispatched
// with — see agentdom.Repository.SaveConversationTrigger.
func (r *AgentRepository) SaveConversationTrigger(ctx context.Context, id uuid.UUID, topic string, payload map[string]string) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`UPDATE agent_conversations SET trigger_topic=$1, trigger_payload=$2 WHERE id=$3`,
		topic, b, id.String())
	return err
}

// FindConversationTrigger returns what SaveConversationTrigger stored — see
// agentdom.Repository.FindConversationTrigger.
func (r *AgentRepository) FindConversationTrigger(ctx context.Context, id uuid.UUID) (string, map[string]string, bool, error) {
	var row struct {
		Topic   *string `db:"trigger_topic"`
		Payload []byte  `db:"trigger_payload"`
	}
	err := r.db.GetContext(ctx, &row,
		`SELECT trigger_topic, trigger_payload FROM agent_conversations WHERE id = $1`, id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, false, agentdom.ErrConversationNotFound
		}
		return "", nil, false, err
	}
	if row.Topic == nil || len(row.Payload) == 0 {
		return "", nil, false, nil
	}
	var payload map[string]string
	if err := json.Unmarshal(row.Payload, &payload); err != nil {
		return "", nil, false, err
	}
	return *row.Topic, payload, true, nil
}

// HasActiveRetry reports whether a retry of conversationID is still queued
// or running — see agentdom.Repository.HasActiveRetry.
func (r *AgentRepository) HasActiveRetry(ctx context.Context, conversationID uuid.UUID) (bool, error) {
	return hasActiveRetry(ctx, r.db, conversationID)
}

func hasActiveRetry(ctx context.Context, db sqlx.QueryerContext, conversationID uuid.UUID) (bool, error) {
	var exists bool
	err := sqlx.GetContext(ctx, db, &exists, `
		SELECT EXISTS (
			SELECT 1 FROM agent_conversations
			WHERE retry_of_conversation_id = $1 AND status IN ('queued', 'running') AND deleted_at IS NULL
		)`, conversationID.String())
	return exists, err
}

// ListConversationEvents returns one keyset-paginated page of a
// conversation's events (see agentdom.ConversationEventWindow), always
// ascending by event_index, plus the conversation's current total event
// count.
//
// Unlike ListConversations above, this needs no separate "fetch one extra
// row" probe for hasMore-toward-the-start: event_index is gapless and
// 0-based within a conversation, so the caller
// (writeConversationEventWindowResponse) gets that for free from
// first.EventIndex > 0. There is no equivalent probe toward the tail —
// this is a live stream, so "nothing newer" can never be more than true as
// of this query — see that function's doc comment for how it handles the
// asymmetry.
func (r *AgentRepository) ListConversationEvents(ctx context.Context, conversationID uuid.UUID, window agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
	var total int64
	if err := r.db.GetContext(ctx, &total, `SELECT COUNT(*) FROM agent_conversation_events WHERE conversation_id = $1`, conversationID.String()); err != nil {
		return nil, 0, err
	}

	var (
		recs  []agentConversationEventRecord
		query string
		args  []any
	)
	switch {
	case window.After != nil:
		cur, err := agentdom.DecodeConversationEventCursor(*window.After)
		if err != nil {
			return nil, 0, fmt.Errorf("%w: %s", agentdom.ErrConversationEventInvalidCursor, err)
		}
		query = `
			SELECT id, conversation_id, event_index, event_type, event_source, payload, created_at
			FROM agent_conversation_events
			WHERE conversation_id = $1 AND event_index > $2
			ORDER BY event_index ASC LIMIT $3`
		args = []any{conversationID.String(), cur.EventIndex, window.Limit}
	case window.Before != nil:
		cur, err := agentdom.DecodeConversationEventCursor(*window.Before)
		if err != nil {
			return nil, 0, fmt.Errorf("%w: %s", agentdom.ErrConversationEventInvalidCursor, err)
		}
		// Newest-first so LIMIT keeps the events immediately preceding the
		// cursor rather than the oldest ones in the conversation; reversed
		// below to the ascending order every caller expects.
		query = `
			SELECT id, conversation_id, event_index, event_type, event_source, payload, created_at
			FROM agent_conversation_events
			WHERE conversation_id = $1 AND event_index < $2
			ORDER BY event_index DESC LIMIT $3`
		args = []any{conversationID.String(), cur.EventIndex, window.Limit}
	default:
		// Neither bound: the newest page, so a conversation can be opened on
		// its tail without a separate round trip to learn its length first.
		query = `
			SELECT id, conversation_id, event_index, event_type, event_source, payload, created_at
			FROM agent_conversation_events
			WHERE conversation_id = $1
			ORDER BY event_index DESC LIMIT $2`
		args = []any{conversationID.String(), window.Limit}
	}
	if err := r.db.SelectContext(ctx, &recs, query, args...); err != nil {
		return nil, 0, err
	}
	if window.After == nil {
		slices.Reverse(recs)
	}

	result := make([]*agentdom.AgentConversationEvent, 0, len(recs))
	for _, rec := range recs {
		e, err := conversationEventFromRecord(rec)
		if err != nil {
			return nil, 0, err
		}
		result = append(result, e)
	}
	return result, total, nil
}

// CreateConversationEvent inserts a new conversation event record.
func (r *AgentRepository) CreateConversationEvent(ctx context.Context, e *agentdom.AgentConversationEvent) error {
	rec, err := conversationEventToRecord(e)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO agent_conversation_events (id, conversation_id, event_index, event_type, event_source, payload, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		rec.ID, rec.ConversationID, rec.EventIndex, rec.EventType, rec.EventSource, rec.Payload, rec.CreatedAt,
	)
	return err
}

// -------------------------------------------------------------------------
// Parallelism queue (agent_pending_triggers) — see
// agentdom.Agent.ParallelismLimit and agentdom.PendingTrigger's doc comments.
// -------------------------------------------------------------------------

type pendingTriggerRecord struct {
	ID                  string    `db:"id"`
	AgentID             string    `db:"agent_id"`
	ConversationID      string    `db:"conversation_id"`
	Topic               string    `db:"topic"`
	Payload             []byte    `db:"payload"`
	EnvironmentID       *string   `db:"environment_id"`
	EnvironmentFolderID *string   `db:"environment_folder_id"`
	CreatedAt           time.Time `db:"created_at"`
}

// CountRunningConversations returns how many of agentID's conversations are
// currently status "running", across every project.
func (r *AgentRepository) CountRunningConversations(ctx context.Context, agentID uuid.UUID) (int, error) {
	var count int
	err := r.db.GetContext(ctx, &count, `
		SELECT count(*) FROM agent_conversations WHERE agent_id = $1 AND status = 'running'`,
		agentID.String())
	return count, err
}

// CountRunningConversationsInFolder returns how many conversations, across
// every agent, are currently status "running" and attached to
// environmentID/folderID. folderID nil is matched with "IS NULL", not "=
// NULL" (see the CASE below), so it correctly counts conversations attached
// to environmentID with no specific folder as their own bucket.
func (r *AgentRepository) CountRunningConversationsInFolder(ctx context.Context, environmentID uuid.UUID, folderID *uuid.UUID) (int, error) {
	var count int
	err := r.db.GetContext(ctx, &count, `
		SELECT count(*)
		FROM agent_conversations c
		LEFT JOIN environment_folders running_folder ON running_folder.id = c.environment_folder_id
		LEFT JOIN environment_folders target_folder ON target_folder.id = $2
		WHERE c.status = 'running' AND c.environment_id = $1
		  AND (`+folderOverlapPredicate("c.environment_folder_id", "running_folder", "target_folder")+`)`,
		environmentID.String(), nullableUUIDString(uuidOrNil(folderID)))
	return count, err
}

// folderOverlapPredicate is the shared "these two folders share a working
// directory" condition behind CountRunningConversationsInFolder and
// DequeueOldestPendingTriggerForFolder — see checkFolderCapacity's doc
// comment on the server side for why this exists as its own constraint
// independent of ParallelismLimit.
//
// environment_folders.path is an absolute filesystem path inside the
// environment's container (see that struct's doc comment), unique per
// environment — a folder and any folder path-nested inside it are the same
// underlying directory tree on disk, so two conversations running one in
// each still race the same files a plain exact-folder-match would have
// caught. starts_with (not LIKE, which would treat any '%'/'_' that
// happened to appear in a path as a wildcard) checks that nesting in both
// directions, since either side of the comparison could be the ancestor.
//
// nullFolderIDCol is the raw (non-joined) environment_folder_id column for
// "this side" of the comparison — checked directly rather than via
// runningAlias.path IS NULL so a row whose folder was itself deleted out
// from under it (environment_folders row gone, but the FK column an
// orphaned non-NULL UUID — shouldn't happen, but see it coming) isn't
// silently treated the same as "no folder set". A NULL folder on either
// side is treated as "the whole environment" and conflicts with every
// folder in it, including another NULL-folder conversation — the
// conservative reading when a conversation's own scope isn't narrowed to
// one specific directory.
func folderOverlapPredicate(nullFolderIDCol, runningAlias, targetAlias string) string {
	return nullFolderIDCol + ` IS NULL
		OR ` + targetAlias + `.path IS NULL
		OR ` + runningAlias + `.path = ` + targetAlias + `.path
		OR starts_with(` + runningAlias + `.path, ` + targetAlias + `.path || '/')
		OR starts_with(` + targetAlias + `.path, ` + runningAlias + `.path || '/')`
}

// CreatePendingTrigger persists a trigger held back from dispatch.
func (r *AgentRepository) CreatePendingTrigger(ctx context.Context, t *agentdom.PendingTrigger) error {
	payload, err := json.Marshal(t.Payload)
	if err != nil {
		return fmt.Errorf("marshal pending trigger payload for conversation %s: %w", t.ConversationID, err)
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO agent_pending_triggers (id, agent_id, conversation_id, topic, payload, environment_id, environment_folder_id, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		t.ID.String(), t.AgentID.String(), t.ConversationID.String(), t.Topic, payload,
		nullableUUIDString(uuidOrNil(t.EnvironmentID)), nullableUUIDString(uuidOrNil(t.EnvironmentFolderID)), t.CreatedAt,
	)
	return err
}

const pendingTriggerSelectCols = `id, agent_id, conversation_id, topic, payload, environment_id, environment_folder_id, created_at`

// pendingTriggerSelectColsQualified is pendingTriggerSelectCols with every
// column qualified by the "pt" alias — required once a query joins
// agent_pending_triggers against environment_folders (see
// DequeueOldestPendingTriggerForFolder below), since environment_folders
// has its own id/created_at columns that would otherwise make an
// unqualified SELECT ambiguous.
const pendingTriggerSelectColsQualified = `pt.id, pt.agent_id, pt.conversation_id, pt.topic, pt.payload, pt.environment_id, pt.environment_folder_id, pt.created_at`

// DequeueOldestPendingTrigger atomically returns and deletes agentID's
// oldest PendingTrigger (FIFO), or (nil, nil) if it has none. FOR UPDATE
// SKIP LOCKED so two concurrent callers (this codebase runs multiple
// consumer-group replicas — see worker.AutomationConsumer's own doc
// comments on concurrent replicas) never both dequeue the same row and
// double-dispatch it.
func (r *AgentRepository) DequeueOldestPendingTrigger(ctx context.Context, agentID uuid.UUID) (*agentdom.PendingTrigger, error) {
	return r.dequeueOldestPendingTrigger(ctx, `
		SELECT `+pendingTriggerSelectCols+`
		FROM agent_pending_triggers
		WHERE agent_id = $1
		ORDER BY created_at ASC
		LIMIT 1
		FOR UPDATE SKIP LOCKED`, agentID.String())
}

// DequeueOldestPendingTriggerForFolder is DequeueOldestPendingTrigger's
// folder-scoped sibling — see the domain interface's doc comment. Folder
// overlap (including folderID nil, and ancestor/descendant matches) is
// resolved the same folderOverlapPredicate way CountRunningConversationsInFolder
// uses — see that helper's doc comment.
func (r *AgentRepository) DequeueOldestPendingTriggerForFolder(ctx context.Context, environmentID uuid.UUID, folderID *uuid.UUID) (*agentdom.PendingTrigger, error) {
	return r.dequeueOldestPendingTrigger(ctx, `
		SELECT `+pendingTriggerSelectColsQualified+`
		FROM agent_pending_triggers pt
		LEFT JOIN environment_folders pt_folder ON pt_folder.id = pt.environment_folder_id
		LEFT JOIN environment_folders target_folder ON target_folder.id = $2
		WHERE pt.environment_id = $1
		  AND (`+folderOverlapPredicate("pt.environment_folder_id", "pt_folder", "target_folder")+`)
		ORDER BY pt.created_at ASC
		LIMIT 1
		FOR UPDATE OF pt SKIP LOCKED`, environmentID.String(), nullableUUIDString(uuidOrNil(folderID)))
}

// dequeueOldestPendingTrigger is the shared SELECT-then-DELETE-then-return
// core of DequeueOldestPendingTrigger and its folder-scoped sibling — only
// the query (and its args) differ between the two.
func (r *AgentRepository) dequeueOldestPendingTrigger(ctx context.Context, selectQuery string, args ...any) (*agentdom.PendingTrigger, error) {
	var result *agentdom.PendingTrigger
	err := WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		var rec pendingTriggerRecord
		err := tx.GetContext(ctx, &rec, selectQuery, args...)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_pending_triggers WHERE id = $1`, rec.ID); err != nil {
			return err
		}
		pt, err := pendingTriggerFromRecord(rec)
		if err != nil {
			return err
		}
		result = pt
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// DeletePendingTriggerByConversationID removes conversationID's pending
// trigger row, if it has one, reporting whether a row actually existed.
func (r *AgentRepository) DeletePendingTriggerByConversationID(ctx context.Context, conversationID uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx, `DELETE FROM agent_pending_triggers WHERE conversation_id = $1`, conversationID.String())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func pendingTriggerFromRecord(rec pendingTriggerRecord) (*agentdom.PendingTrigger, error) {
	var payload map[string]string
	if len(rec.Payload) > 0 {
		if err := json.Unmarshal(rec.Payload, &payload); err != nil {
			return nil, fmt.Errorf("unmarshal pending trigger payload %s: %w", rec.ID, err)
		}
	}
	pt := &agentdom.PendingTrigger{
		ID:             mustParseUUID(rec.ID),
		AgentID:        mustParseUUID(rec.AgentID),
		ConversationID: mustParseUUID(rec.ConversationID),
		Topic:          rec.Topic,
		Payload:        payload,
		CreatedAt:      rec.CreatedAt,
	}
	if rec.EnvironmentID != nil {
		id := mustParseUUID(*rec.EnvironmentID)
		pt.EnvironmentID = &id
	}
	if rec.EnvironmentFolderID != nil {
		id := mustParseUUID(*rec.EnvironmentFolderID)
		pt.EnvironmentFolderID = &id
	}
	return pt, nil
}

// -------------------------------------------------------------------------
// Chat Sessions
// -------------------------------------------------------------------------

const chatSessionCols = `id, agent_id, project_id, member_id, actor_account_id, title, last_message_at, created_at, updated_at`

// ListChatSessions returns all chat sessions for the given agent and member.
func (r *AgentRepository) ListChatSessions(ctx context.Context, agentID, memberID uuid.UUID) ([]*agentdom.AgentChatSession, error) {
	var recs []agentChatSessionRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+chatSessionCols+` FROM agent_chat_sessions
		WHERE agent_id = $1 AND member_id = $2
		ORDER BY created_at DESC`, agentID.String(), memberID.String()); err != nil {
		return nil, err
	}
	result := make([]*agentdom.AgentChatSession, 0, len(recs))
	for _, rec := range recs {
		result = append(result, chatSessionFromRecord(rec))
	}
	return result, nil
}

// ListGlobalChatSessions returns all global chat sessions for the given
// agent and human actor (ListChatSessions' sibling, keyed by actor_account_id
// instead of member_id).
func (r *AgentRepository) ListGlobalChatSessions(ctx context.Context, agentID, actorAccountID uuid.UUID) ([]*agentdom.AgentChatSession, error) {
	var recs []agentChatSessionRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+chatSessionCols+` FROM agent_chat_sessions
		WHERE agent_id = $1 AND actor_account_id = $2
		ORDER BY created_at DESC`, agentID.String(), actorAccountID.String()); err != nil {
		return nil, err
	}
	result := make([]*agentdom.AgentChatSession, 0, len(recs))
	for _, rec := range recs {
		result = append(result, chatSessionFromRecord(rec))
	}
	return result, nil
}

// FindChatSessionByID returns a single chat session by its primary key.
func (r *AgentRepository) FindChatSessionByID(ctx context.Context, id uuid.UUID) (*agentdom.AgentChatSession, error) {
	var rec agentChatSessionRecord
	if err := r.db.GetContext(ctx, &rec, `SELECT `+chatSessionCols+` FROM agent_chat_sessions WHERE id = $1`, id.String()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, agentdom.ErrChatSessionNotFound
		}
		return nil, err
	}
	return chatSessionFromRecord(rec), nil
}

// CreateChatSession inserts a new chat session record.
func (r *AgentRepository) CreateChatSession(ctx context.Context, s *agentdom.AgentChatSession) error {
	rec := chatSessionToRecord(s)
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO agent_chat_sessions (id, agent_id, project_id, member_id, actor_account_id, title, last_message_at, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		rec.ID, rec.AgentID, rec.ProjectID, rec.MemberID, rec.ActorAccountID, rec.Title, rec.LastMessageAt, rec.CreatedAt, rec.UpdatedAt,
	)
	return err
}

// UpdateChatSession saves the full chat session record.
func (r *AgentRepository) UpdateChatSession(ctx context.Context, s *agentdom.AgentChatSession) error {
	rec := chatSessionToRecord(s)
	_, err := r.db.ExecContext(ctx, `
		UPDATE agent_chat_sessions SET agent_id=$1, project_id=$2, member_id=$3, title=$4, last_message_at=$5, updated_at=$6
		WHERE id=$7`,
		rec.AgentID, rec.ProjectID, rec.MemberID, rec.Title, rec.LastMessageAt, rec.UpdatedAt, rec.ID,
	)
	return err
}

// -------------------------------------------------------------------------
// Mapping helpers
// -------------------------------------------------------------------------

func agentFromReadRow(row agentRecord) (*agentdom.Agent, error) {
	scope := agentdom.AgentScope(row.AgentScope)
	if scope == "" {
		scope = agentdom.AgentScopeProject
	}
	a := &agentdom.Agent{
		ID:                 mustParseUUID(row.ID),
		ProjectID:          uuidFromNullable(row.ProjectID),
		AgentScope:         scope,
		Name:               row.Name,
		Handle:             row.Handle,
		Description:        row.Description,
		AvatarKey:          row.AvatarKey,
		AvatarThumbKey:     row.AvatarThumbKey,
		AgentType:          row.AgentType,
		LLMProvider:        row.LLMProvider,
		LLMModel:           row.LLMModel,
		LLMAPIKeySecret:    row.LLMAPIKeySecret,
		LLMBaseURL:         row.LLMBaseURL,
		ACPProvider:        row.ACPProvider,
		HasACPBridgeToken:  row.ACPBridgeTokenHash != nil && *row.ACPBridgeTokenHash != "",
		HasMCPAPIKey:       row.HasMCPAPIKey,
		CLIProvider:        row.CLIProvider,
		CLIModel:           row.CLIModel,
		CLIAuthMode:        row.CLIAuthMode,
		CLIAPIKeySecret:    row.CLIAPIKeySecret,
		CLILoginVerifiedAt: row.CLILoginVerifiedAt,
		SystemPrompt:       row.SystemPrompt,
		MaxIterations:      row.MaxIterations,
		TimeoutMinutes:     row.TimeoutMinutes,
		ParallelismLimit:   row.ParallelismLimit,
		GitCommitterName:   row.GitCommitterName,
		GitCommitterEmail:  row.GitCommitterEmail,
		DockerEnabled:      row.DockerEnabled,
		CreatedAt:          row.CreatedAt,
		UpdatedAt:          row.UpdatedAt,
		DeletedAt:          row.DeletedAt,

		AssignedCommentTrigger:       row.AssignedCommentTrigger,
		AssignedCommentWindowMinutes: row.AssignedCommentWindowMinutes,

		TriggerTaskAssigned:      row.TriggerTaskAssigned,
		TriggerCommentMention:    row.TriggerCommentMention,
		TriggerDescriptionWrite:  row.TriggerDescriptionWrite,
		TriggerAutomationMessage: row.TriggerAutomationMessage,
		TriggerChatMessage:       row.TriggerChatMessage,
	}
	if row.AllowedProjectIDs != nil {
		// A list that cannot be read must fail, never read as unrestricted.
		if err := json.Unmarshal(row.AllowedProjectIDs, &a.AllowedProjectIDs); err != nil {
			return nil, fmt.Errorf("agent %s: allowed_project_ids: %w", row.ID, err)
		}
	}
	if row.ACPBridgeTokenHash != nil {
		a.ACPBridgeTokenHash = *row.ACPBridgeTokenHash
	}
	a.ACPModel = row.ACPModel
	a.ACPEffort = row.ACPEffort
	a.ACPAutoApprove = row.ACPAutoApprove
	if len(row.ACPCommand) > 0 {
		var cmd []string
		if err := json.Unmarshal(row.ACPCommand, &cmd); err != nil {
			return nil, fmt.Errorf("unmarshal acp_command for agent %s: %w", row.ID, err)
		}
		a.ACPCommand = cmd
	}
	if row.CreatedBy != nil {
		id := mustParseUUID(*row.CreatedBy)
		a.CreatedBy = &id
	}
	if row.MemberID != nil {
		mid := mustParseUUID(*row.MemberID)
		a.MemberID = &mid
	}
	if row.DefaultEnvironmentID != nil {
		eid := mustParseUUID(*row.DefaultEnvironmentID)
		a.DefaultEnvironmentID = &eid
	}
	if row.DefaultFolderID != nil {
		fid := mustParseUUID(*row.DefaultFolderID)
		a.DefaultFolderID = &fid
	}
	return a, nil
}

// cliAuthModeOrDefault defaults an empty CLIAuthMode to "login" — mirrors
// cli_auth_mode's own column-level DEFAULT 'login' (migration 000049), so a
// non-provider_cli agent's record (which never sets CLIAuthMode at all)
// still round-trips a value consistent with what a fresh row would carry.
func cliAuthModeOrDefault(mode string) string {
	if mode == "" {
		return agentdom.CLIAuthModeLogin
	}
	return mode
}

func agentToRecord(a *agentdom.Agent) (agentRecord, error) {
	agentType := a.AgentType
	if agentType == "" {
		agentType = agentdom.AgentTypeLLM
	}
	cmd := a.ACPCommand
	if cmd == nil {
		cmd = []string{}
	}
	cmdJSON, err := json.Marshal(cmd)
	if err != nil {
		return agentRecord{}, fmt.Errorf("marshal acp_command for agent %s: %w", a.ID, err)
	}
	rec := agentRecord{
		ID:                 a.ID.String(),
		ProjectID:          nullableUUIDString(a.ProjectID),
		Handle:             a.Handle,
		AgentType:          agentType,
		LLMProvider:        a.LLMProvider,
		LLMModel:           a.LLMModel,
		LLMAPIKeySecret:    a.LLMAPIKeySecret,
		LLMBaseURL:         a.LLMBaseURL,
		ACPProvider:        a.ACPProvider,
		ACPCommand:         cmdJSON,
		ACPModel:           a.ACPModel,
		ACPEffort:          a.ACPEffort,
		ACPAutoApprove:     a.ACPAutoApprove,
		CLIProvider:        a.CLIProvider,
		CLIModel:           a.CLIModel,
		CLIAuthMode:        cliAuthModeOrDefault(a.CLIAuthMode),
		CLIAPIKeySecret:    a.CLIAPIKeySecret,
		CLILoginVerifiedAt: a.CLILoginVerifiedAt,
		SystemPrompt:       a.SystemPrompt,
		MaxIterations:      a.MaxIterations,
		TimeoutMinutes:     a.TimeoutMinutes,
		ParallelismLimit:   a.ParallelismLimit,
		GitCommitterName:   a.GitCommitterName,
		GitCommitterEmail:  a.GitCommitterEmail,
		DockerEnabled:      a.DockerEnabled,
		CreatedAt:          a.CreatedAt,
		UpdatedAt:          a.UpdatedAt,

		AssignedCommentTrigger:       a.AssignedCommentTrigger,
		AssignedCommentWindowMinutes: a.AssignedCommentWindowMinutes,

		TriggerTaskAssigned:      a.TriggerTaskAssigned,
		TriggerCommentMention:    a.TriggerCommentMention,
		TriggerDescriptionWrite:  a.TriggerDescriptionWrite,
		TriggerAutomationMessage: a.TriggerAutomationMessage,
		TriggerChatMessage:       a.TriggerChatMessage,
	}
	if a.CreatedBy != nil {
		s := a.CreatedBy.String()
		rec.CreatedBy = &s
	}
	if a.DefaultEnvironmentID != nil {
		s := a.DefaultEnvironmentID.String()
		rec.DefaultEnvironmentID = &s
	}
	if a.DefaultFolderID != nil {
		s := a.DefaultFolderID.String()
		rec.DefaultFolderID = &s
	}
	return rec, nil
}

func mcpServerFromRecord(rec agentMCPServerRecord) (*agentdom.AgentMCPServer, error) {
	var args []string
	if err := json.Unmarshal(rec.Args, &args); err != nil {
		return nil, err
	}
	var env map[string]string
	if err := json.Unmarshal(rec.Env, &env); err != nil {
		return nil, err
	}
	headers := map[string]string{}
	if len(rec.Headers) > 0 {
		if err := json.Unmarshal(rec.Headers, &headers); err != nil {
			return nil, err
		}
	}
	return &agentdom.AgentMCPServer{
		ID:         mustParseUUID(rec.ID),
		AgentID:    mustParseUUID(rec.AgentID),
		ServerName: rec.ServerName,
		Transport:  rec.Transport,
		Command:    rec.Command,
		Args:       args,
		URL:        rec.URL,
		Env:        env,
		Headers:    headers,
		IsEnabled:  rec.IsEnabled,
		CreatedAt:  rec.CreatedAt,
		UpdatedAt:  rec.UpdatedAt,
	}, nil
}

func mcpServerToRecord(s *agentdom.AgentMCPServer) (agentMCPServerRecord, error) {
	args, err := json.Marshal(s.Args)
	if err != nil {
		return agentMCPServerRecord{}, err
	}
	env, err := json.Marshal(s.Env)
	if err != nil {
		return agentMCPServerRecord{}, err
	}
	hdrs := s.Headers
	if hdrs == nil {
		hdrs = map[string]string{}
	}
	headers, err := json.Marshal(hdrs)
	if err != nil {
		return agentMCPServerRecord{}, err
	}
	return agentMCPServerRecord{
		ID:         s.ID.String(),
		AgentID:    s.AgentID.String(),
		ServerName: s.ServerName,
		Transport:  s.Transport,
		Command:    s.Command,
		Args:       args,
		URL:        s.URL,
		Env:        env,
		Headers:    headers,
		IsEnabled:  s.IsEnabled,
		CreatedAt:  s.CreatedAt,
		UpdatedAt:  s.UpdatedAt,
	}, nil
}

func skillFromRecord(rec agentSkillRecord) (*agentdom.AgentSkill, error) {
	var triggers []string
	if err := json.Unmarshal(rec.Triggers, &triggers); err != nil {
		return nil, err
	}
	return &agentdom.AgentSkill{
		ID:           mustParseUUID(rec.ID),
		AgentID:      mustParseUUID(rec.AgentID),
		SkillName:    rec.SkillName,
		SkillSource:  rec.SkillSource,
		SkillContent: rec.SkillContent,
		SourceURL:    rec.SourceURL,
		Triggers:     triggers,
		IsEnabled:    rec.IsEnabled,
		CreatedAt:    rec.CreatedAt,
		UpdatedAt:    rec.UpdatedAt,
	}, nil
}

func skillToRecord(s *agentdom.AgentSkill) (agentSkillRecord, error) {
	triggers, err := json.Marshal(s.Triggers)
	if err != nil {
		return agentSkillRecord{}, err
	}
	return agentSkillRecord{
		ID:           s.ID.String(),
		AgentID:      s.AgentID.String(),
		SkillName:    s.SkillName,
		SkillSource:  s.SkillSource,
		SkillContent: s.SkillContent,
		SourceURL:    s.SourceURL,
		Triggers:     triggers,
		IsEnabled:    s.IsEnabled,
		CreatedAt:    s.CreatedAt,
		UpdatedAt:    s.UpdatedAt,
	}, nil
}

func hookFromRecord(rec agentHookRecord) *agentdom.AgentHook {
	return &agentdom.AgentHook{
		ID:             mustParseUUID(rec.ID),
		AgentID:        mustParseUUID(rec.AgentID),
		Event:          rec.Event,
		Matcher:        rec.Matcher,
		Command:        rec.Command,
		TimeoutSeconds: rec.TimeoutSeconds,
		Blocking:       rec.Blocking,
		OnError:        rec.OnError,
		Enabled:        rec.Enabled,
		Position:       rec.Position,
		CreatedAt:      rec.CreatedAt,
		UpdatedAt:      rec.UpdatedAt,
	}
}

func envVarFromRecord(rec agentEnvVarRecord) *agentdom.AgentEnvironmentVariable {
	return &agentdom.AgentEnvironmentVariable{
		ID:             mustParseUUID(rec.ID),
		AgentID:        mustParseUUID(rec.AgentID),
		Key:            rec.Key,
		EncryptedValue: rec.EncryptedValue,
		CreatedAt:      rec.CreatedAt,
		UpdatedAt:      rec.UpdatedAt,
	}
}

func conversationFromRecord(rec agentConversationRecord) *agentdom.AgentConversation {
	c := &agentdom.AgentConversation{
		ID:              mustParseUUID(rec.ID),
		AgentID:         mustParseUUID(rec.AgentID),
		ProjectID:       uuidFromNullable(rec.ProjectID),
		TriggerType:     rec.TriggerType,
		Audience:        agentdom.ConversationAudience(rec.Audience),
		Status:          rec.Status,
		IterationCount:  int(rec.IterationCount),
		InputTokens:     rec.InputTokens,
		OutputTokens:    rec.OutputTokens,
		TotalTokens:     rec.TotalTokens,
		CostUSD:         rec.CostUSD,
		ErrorMessage:    rec.ErrorMessage,
		InterruptReason: rec.InterruptReason,
		PRUrl:           rec.PRUrl,
		Title:           rec.Title,
		TitleSetByUser:  rec.TitleSetByUser,
		DeletedAt:       rec.DeletedAt,
		StartedAt:       rec.StartedAt,
		FinishedAt:      rec.FinishedAt,
		CreatedAt:       rec.CreatedAt,
		UpdatedAt:       rec.UpdatedAt,
	}
	if rec.TaskID != nil {
		id := mustParseUUID(*rec.TaskID)
		c.TaskID = &id
	}
	if rec.CommentID != nil {
		id := mustParseUUID(*rec.CommentID)
		c.CommentID = &id
	}
	if rec.ChatSessionID != nil {
		id := mustParseUUID(*rec.ChatSessionID)
		c.ChatSessionID = &id
	}
	if rec.TriggeredByMemberID != nil {
		id := mustParseUUID(*rec.TriggeredByMemberID)
		c.TriggeredByMemberID = &id
	}
	if rec.ActorAccountID != nil {
		id := mustParseUUID(*rec.ActorAccountID)
		c.ActorAccountID = &id
	}
	if rec.RepoPluginID != nil {
		id := mustParseUUID(*rec.RepoPluginID)
		c.RepoPluginID = &id
	}
	if rec.EnvironmentID != nil {
		id := mustParseUUID(*rec.EnvironmentID)
		c.EnvironmentID = &id
	}
	if rec.EnvironmentFolderID != nil {
		id := mustParseUUID(*rec.EnvironmentFolderID)
		c.EnvironmentFolderID = &id
	}
	if rec.RetryOfConvID != nil {
		id := mustParseUUID(*rec.RetryOfConvID)
		c.RetryOfConversationID = &id
	}
	return c
}

func conversationToRecord(c *agentdom.AgentConversation) agentConversationRecord {
	rec := agentConversationRecord{
		ID:           c.ID.String(),
		AgentID:      c.AgentID.String(),
		ProjectID:    nullableUUIDString(c.ProjectID),
		TriggerType:  c.TriggerType,
		Status:       c.Status,
		ErrorMessage: c.ErrorMessage,
		PRUrl:        c.PRUrl,
		StartedAt:    c.StartedAt,
		FinishedAt:   c.FinishedAt,
		CreatedAt:    c.CreatedAt,
		UpdatedAt:    c.UpdatedAt,
	}
	if c.TaskID != nil {
		s := c.TaskID.String()
		rec.TaskID = &s
	}
	if c.CommentID != nil {
		s := c.CommentID.String()
		rec.CommentID = &s
	}
	if c.ChatSessionID != nil {
		s := c.ChatSessionID.String()
		rec.ChatSessionID = &s
	}
	if c.TriggeredByMemberID != nil {
		s := c.TriggeredByMemberID.String()
		rec.TriggeredByMemberID = &s
	}
	if c.ActorAccountID != nil {
		s := c.ActorAccountID.String()
		rec.ActorAccountID = &s
	}
	if c.RepoPluginID != nil {
		s := c.RepoPluginID.String()
		rec.RepoPluginID = &s
	}
	if c.EnvironmentID != nil {
		s := c.EnvironmentID.String()
		rec.EnvironmentID = &s
	}
	if c.EnvironmentFolderID != nil {
		s := c.EnvironmentFolderID.String()
		rec.EnvironmentFolderID = &s
	}
	if c.RetryOfConversationID != nil {
		s := c.RetryOfConversationID.String()
		rec.RetryOfConvID = &s
	}
	return rec
}

func conversationEventFromRecord(rec agentConversationEventRecord) (*agentdom.AgentConversationEvent, error) {
	var payload map[string]any
	if err := json.Unmarshal(rec.Payload, &payload); err != nil {
		return nil, err
	}
	return &agentdom.AgentConversationEvent{
		ID:             mustParseUUID(rec.ID),
		ConversationID: mustParseUUID(rec.ConversationID),
		EventIndex:     rec.EventIndex,
		EventType:      rec.EventType,
		EventSource:    rec.EventSource,
		Payload:        payload,
		CreatedAt:      rec.CreatedAt,
	}, nil
}

func conversationEventToRecord(e *agentdom.AgentConversationEvent) (agentConversationEventRecord, error) {
	payload, err := json.Marshal(e.Payload)
	if err != nil {
		return agentConversationEventRecord{}, err
	}
	return agentConversationEventRecord{
		ID:             e.ID.String(),
		ConversationID: e.ConversationID.String(),
		EventIndex:     e.EventIndex,
		EventType:      e.EventType,
		EventSource:    e.EventSource,
		Payload:        jsonbSafeEventPayload(payload),
		CreatedAt:      e.CreatedAt,
	}, nil
}

func chatSessionFromRecord(rec agentChatSessionRecord) *agentdom.AgentChatSession {
	s := &agentdom.AgentChatSession{
		ID:            mustParseUUID(rec.ID),
		AgentID:       mustParseUUID(rec.AgentID),
		ProjectID:     uuidFromNullable(rec.ProjectID),
		MemberID:      uuidFromNullable(rec.MemberID),
		Title:         rec.Title,
		LastMessageAt: rec.LastMessageAt,
		CreatedAt:     rec.CreatedAt,
		UpdatedAt:     rec.UpdatedAt,
	}
	if rec.ActorAccountID != nil {
		id := mustParseUUID(*rec.ActorAccountID)
		s.ActorAccountID = &id
	}
	return s
}

func chatSessionToRecord(s *agentdom.AgentChatSession) agentChatSessionRecord {
	rec := agentChatSessionRecord{
		ID:            s.ID.String(),
		AgentID:       s.AgentID.String(),
		ProjectID:     nullableUUIDString(s.ProjectID),
		MemberID:      nullableUUIDString(s.MemberID),
		Title:         s.Title,
		LastMessageAt: s.LastMessageAt,
		CreatedAt:     s.CreatedAt,
		UpdatedAt:     s.UpdatedAt,
	}
	if s.ActorAccountID != nil {
		id := s.ActorAccountID.String()
		rec.ActorAccountID = &id
	}
	return rec
}

// -------------------------------------------------------------------------
// Activity Feed
// -------------------------------------------------------------------------
