package agentdom

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Repository is the storage contract for agent aggregates.
type Repository interface {
	AgentRepository
	MCPServerRepository
	SkillRepository
	EnvVarRepository
	HookRepository
	ConversationRepository
	ChatSessionRepository
}

// AgentFilter narrows an agent listing. Zero values match everything.
type AgentFilter struct {
	// AllowedInProject, when set, keeps only agents whose allowlist permits
	// that project.
	AllowedInProject *uuid.UUID
	// Scope keeps only agents of that AgentScope ("project" or "global").
	// Only meaningful when listing a project's agents.
	Scope AgentScope
	// Search is split on whitespace; every word must appear (case-insensitive)
	// in the agent's name, handle or description.
	Search string
	// IDs, when non-empty, keeps only these agents — a batch lookup of known ids.
	IDs []uuid.UUID
}

// AgentRepository defines storage operations for agents.
type AgentRepository interface {
	// ListAgents returns up to limit agents visible in the given project, by
	// name, after the agent cursorAfter names (nil = first page), plus whether
	// more follow. The project's own project-scoped agents and any global agents
	// currently invited into it are both visible; filter.Scope narrows to one.
	ListAgents(ctx context.Context, projectID uuid.UUID, filter AgentFilter, cursorAfter *string, limit int) ([]*Agent, bool, error)
	// ListAllAgents returns every agent visible in the project (optionally one
	// scope), for server-side jobs that need the whole set such as picking an
	// agent automatically. It is not exposed over the API.
	ListAllAgents(ctx context.Context, projectID uuid.UUID, scope AgentScope) ([]*Agent, error)
	FindAgentByID(ctx context.Context, id uuid.UUID) (*Agent, error)
	// FindVisibleAgentInProject returns a single agent by ID, but only if it
	// is visible in projectID — its own project-scoped agent, or a global
	// agent currently invited into it (same project_members join as
	// ListAgents/FindAgentByHandle). Returns ErrAgentNotFound otherwise, so
	// a project-scoped detail page (GET /projects/:id/agents/:agentId) can
	// resolve an invited global agent the same way the project's agent list
	// already does, instead of 404ing on it.
	FindVisibleAgentInProject(ctx context.Context, projectID, agentID uuid.UUID) (*Agent, error)
	FindAgentByHandle(ctx context.Context, projectID uuid.UUID, handle string) (*Agent, error)
	CreateAgent(ctx context.Context, a *Agent) error
	// SetAllowedProjectIDs replaces a global agent's project allowlist (nil:
	// unrestricted). It is deliberately not part of UpdateAgent, which
	// project-level routes also reach. It can start and end memberships through
	// the agent's groups: call it inside GroupAccess.Change (package projectsvc).
	SetAllowedProjectIDs(ctx context.Context, agentID uuid.UUID, ids *[]uuid.UUID) error
	UpdateAgent(ctx context.Context, a *Agent) error
	SoftDeleteAgent(ctx context.Context, id uuid.UUID) error
	// SetMemberID sets the project_members.id for an agent after it has been added.
	SetAgentMemberID(ctx context.Context, agentID, memberID uuid.UUID) error
	// CreateAgentWithMembership atomically inserts the agent and its
	// project_members row within a single database transaction.
	CreateAgentWithMembership(ctx context.Context, a *Agent, memberID, projectID uuid.UUID, roleIDs []uuid.UUID, createdBy *uuid.UUID) error
	// SoftDeleteAgentWithMembership atomically soft-deletes both the agent and
	// its project_members row within a single database transaction.
	SoftDeleteAgentWithMembership(ctx context.Context, projectID, agentID uuid.UUID) error
	// SetACPBridgeTokenHash stores the SHA-256 hash of a newly generated
	// local-bridge auth token, replacing any previous one.
	SetACPBridgeTokenHash(ctx context.Context, agentID uuid.UUID, hash string) error
	// ReplaceAPIKeyHash gives the agent a single API key: its active keys are
	// revoked and one with the given SHA-256 hash is created, so the previous
	// key stops authenticating the moment this is called.
	ReplaceAPIKeyHash(ctx context.Context, agentID uuid.UUID, hash string) error
	// SetCLILoginVerifiedAt records that a provider_cli agent's CLI login
	// was just confirmed (a file-existence probe — see VerifyCLILogin), by
	// itself, never as part of the general UpdateAgent path — an unrelated
	// name/model edit must never reset or backdate this timestamp.
	SetCLILoginVerifiedAt(ctx context.Context, agentID uuid.UUID, t time.Time) error

	// -- Global agents (AgentScope == AgentScopeGlobal, ProjectID == uuid.Nil).

	// ListGlobalAgents returns up to limit global-scope agents matching filter,
	// by name, after cursorAfter, plus whether more follow.
	ListGlobalAgents(ctx context.Context, filter AgentFilter, cursorAfter *string, limit int) ([]*Agent, bool, error)
	// ListAllGlobalAgents returns every global-scope agent, for server-side
	// jobs. It is not exposed over the API.
	ListAllGlobalAgents(ctx context.Context) ([]*Agent, error)
	// FindGlobalAgentByHandle looks up a global agent by its instance-wide
	// unique handle (enforced among live agents by the account-identifier trigger). Distinct from
	// FindAgentByHandle, which resolves within one project's visible agents
	// (its own project-scoped agents plus any global agents invited into it)
	// via the project_members join and would never match on projectID ==
	// uuid.Nil.
	FindGlobalAgentByHandle(ctx context.Context, handle string) (*Agent, error)
	CreateGlobalAgent(ctx context.Context, a *Agent) error
	// SoftDeleteGlobalAgentCascade soft-deletes the agent row and every
	// active project_members row referencing it, across every project it
	// was invited into, in one transaction.
	SoftDeleteGlobalAgentCascade(ctx context.Context, agentID uuid.UUID) error
	// ListInvitedProjectIDs returns the IDs of every project a global agent
	// currently has an active project_members row in — used to invalidate
	// each project's member-list cache when the agent is deleted.
	ListInvitedProjectIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error)
}

// MCPServerRepository defines storage for agent MCP server configurations.
type MCPServerRepository interface {
	ListMCPServers(ctx context.Context, agentID uuid.UUID) ([]*AgentMCPServer, error)
	FindMCPServerByID(ctx context.Context, id uuid.UUID) (*AgentMCPServer, error)
	CreateMCPServer(ctx context.Context, s *AgentMCPServer) error
	UpdateMCPServer(ctx context.Context, s *AgentMCPServer) error
	DeleteMCPServer(ctx context.Context, id uuid.UUID) error
}

// SkillRepository defines storage for agent skills.
type SkillRepository interface {
	ListSkills(ctx context.Context, agentID uuid.UUID) ([]*AgentSkill, error)
	FindSkillByID(ctx context.Context, id uuid.UUID) (*AgentSkill, error)
	CreateSkill(ctx context.Context, s *AgentSkill) error
	UpdateSkill(ctx context.Context, s *AgentSkill) error
	DeleteSkill(ctx context.Context, id uuid.UUID) error
}

// EnvVarRepository defines storage for agent secret environment variables.
type EnvVarRepository interface {
	ListEnvVars(ctx context.Context, agentID uuid.UUID) ([]*AgentEnvironmentVariable, error)
	FindEnvVarByID(ctx context.Context, id uuid.UUID) (*AgentEnvironmentVariable, error)
	FindEnvVarByKey(ctx context.Context, agentID uuid.UUID, key string) (*AgentEnvironmentVariable, error)
	CreateEnvVar(ctx context.Context, v *AgentEnvironmentVariable) error
	UpdateEnvVar(ctx context.Context, v *AgentEnvironmentVariable) error
	DeleteEnvVar(ctx context.Context, id uuid.UUID) error
}

// HookRepository defines storage for agent lifecycle hooks.
type HookRepository interface {
	ListHooks(ctx context.Context, agentID uuid.UUID) ([]*AgentHook, error)
	FindHookByID(ctx context.Context, id uuid.UUID) (*AgentHook, error)
	CreateHook(ctx context.Context, h *AgentHook) error
	UpdateHook(ctx context.Context, h *AgentHook) error
	DeleteHook(ctx context.Context, id uuid.UUID) error
}

// ConversationRepository defines storage for agent conversations.
type ConversationRepository interface {
	// ListConversations returns up to limit conversations matching the
	// filter, ordered newest-first, plus whether more pages remain.
	ListConversations(ctx context.Context, in ListConversationsFilter, limit int) (convs []*AgentConversation, hasMore bool, err error)
	FindConversationByID(ctx context.Context, id uuid.UUID) (*AgentConversation, error)
	// FindLatestConversationByChatSession returns the most recently created,
	// non-deleted conversation for a chat session, or (nil, nil) if the
	// session has none yet — an unstarted chat session is a normal state,
	// not an error, and so (deliberately, same nil result) is one whose
	// latest conversation the user has since deleted: the caller's own
	// conv == nil handling already starts a fresh conversation either way,
	// which is what stops a deleted one from being resumed instead.
	FindLatestConversationByChatSession(ctx context.Context, chatSessionID uuid.UUID) (*AgentConversation, error)
	CreateConversation(ctx context.Context, c *AgentConversation) error
	UpdateConversationStatus(ctx context.Context, id uuid.UUID, status string) error
	// FindPermissionRequest returns the permission request an acp agent
	// reported in a conversation, or ErrPermissionRequestNotFound.
	FindPermissionRequest(ctx context.Context, conversationID uuid.UUID, requestID string) (*PermissionRequest, error)
	// UpdateConversationTitle sets a user-chosen title, marking it
	// TitleSetByUser so agent-runner's own best-effort copy of goose's
	// session title (see docs/ai-agent/agent-runner-service.md) never
	// overwrites it again. A narrow, single-column UPDATE — not routed
	// through the (unused) full-record UpdateConversation below — so it
	// can never clobber a concurrent status/token update made by
	// agent-runner against the same row from an in-memory snapshot taken
	// before this call.
	UpdateConversationTitle(ctx context.Context, id uuid.UUID, title string) error
	// SoftDeleteConversation marks a conversation deleted_at = now(). Never
	// a hard DELETE — see agent_conversations' migration
	// (000058_add_conversation_title.sql) doc comment for why: agent-runner
	// may still be mid-teardown against this row, and
	// worker.AgentQueueConsumer's terminal-status lookup must still resolve
	// it. FindConversationByID is deliberately NOT filtered by deleted_at —
	// callers that must treat a deleted conversation as not-found do that
	// check themselves (see GetConversation/GetGlobalConversation).
	SoftDeleteConversation(ctx context.Context, id uuid.UUID) error
	// ClaimConversationStatus atomically transitions a conversation from
	// fromStatus to toStatus and reports whether it won the race (false means
	// another caller already moved the conversation out of fromStatus).
	ClaimConversationStatus(ctx context.Context, id uuid.UUID, fromStatus, toStatus string) (bool, error)
	// ClaimQueuedForDispatch is ClaimConversationStatus's capacity-
	// reverifying sibling for the specific "queued" -> "running" transition
	// a dispatch makes: it re-verifies agentID still has fewer than limit
	// conversations running atomically, in the same locked operation as the
	// claim itself, rather than trusting a plain count read taken moments
	// earlier by the caller — see the postgres implementation's doc comment
	// for why that distinction matters under concurrent dispatch.
	//
	// claimed=false covers two situations the caller MUST tell apart via
	// atCapacity: conversationID simply wasn't "queued" anymore (gone for
	// good, atCapacity=false), or it still is but the agent's free-slot
	// count came up short on this atomic re-check (atCapacity=true) — the
	// latter must be re-queued by the caller, never silently dropped, or
	// the conversation is stranded "queued" forever with nothing left to
	// ever advance it. See the postgres implementation's doc comment for
	// the full reasoning.
	ClaimQueuedForDispatch(ctx context.Context, conversationID, agentID uuid.UUID, limit int) (claimed, atCapacity bool, err error)
	UpdateConversation(ctx context.Context, c *AgentConversation) error
	// SaveConversationTrigger records the trigger a non-interactive
	// conversation was dispatched with (its stream topic and flat payload),
	// so RetryConversation can replay it later.
	SaveConversationTrigger(ctx context.Context, id uuid.UUID, topic string, payload map[string]string) error
	// FindConversationTrigger returns what SaveConversationTrigger stored;
	// ok is false when nothing was stored (conversations dispatched before
	// migration 000105, and chat conversations, which never store one).
	FindConversationTrigger(ctx context.Context, id uuid.UUID) (topic string, payload map[string]string, ok bool, err error)
	// HasActiveRetry reports whether a retry of conversationID is still
	// queued or running, so a second retry request doesn't start a duplicate.
	HasActiveRetry(ctx context.Context, conversationID uuid.UUID) (bool, error)
	// ListConversationEvents returns one page of a conversation's events per
	// window (see ConversationEventWindow), plus the conversation's current
	// total event count.
	ListConversationEvents(ctx context.Context, conversationID uuid.UUID, window ConversationEventWindow) ([]*AgentConversationEvent, int64, error)
	CreateConversationEvent(ctx context.Context, e *AgentConversationEvent) error

	// -- Parallelism queue (agent_pending_triggers) — see
	// Agent.ParallelismLimit and PendingTrigger's doc comments.

	// CountRunningConversations returns how many of agentID's conversations
	// are currently status "running", across every project — the count
	// dispatchOrEnqueue and AdvanceQueue compare against ParallelismLimit.
	CountRunningConversations(ctx context.Context, agentID uuid.UUID) (int, error)
	// CountRunningConversationsInFolder returns how many conversations,
	// across every agent, are currently status "running" and occupying
	// folderID (or any of its ancestor/descendant folders — see the
	// postgres implementation's folderOverlapPredicate for why a folder and
	// anything path-nested inside it share the same working directory on
	// disk and so count as the same occupied slot) within environmentID —
	// the count checkFolderCapacity compares against zero. folderID nil
	// matches (and is matched by) every folder in environmentID, treating a
	// conversation with no specific folder set as spanning the whole
	// environment.
	CountRunningConversationsInFolder(ctx context.Context, environmentID uuid.UUID, folderID *uuid.UUID) (int, error)
	// CreatePendingTrigger persists a trigger that couldn't be dispatched
	// immediately — see PendingTrigger's doc comment.
	CreatePendingTrigger(ctx context.Context, t *PendingTrigger) error
	// DequeueOldestPendingTrigger atomically returns and deletes agentID's
	// oldest PendingTrigger (FIFO), or (nil, nil) if it has none. Must use
	// SELECT ... FOR UPDATE SKIP LOCKED so that two concurrent callers (this
	// codebase runs multiple consumer-group replicas — see
	// worker.AutomationConsumer) never both dequeue the same row and
	// double-dispatch it.
	DequeueOldestPendingTrigger(ctx context.Context, agentID uuid.UUID) (*PendingTrigger, error)
	// DequeueOldestPendingTriggerForFolder is DequeueOldestPendingTrigger's
	// folder-scoped sibling: finds and removes the oldest PendingTrigger
	// whose own target folder overlaps environmentID/folderID (same
	// ancestor/descendant matching as CountRunningConversationsInFolder —
	// the returned trigger's folder need not equal folderID exactly),
	// regardless of which agent it belongs to, or (nil, nil) if none. Same
	// FOR UPDATE SKIP LOCKED requirement and rationale. Because a match
	// isn't necessarily an exact folderID match, a caller dequeuing "to see
	// what was waiting on folderID" must still re-verify the returned
	// trigger's OWN folder is actually free (see AdvanceFolderQueue) before
	// dispatching it — freeing folderID doesn't guarantee every folder that
	// merely overlaps it is also fully free of unrelated occupants.
	DequeueOldestPendingTriggerForFolder(ctx context.Context, environmentID uuid.UUID, folderID *uuid.UUID) (*PendingTrigger, error)
	// DeletePendingTriggerByConversationID removes conversationID's pending
	// trigger row, if it has one, reporting whether a row actually existed
	// to delete — called when a still-queued conversation is stopped before
	// ever being dispatched, so it can't be dequeued and published later
	// after being marked stopped. StopConversation uses the returned bool to
	// skip telling agent-runner to interrupt a conversation it never
	// actually dispatched. (false, nil) if no such row exists.
	DeletePendingTriggerByConversationID(ctx context.Context, conversationID uuid.UUID) (bool, error)
}

// ChatSessionRepository defines storage for agent chat sessions.
type ChatSessionRepository interface {
	ListChatSessions(ctx context.Context, agentID, memberID uuid.UUID) ([]*AgentChatSession, error)
	FindChatSessionByID(ctx context.Context, id uuid.UUID) (*AgentChatSession, error)
	CreateChatSession(ctx context.Context, s *AgentChatSession) error
	UpdateChatSession(ctx context.Context, s *AgentChatSession) error
	// ListGlobalChatSessions is ListChatSessions' sibling for global chat
	// sessions, keyed by actor_account_id instead of member_id.
	ListGlobalChatSessions(ctx context.Context, agentID, actorAccountID uuid.UUID) ([]*AgentChatSession, error)
}

// ListConversationsFilter carries optional filters for listing conversations.
type ListConversationsFilter struct {
	AgentIDs  []uuid.UUID
	ProjectID *uuid.UUID
	// GlobalOnly, when true, restricts the listing to global-chat
	// conversations (project_id IS NULL) — used by the "my global
	// conversations" endpoint. Mutually exclusive with ProjectID; callers
	// should set at most one.
	GlobalOnly bool
	// ActorAccountID, when set, restricts the listing to conversations with
	// this actor_account_id — used by ListGlobalConversations to scope the
	// "my global conversations" endpoint to the caller only, since global
	// chat has no project-team visibility to share it with.
	ActorAccountID *uuid.UUID
	// ViewerMemberID, when set, is the caller's project_members.id. It makes
	// the listing include owner-private conversations only when the caller is
	// that conversation's chat-session owner (audience is enforced in SQL so
	// the search subquery never touches a private conversation the caller
	// cannot read). project-shared conversations are always included. Only
	// meaningful together with ProjectID.
	ViewerMemberID *uuid.UUID
	TaskID         *uuid.UUID
	Statuses       []string
	TriggerTypes   []string
	// CreatedAfter/CreatedBefore bound created_at as [CreatedAfter,
	// CreatedBefore) — inclusive lower bound, exclusive upper bound. Both are
	// resolved to absolute instants by the handler (see
	// parseCreatedAfterBound/parseCreatedBeforeBound) before reaching here,
	// so the query can compare them directly against the TIMESTAMPTZ column
	// without any date-cast/timezone ambiguity.
	CreatedAfter  *time.Time
	CreatedBefore *time.Time
	// Search matches conversations that have at least one event whose
	// extracted text (see agent_conversation_event_search_text in migration
	// 000028) contains this text.
	Search *string
	// Interrupted, when true, restricts the listing to conversations whose
	// last turn was interrupted (interrupt_reason IS NOT NULL).
	Interrupted bool
	CursorAfter *string // opaque base64 cursor; when set, resumes after this conversation
}

// ConversationEventWindow selects one keyset-paginated page of a single
// conversation's events (always returned ascending by event_index). At most
// one of After/Before is set:
//   - Neither set: the newest Limit events — opens a conversation on its
//     tail without needing to know its length upfront.
//   - After set: events with event_index > After's, ascending — pages
//     forward, e.g. catching up to events realtime has reported.
//   - Before set: the Limit events immediately preceding Before's
//     event_index — pages backward into older history.
//
// After/Before carry opaque cursors produced by EncodeConversationEventCursor
// (mirroring ListConversationsFilter.CursorAfter above); the repository
// decodes them.
type ConversationEventWindow struct {
	After  *string
	Before *string
	Limit  int
}
