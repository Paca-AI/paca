package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	accountdom "github.com/Paca-AI/api/internal/domain/account"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/platform/jev"
	"github.com/Paca-AI/api/internal/platform/netguard"
	"github.com/Paca-AI/api/internal/platform/secret"
	agentsvc "github.com/Paca-AI/api/internal/service/agent"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// aiAgentHTTPTimeout bounds every call this handler makes into the
// agent-runner service (LLM model listing, ACP bridge status/disconnect) so
// a slow or wedged agent-runner instance can't hang the calling request
// indefinitely.
const aiAgentHTTPTimeout = 10 * time.Second

type agentActivityRecorder interface {
	RecordActivity(ctx context.Context, in taskdom.RecordActivityInput) error
}

// agentGlobalPermissionReader resolves an agent's own effective
// platform-level IAM actions (bootstrap's platformActionsReader).
type agentGlobalPermissionReader interface {
	ListAgentGlobalPermissions(ctx context.Context, agentID uuid.UUID) ([]iam.Action, error)
}

// agentProjectJevReader is the minimal project-service surface
// ResolveAutoAgent needs to build a per-project Jev client (see jev.
// ClientForProject) — there is no instance-wide Jev client, each project
// brings its own key. ResolveGlobalAutoAgent has no project to read from
// and always resolves without Jev (see resolveAutoAgent's doc comment).
type agentProjectJevReader interface {
	GetByID(ctx context.Context, id uuid.UUID) (*projectdom.Project, error)
}

// AgentHandler handles AI agent management endpoints.
type AgentHandler struct {
	svc                agentdom.Service
	aiAgentURL         string
	aiAgentInternalKey string
	publicURL          string
	httpClient         *http.Client
	activityRec        agentActivityRecorder
	activities         activityLister
	memberRepo         projectdom.MemberRepository
	globalPermReader   agentGlobalPermissionReader
	avatarSvc          attachmentdom.AvatarService
	taskChecker        attachmentdom.TaskOwnerChecker
	projectSvc         agentProjectJevReader
	encryptor          *secret.Encryptor
	// jevPrivateHosts is the operator's JEV_PRIVATE_HOSTS set — the hostnames
	// the Jev client may reach on a private network address. Nil keeps the
	// guard strict — see WithJevPrivateHosts.
	jevPrivateHosts *netguard.PrivateHosts
	listScoper      ListScoper
	identities      agentByIDReader
	agentGrants     agentGrantRevoker
}

// NewAgentHandler returns an AgentHandler wired to the agent service.
// publicURL is the externally reachable base URL (e.g. https://paca.example.com)
// used to build the local-bridge "run this command" snippet. aiAgentInternalKey
// authenticates calls into agent-runner's internal-only routes and must match
// agent-runner's own INTERNAL_API_KEY.
func NewAgentHandler(svc agentdom.Service, aiAgentURL, aiAgentInternalKey, publicURL string) *AgentHandler {
	return &AgentHandler{
		svc:                svc,
		aiAgentURL:         aiAgentURL,
		aiAgentInternalKey: aiAgentInternalKey,
		publicURL:          publicURL,
		httpClient:         &http.Client{Timeout: aiAgentHTTPTimeout},
	}
}

// agentByIDReader reads the agent an agent caller is.
type agentByIDReader interface {
	FindAgentByID(ctx context.Context, id uuid.UUID) (*agentdom.Agent, error)
}

// agentGrantRevoker ends the OAuth grants that act as an agent.
type agentGrantRevoker interface {
	RevokeAgentGrants(ctx context.Context, agentID uuid.UUID) error
}

// WithIdentityReader sets what GET /agents/me reads.
func (h *AgentHandler) WithIdentityReader(r agentByIDReader) *AgentHandler {
	h.identities = r
	return h
}

// WithAgentGrantRevoker sets what a new bridge token uses to also end the
// agent's OAuth sign-ins (only wired when OAuth is enabled).
func (h *AgentHandler) WithAgentGrantRevoker(r agentGrantRevoker) *AgentHandler {
	h.agentGrants = r
	return h
}

// GetMe handles GET /api/v1/agents/me: who the calling agent is.
func (h *AgentHandler) GetMe(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	if h.identities == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "agent reader not available"))
		return
	}
	a, err := h.identities.FindAgentByID(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	out := map[string]any{
		"id": a.ID, "name": a.Name, "handle": a.Handle,
		"agent_type": a.AgentType, "scope": a.AgentScope, "project_id": nil,
	}
	if a.ProjectID != uuid.Nil {
		out["project_id"] = a.ProjectID
	}
	presenter.OK(w, r, out)
}

// bridgeTicketTTL is how long a bridge ticket opens a connection for. The
// bridge asks for a new one each time it connects.
const bridgeTicketTTL = 60 * time.Second

// BridgeTicket handles POST /api/v1/agents/me/bridge-ticket: a signed-in
// agent gets a short-lived ticket that authenticates its bridge connection to
// agent-runner, in place of the long-lived bridge token. The ticket names the
// sign-in, so that agent-runner can drop the connection once it is revoked.
func (h *AgentHandler) BridgeTicket(w http.ResponseWriter, r *http.Request) {
	p, ok := middleware.PrincipalFrom(r)
	if !ok || p.Kind != accountdom.KindAgent || p.GrantID == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent sign-in required"))
		return
	}
	if h.aiAgentInternalKey == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "the agent runner is not configured"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	presenter.OK(w, r, map[string]any{
		"ticket":     mintBridgeTicket(h.aiAgentInternalKey, p.AccountID, p.GrantID, bridgeTicketTTL),
		"expires_in": int(bridgeTicketTTL.Seconds()),
	})
}

// revokeAgentGrants ends the agent's OAuth sign-ins along with a replaced
// bridge token, so that "new token" cuts off every computer running it.
func (h *AgentHandler) revokeAgentGrants(ctx context.Context, agentID uuid.UUID) error {
	if h.agentGrants == nil {
		return nil
	}
	return h.agentGrants.RevokeAgentGrants(ctx, agentID)
}

// WithListScoper limits agent listings to the agents the caller may read,
// inside the query (see scopedContext).
func (h *AgentHandler) WithListScoper(s ListScoper) *AgentHandler {
	h.listScoper = s
	return h
}

// WithActivityRecorder attaches an activity recorder so that an
// "agent.session.started" activity is recorded when a description-write is triggered.
func (h *AgentHandler) WithActivityRecorder(r agentActivityRecorder) *AgentHandler {
	h.activityRec = r
	return h
}

// WithActivityLister attaches the activity log reader behind the agent's
// activity tab.
func (h *AgentHandler) WithActivityLister(l activityLister) *AgentHandler {
	h.activities = l
	return h
}

// WithMemberRepo attaches the project member repository used to resolve the
// authenticated caller's project_members.id (see resolveMemberID).
func (h *AgentHandler) WithMemberRepo(repo projectdom.MemberRepository) *AgentHandler {
	h.memberRepo = repo
	return h
}

// WithGlobalPermissionReader attaches the store used by
// GetMyGlobalPermissions to resolve a calling global agent's own
// global-scope permissions.
func (h *AgentHandler) WithGlobalPermissionReader(reader agentGlobalPermissionReader) *AgentHandler {
	h.globalPermReader = reader
	return h
}

// WithAvatarService configures avatar URL resolution for AgentResponse.
func (h *AgentHandler) WithAvatarService(svc attachmentdom.AvatarService) *AgentHandler {
	h.avatarSvc = svc
	return h
}

// WithTaskChecker attaches the checker used by WriteTaskDescriptionWithAI to
// verify the target task belongs to the caller's authorized project (the
// agent service itself has no task-repository dependency to do this).
func (h *AgentHandler) WithTaskChecker(checker attachmentdom.TaskOwnerChecker) *AgentHandler {
	h.taskChecker = checker
	return h
}

// WithJevProjectService attaches the project reader + secret decryptor
// ResolveAutoAgent uses to build a per-project Jev client (Auto mode's
// agent-picking step). A project that hasn't configured Jev just means
// resolution always falls back to an arbitrary candidate — see
// resolveAutoAgent's doc comment.
func (h *AgentHandler) WithJevProjectService(svc agentProjectJevReader, encryptor *secret.Encryptor) *AgentHandler {
	h.projectSvc = svc
	h.encryptor = encryptor
	return h
}

// WithJevPrivateHosts lists the hostnames the Jev client may reach on a
// private network address (JEV_PRIVATE_HOSTS) — for an instance that hosts
// its own Jev-compatible gateway on an internal address. Nil (the default)
// keeps the guard strict: every private address stays unreachable.
func (h *AgentHandler) WithJevPrivateHosts(hosts *netguard.PrivateHosts) *AgentHandler {
	h.jevPrivateHosts = hosts
	return h
}

// toAgentResponse maps ag to an AgentResponse and, if an AvatarService is
// configured, resolves its avatar keys into presigned display URLs.
func (h *AgentHandler) toAgentResponse(ctx context.Context, ag *agentdom.Agent) dto.AgentResponse {
	resp := dto.AgentFromEntity(ag)
	if h.avatarSvc != nil {
		resp.AvatarURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ag.AvatarKey)
		resp.AvatarThumbURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ag.AvatarThumbKey)
	}
	return resp
}

// toGlobalAgentResponse is toAgentResponse plus the fields only the
// /admin/agents endpoints show.
func (h *AgentHandler) toGlobalAgentResponse(ctx context.Context, ag *agentdom.Agent) dto.AgentResponse {
	resp := h.toAgentResponse(ctx, ag)
	// Marshalling a UUID slice cannot fail; nil encodes as null.
	resp.AllowedProjectIDs, _ = json.Marshal(ag.AllowedProjectIDs)
	return resp
}

// toChattableAgentResponse is toAgentResponse for the reduced view any
// signed-in caller may read.
func (h *AgentHandler) toChattableAgentResponse(ctx context.Context, ag *agentdom.Agent) dto.ChattableAgentResponse {
	resp := dto.ChattableAgentFromEntity(ag)
	if h.avatarSvc != nil {
		resp.AvatarURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ag.AvatarKey)
		resp.AvatarThumbURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ag.AvatarThumbKey)
	}
	return resp
}

// --- Agents -----------------------------------------------------------------

// parseAgentListParams reads the query params shared by the agent list
// endpoints: search (every word must match the name, handle or description),
// ids (up to 100 agent ids — a batch lookup), page_size (1-100, default 30)
// and cursor.
func parseAgentListParams(r *http.Request) (filter agentdom.AgentFilter, cursor *string, pageSize int, err error) {
	q := r.URL.Query()
	filter.Search = strings.TrimSpace(q.Get("search"))
	if filter.IDs, err = parseIDsParam(r); err != nil {
		return filter, nil, 0, err
	}
	if v := q.Get("allowed_in_project"); v != "" {
		id, perr := uuid.Parse(v)
		if perr != nil {
			return filter, nil, 0, apierr.New(apierr.CodeBadRequest, "allowed_in_project must be a project id")
		}
		filter.AllowedInProject = &id
	}
	cursor = parseCursorParam(r)
	pageSize, err = parsePageSize(r, 30, 100)
	return filter, cursor, pageSize, err
}

// ListAgents handles GET /projects/:projectId/agents — one cursor-paginated
// page of the agents visible in the project, ordered by name (see
// parseAgentListParams for search/ids/page_size/cursor). An optional ?scope=
// query param ("project" or "global") narrows the result to just that
// AgentScope — e.g. the project Agents management page passes
// scope=project to hide invited global agents it can't manage from there;
// callers that want every agent the project can act through (the @mention
// picker, task assignment) omit it. See AgentRepository.ListAgents.
func (h *AgentHandler) ListAgents(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	scope := agentdom.AgentScope(r.URL.Query().Get("scope"))
	if scope != "" && scope != agentdom.AgentScopeProject && scope != agentdom.AgentScopeGlobal {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid scope"))
		return
	}
	ctx, err := scopedContext(r, h.listScoper, iam.ActionAgentsRead, projectID, "agent")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	filter, cursor, pageSize, err := parseAgentListParams(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	filter.Scope = scope
	agents, hasMore, err := h.svc.ListAgents(ctx, projectID, filter, cursor, pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentResponse, 0, len(agents))
	for _, a := range agents {
		resp = append(resp, h.toAgentResponse(r.Context(), a))
	}
	var nextCursor *string
	if hasMore && len(agents) > 0 {
		c := agentdom.EncodeAgentCursor(agents[len(agents)-1])
		nextCursor = &c
	}
	presenter.OK(w, r, map[string]any{"items": resp, "page_size": pageSize, "next_cursor": nextCursor})
}

// GetAgent handles GET /projects/:projectId/agents/:agentId.
func (h *AgentHandler) GetAgent(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	a, err := h.svc.GetAgent(r.Context(), projectID, agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toAgentResponse(r.Context(), a))
}

// CreateAgent handles POST /projects/:projectId/agents.
func (h *AgentHandler) CreateAgent(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.CreateAgentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentType := req.AgentType
	if agentType == "" {
		agentType = agentdom.AgentTypeLLM
	}
	switch {
	case req.Name == "":
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "name is required"))
		return
	case req.Handle == "":
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "handle is required"))
		return
	case len(req.RoleIDs) == 0:
		presenter.Error(w, r, apierr.New(apierr.CodeRoleRequired, "role_ids is required"))
		return
	}
	switch agentType {
	case agentdom.AgentTypeLLM:
		// llm_base_url is intentionally not required here: the agents table
		// column defaults to '' (see migration 000022's note on this), and
		// several LLM providers resolve a default base URL on their own —
		// requiring it at the API layer would reject otherwise-valid
		// requests that rely on that default.
		switch {
		case req.LLMProvider == "":
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "llm_provider is required"))
			return
		case req.LLMModel == "":
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "llm_model is required"))
			return
		case req.LLMAPIKey == "":
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "llm_api_key is required"))
			return
		}
	case agentdom.AgentTypeACP:
		if req.ACPProvider == "" {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "acp_provider is required"))
			return
		}
	case agentdom.AgentTypeProviderCLI:
		switch {
		case req.CLIProvider == "":
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "cli_provider is required"))
			return
		case req.DefaultEnvironmentID == nil || *req.DefaultEnvironmentID == uuid.Nil:
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "default_environment_id is required for provider_cli agents"))
			return
		}
	default:
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "agent_type must be one of: llm, acp, provider_cli"))
		return
	}
	callerID, _ := middleware.ActorIDFromContext(r.Context())

	a, err := h.svc.CreateAgent(r.Context(), projectID, agentdom.CreateAgentInput{
		Name:                 req.Name,
		Handle:               req.Handle,
		Description:          req.Description,
		AgentType:            agentType,
		LLMProvider:          req.LLMProvider,
		LLMModel:             req.LLMModel,
		LLMAPIKey:            req.LLMAPIKey,
		LLMBaseURL:           req.LLMBaseURL,
		ACPProvider:          req.ACPProvider,
		ACPCommand:           req.ACPCommand,
		ACPModel:             req.ACPModel,
		ACPEffort:            req.ACPEffort,
		ACPAutoApprove:       req.ACPAutoApprove,
		CLIProvider:          req.CLIProvider,
		CLIModel:             req.CLIModel,
		CLIAuthMode:          req.CLIAuthMode,
		CLIAPIKey:            req.CLIAPIKey,
		SystemPrompt:         req.SystemPrompt,
		MaxIterations:        req.MaxIterations,
		TimeoutMinutes:       req.TimeoutMinutes,
		ParallelismLimit:     req.ParallelismLimit,
		GitCommitterName:     req.GitCommitterName,
		GitCommitterEmail:    req.GitCommitterEmail,
		DockerEnabled:        req.DockerEnabled,
		DefaultEnvironmentID: req.DefaultEnvironmentID,
		DefaultFolderID:      req.DefaultFolderID,
		RoleIDs:              req.RoleIDs,
		CreatedBy:            &callerID,

		AssignedCommentTrigger:       req.AssignedCommentTrigger,
		AssignedCommentWindowMinutes: dto.AssignedCommentWindowOrDefault(req.AssignedCommentWindowMinutes),

		TriggerTaskAssigned:      req.TriggerTaskAssigned,
		TriggerCommentMention:    req.TriggerCommentMention,
		TriggerDescriptionWrite:  req.TriggerDescriptionWrite,
		TriggerAutomationMessage: req.TriggerAutomationMessage,
		TriggerChatMessage:       req.TriggerChatMessage,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, h.toAgentResponse(r.Context(), a))
}

// UpdateAgent handles PATCH /projects/:projectId/agents/:agentId.
func (h *AgentHandler) UpdateAgent(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateAgentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	a, err := h.svc.UpdateAgent(r.Context(), projectID, agentID, agentdom.UpdateAgentInput{
		Name:                 req.Name,
		Handle:               req.Handle,
		Description:          req.Description,
		LLMProvider:          req.LLMProvider,
		LLMModel:             req.LLMModel,
		LLMAPIKey:            req.LLMAPIKey,
		LLMBaseURL:           req.LLMBaseURL,
		ACPProvider:          req.ACPProvider,
		ACPCommand:           req.ACPCommand,
		ACPModel:             req.ACPModel,
		ACPEffort:            req.ACPEffort,
		ACPAutoApprove:       req.ACPAutoApprove,
		CLIProvider:          req.CLIProvider,
		CLIModel:             req.CLIModel,
		CLIAuthMode:          req.CLIAuthMode,
		CLIAPIKey:            req.CLIAPIKey,
		SystemPrompt:         req.SystemPrompt,
		MaxIterations:        req.MaxIterations,
		TimeoutMinutes:       req.TimeoutMinutes,
		ParallelismLimit:     req.ParallelismLimit,
		GitCommitterName:     req.GitCommitterName,
		GitCommitterEmail:    req.GitCommitterEmail,
		DockerEnabled:        req.DockerEnabled,
		DefaultEnvironmentID: req.DefaultEnvironmentID,
		DefaultFolderID:      req.DefaultFolderID,

		AssignedCommentTrigger:       req.AssignedCommentTrigger,
		AssignedCommentWindowMinutes: req.AssignedCommentWindowMinutes,

		TriggerTaskAssigned:      req.TriggerTaskAssigned,
		TriggerCommentMention:    req.TriggerCommentMention,
		TriggerDescriptionWrite:  req.TriggerDescriptionWrite,
		TriggerAutomationMessage: req.TriggerAutomationMessage,
		TriggerChatMessage:       req.TriggerChatMessage,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toAgentResponse(r.Context(), a))
}

// DeleteAgent handles DELETE /projects/:projectId/agents/:agentId.
func (h *AgentHandler) DeleteAgent(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteAgent(r.Context(), projectID, agentID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "agent deleted"})
}

// --- Global Agents (admin) ---------------------------------------------------

// ListGlobalAgents handles GET /admin/agents — one cursor-paginated page of
// the global agents with their full configuration, ordered by name (see
// parseAgentListParams for search/ids/page_size/cursor).
func (h *AgentHandler) ListGlobalAgents(w http.ResponseWriter, r *http.Request) {
	listGlobalAgentPage(h, w, r, h.toGlobalAgentResponse)
}

// ListChattableAgents handles GET /agents — the same page of global agents as
// ListGlobalAgents, open to any signed-in caller and therefore limited to
// what is needed to pick one (see dto.ChattableAgentResponse). By default it
// lists every global agent, because the project "add member" dialog uses it too.
// chattable=true narrows it, inside the query, to the agents the caller may
// chat with (conversations:write): none for a caller without the permission.
func (h *AgentHandler) ListChattableAgents(w http.ResponseWriter, r *http.Request) {
	if raw := strings.TrimSpace(r.URL.Query().Get("chattable")); raw != "" {
		chattable, err := strconv.ParseBool(raw)
		if err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid chattable: "+raw))
			return
		}
		if chattable {
			ctx, err := platformScopedContext(r, h.listScoper, iam.ActionConversationsWrite, "agent")
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			r = r.WithContext(ctx)
		}
	}
	listGlobalAgentPage(h, w, r, h.toChattableAgentResponse)
}

// listGlobalAgentPage writes one page of the global agents, each rendered by
// toItem. The caller's choice of toItem decides how much of an agent leaves
// the server.
func listGlobalAgentPage[T any](h *AgentHandler, w http.ResponseWriter, r *http.Request, toItem func(context.Context, *agentdom.Agent) T) {
	filter, cursor, pageSize, err := parseAgentListParams(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agents, hasMore, err := h.svc.ListGlobalAgents(r.Context(), filter, cursor, pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]T, 0, len(agents))
	for _, a := range agents {
		resp = append(resp, toItem(r.Context(), a))
	}
	var nextCursor *string
	if hasMore && len(agents) > 0 {
		c := agentdom.EncodeAgentCursor(agents[len(agents)-1])
		nextCursor = &c
	}
	presenter.OK(w, r, map[string]any{"items": resp, "page_size": pageSize, "next_cursor": nextCursor})
}

// GetGlobalAgent handles GET /admin/agents/:agentId.
func (h *AgentHandler) GetGlobalAgent(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	a, err := h.svc.GetGlobalAgent(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toGlobalAgentResponse(r.Context(), a))
}

// CreateGlobalAgent handles POST /admin/agents.
func (h *AgentHandler) CreateGlobalAgent(w http.ResponseWriter, r *http.Request) {
	var req dto.CreateGlobalAgentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentType := req.AgentType
	if agentType == "" {
		agentType = agentdom.AgentTypeLLM
	}
	switch {
	case req.Name == "":
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "name is required"))
		return
	case req.Handle == "":
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "handle is required"))
		return
	}
	switch agentType {
	case agentdom.AgentTypeLLM:
		switch {
		case req.LLMProvider == "":
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "llm_provider is required"))
			return
		case req.LLMModel == "":
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "llm_model is required"))
			return
		case req.LLMAPIKey == "":
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "llm_api_key is required"))
			return
		}
	case agentdom.AgentTypeACP:
		if req.ACPProvider == "" {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "acp_provider is required"))
			return
		}
	default:
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "agent_type must be one of: llm, acp"))
		return
	}

	callerID, _ := middleware.ActorIDFromContext(r.Context())

	a, err := h.svc.CreateGlobalAgent(r.Context(), agentdom.CreateGlobalAgentInput{
		Name:              req.Name,
		Handle:            req.Handle,
		Description:       req.Description,
		AgentType:         agentType,
		LLMProvider:       req.LLMProvider,
		LLMModel:          req.LLMModel,
		LLMAPIKey:         req.LLMAPIKey,
		LLMBaseURL:        req.LLMBaseURL,
		ACPProvider:       req.ACPProvider,
		ACPCommand:        req.ACPCommand,
		ACPModel:          req.ACPModel,
		ACPEffort:         req.ACPEffort,
		ACPAutoApprove:    req.ACPAutoApprove,
		SystemPrompt:      req.SystemPrompt,
		MaxIterations:     req.MaxIterations,
		TimeoutMinutes:    req.TimeoutMinutes,
		ParallelismLimit:  req.ParallelismLimit,
		GitCommitterName:  req.GitCommitterName,
		GitCommitterEmail: req.GitCommitterEmail,
		DockerEnabled:     req.DockerEnabled,
		CreatedBy:         &callerID,
		AllowedProjectIDs: req.AllowedProjectIDs,

		AssignedCommentTrigger:       req.AssignedCommentTrigger,
		AssignedCommentWindowMinutes: dto.AssignedCommentWindowOrDefault(req.AssignedCommentWindowMinutes),

		TriggerTaskAssigned:      req.TriggerTaskAssigned,
		TriggerCommentMention:    req.TriggerCommentMention,
		TriggerDescriptionWrite:  req.TriggerDescriptionWrite,
		TriggerAutomationMessage: req.TriggerAutomationMessage,
		TriggerChatMessage:       req.TriggerChatMessage,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, h.toGlobalAgentResponse(r.Context(), a))
}

// UpdateGlobalAgent handles PATCH /admin/agents/:agentId.
func (h *AgentHandler) UpdateGlobalAgent(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateAgentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	allowlist, err := req.ProjectAllowlist()
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "allowed_project_ids must be null or a list of project ids"))
		return
	}
	a, err := h.svc.UpdateGlobalAgent(r.Context(), agentID, agentdom.UpdateAgentInput{
		AllowedProjectIDs: allowlist,
		Name:              req.Name,
		Handle:            req.Handle,
		Description:       req.Description,
		LLMProvider:       req.LLMProvider,
		LLMModel:          req.LLMModel,
		LLMAPIKey:         req.LLMAPIKey,
		LLMBaseURL:        req.LLMBaseURL,
		ACPProvider:       req.ACPProvider,
		ACPCommand:        req.ACPCommand,
		ACPModel:          req.ACPModel,
		ACPEffort:         req.ACPEffort,
		ACPAutoApprove:    req.ACPAutoApprove,
		SystemPrompt:      req.SystemPrompt,
		MaxIterations:     req.MaxIterations,
		TimeoutMinutes:    req.TimeoutMinutes,
		ParallelismLimit:  req.ParallelismLimit,
		GitCommitterName:  req.GitCommitterName,
		GitCommitterEmail: req.GitCommitterEmail,
		DockerEnabled:     req.DockerEnabled,

		AssignedCommentTrigger:       req.AssignedCommentTrigger,
		AssignedCommentWindowMinutes: req.AssignedCommentWindowMinutes,

		TriggerTaskAssigned:      req.TriggerTaskAssigned,
		TriggerCommentMention:    req.TriggerCommentMention,
		TriggerDescriptionWrite:  req.TriggerDescriptionWrite,
		TriggerAutomationMessage: req.TriggerAutomationMessage,
		TriggerChatMessage:       req.TriggerChatMessage,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toGlobalAgentResponse(r.Context(), a))
}

// DeleteGlobalAgent handles DELETE /admin/agents/:agentId.
func (h *AgentHandler) DeleteGlobalAgent(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteGlobalAgent(r.Context(), agentID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "agent deleted"})
}

// GetMyGlobalPermissions handles GET /agents/me/global-permissions.
// Agent-authenticated only (the agent's own API key) — returns
// {"actions": [...]}: the calling agent's own effective platform-level IAM
// actions (never the bot user's behind its key). The MCP server calls this
// for a global-scope conversation.
func (h *AgentHandler) GetMyGlobalPermissions(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	if h.globalPermReader == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "permission reader not available"))
		return
	}
	perms, err := h.globalPermReader.ListAgentGlobalPermissions(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	out := make([]string, 0, len(perms))
	for _, p := range perms {
		out = append(out, string(p))
	}
	presenter.OK(w, r, map[string]any{"actions": out})
}

// GetMyInvitedProjects handles GET /agents/me/projects. Agent-authenticated
// only — returns the IDs of every project the calling global
// agent currently has an active membership in. Used by the MCP server to
// discover which projects to probe for per-project permissions when running
// in unpinned (global chat) mode.
func (h *AgentHandler) GetMyInvitedProjects(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	projectIDs, err := h.svc.ListInvitedProjectIDs(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"project_ids": projectIDs})
}

// --- MCP Servers ------------------------------------------------------------

// parseAgentForProject parses projectId and agentId, verifies the agent belongs
// to the project, and returns both IDs. Handlers that operate on agent sub-resources
// (MCP servers, skills) must call this instead of parsing agentId alone.
func (h *AgentHandler) parseAgentForProject(r *http.Request) (projectID, agentID uuid.UUID, err error) {
	projectID, err = parseProjectID(r)
	if err != nil {
		return
	}
	agentID, err = parseParamUUID(r, "agentId")
	if err != nil {
		return
	}
	// Verify the agent belongs to the project (prevents cross-project access).
	if _, err = h.svc.GetAgent(r.Context(), projectID, agentID); err != nil {
		return
	}
	return
}

// parseGlobalAgent parses agentId and verifies it identifies a global-scope
// agent. Sibling of parseAgentForProject for the admin-mounted sub-resource
// routes (MCP servers, skills, env vars) on a global agent.
func (h *AgentHandler) parseGlobalAgent(r *http.Request) (agentID uuid.UUID, err error) {
	agentID, err = parseParamUUID(r, "agentId")
	if err != nil {
		return uuid.Nil, err
	}
	if _, err = h.svc.GetGlobalAgent(r.Context(), agentID); err != nil {
		return uuid.Nil, err
	}
	return agentID, nil
}

// ListMCPServers handles GET /projects/:projectId/agents/:agentId/mcp-servers.
func (h *AgentHandler) ListMCPServers(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	servers, err := h.svc.ListMCPServers(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentMCPServerResponse, 0, len(servers))
	for _, s := range servers {
		resp = append(resp, dto.MCPServerFromEntity(s))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// AddMCPServer handles POST /projects/:projectId/agents/:agentId/mcp-servers.
func (h *AgentHandler) AddMCPServer(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.AddMCPServerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.ServerName == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "server_name is required"))
		return
	}
	switch req.Transport {
	case "stdio", "sse", "http":
	default:
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "transport must be one of: stdio, sse, http"))
		return
	}
	srv, err := h.svc.AddMCPServer(r.Context(), agentID, agentdom.AddMCPServerInput{
		ServerName: req.ServerName,
		Transport:  req.Transport,
		Command:    req.Command,
		Args:       req.Args,
		URL:        req.URL,
		Env:        req.Env,
		Headers:    req.Headers,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.MCPServerFromEntity(srv))
}

// UpdateMCPServer handles PATCH /projects/:projectId/agents/:agentId/mcp-servers/:serverId.
func (h *AgentHandler) UpdateMCPServer(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	serverID, err := parseParamUUID(r, "serverId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateMCPServerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	srv, err := h.svc.UpdateMCPServer(r.Context(), agentID, serverID, agentdom.UpdateMCPServerInput{
		Command:   req.Command,
		Args:      req.Args,
		URL:       req.URL,
		Env:       req.Env,
		Headers:   req.Headers,
		IsEnabled: req.IsEnabled,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MCPServerFromEntity(srv))
}

// DeleteMCPServer handles DELETE /projects/:projectId/agents/:agentId/mcp-servers/:serverId.
func (h *AgentHandler) DeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	serverID, err := parseParamUUID(r, "serverId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteMCPServer(r.Context(), agentID, serverID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "mcp server deleted"})
}

// --- Global Agent MCP Servers (admin) ----------------------------------------

// ListGlobalAgentMCPServers handles GET /admin/agents/:agentId/mcp-servers.
func (h *AgentHandler) ListGlobalAgentMCPServers(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	servers, err := h.svc.ListMCPServers(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentMCPServerResponse, 0, len(servers))
	for _, s := range servers {
		resp = append(resp, dto.MCPServerFromEntity(s))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// AddGlobalAgentMCPServer handles POST /admin/agents/:agentId/mcp-servers.
func (h *AgentHandler) AddGlobalAgentMCPServer(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.AddMCPServerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.ServerName == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "server_name is required"))
		return
	}
	switch req.Transport {
	case "stdio", "sse", "http":
	default:
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "transport must be one of: stdio, sse, http"))
		return
	}
	srv, err := h.svc.AddMCPServer(r.Context(), agentID, agentdom.AddMCPServerInput{
		ServerName: req.ServerName,
		Transport:  req.Transport,
		Command:    req.Command,
		Args:       req.Args,
		URL:        req.URL,
		Env:        req.Env,
		Headers:    req.Headers,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.MCPServerFromEntity(srv))
}

// UpdateGlobalAgentMCPServer handles PATCH /admin/agents/:agentId/mcp-servers/:serverId.
func (h *AgentHandler) UpdateGlobalAgentMCPServer(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	serverID, err := parseParamUUID(r, "serverId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateMCPServerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	srv, err := h.svc.UpdateMCPServer(r.Context(), agentID, serverID, agentdom.UpdateMCPServerInput{
		Command:   req.Command,
		Args:      req.Args,
		URL:       req.URL,
		Env:       req.Env,
		Headers:   req.Headers,
		IsEnabled: req.IsEnabled,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MCPServerFromEntity(srv))
}

// DeleteGlobalAgentMCPServer handles DELETE /admin/agents/:agentId/mcp-servers/:serverId.
func (h *AgentHandler) DeleteGlobalAgentMCPServer(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	serverID, err := parseParamUUID(r, "serverId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteMCPServer(r.Context(), agentID, serverID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "mcp server deleted"})
}

// --- Skills -----------------------------------------------------------------

// ListSkills handles GET /projects/:projectId/agents/:agentId/skills.
func (h *AgentHandler) ListSkills(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	skills, err := h.svc.ListSkills(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentSkillResponse, 0, len(skills))
	for _, s := range skills {
		resp = append(resp, dto.SkillFromEntity(s))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// AddSkill handles POST /projects/:projectId/agents/:agentId/skills.
func (h *AgentHandler) AddSkill(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.AddSkillRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.SkillName == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "skill_name is required"))
		return
	}
	switch req.SkillSource {
	case "inline", "marketplace", "github_url":
	default:
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "skill_source must be one of: inline, marketplace, github_url"))
		return
	}
	skill, err := h.svc.AddSkill(r.Context(), agentID, agentdom.AddSkillInput{
		SkillName:    req.SkillName,
		SkillSource:  req.SkillSource,
		SkillContent: req.SkillContent,
		SourceURL:    req.SourceURL,
		Triggers:     req.Triggers,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.SkillFromEntity(skill))
}

// UpdateSkill handles PATCH /projects/:projectId/agents/:agentId/skills/:skillId.
func (h *AgentHandler) UpdateSkill(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	skillID, err := parseParamUUID(r, "skillId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateSkillRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	skill, err := h.svc.UpdateSkill(r.Context(), agentID, skillID, agentdom.UpdateSkillInput{
		SkillContent: req.SkillContent,
		Triggers:     req.Triggers,
		IsEnabled:    req.IsEnabled,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SkillFromEntity(skill))
}

// DeleteSkill handles DELETE /projects/:projectId/agents/:agentId/skills/:skillId.
func (h *AgentHandler) DeleteSkill(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	skillID, err := parseParamUUID(r, "skillId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteSkill(r.Context(), agentID, skillID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "skill deleted"})
}

// --- Global Agent Skills (admin) ---------------------------------------------

// ListGlobalAgentSkills handles GET /admin/agents/:agentId/skills.
func (h *AgentHandler) ListGlobalAgentSkills(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	skills, err := h.svc.ListSkills(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentSkillResponse, 0, len(skills))
	for _, s := range skills {
		resp = append(resp, dto.SkillFromEntity(s))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// AddGlobalAgentSkill handles POST /admin/agents/:agentId/skills.
func (h *AgentHandler) AddGlobalAgentSkill(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.AddSkillRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.SkillName == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "skill_name is required"))
		return
	}
	switch req.SkillSource {
	case "inline", "marketplace", "github_url":
	default:
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "skill_source must be one of: inline, marketplace, github_url"))
		return
	}
	skill, err := h.svc.AddSkill(r.Context(), agentID, agentdom.AddSkillInput{
		SkillName:    req.SkillName,
		SkillSource:  req.SkillSource,
		SkillContent: req.SkillContent,
		SourceURL:    req.SourceURL,
		Triggers:     req.Triggers,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.SkillFromEntity(skill))
}

// UpdateGlobalAgentSkill handles PATCH /admin/agents/:agentId/skills/:skillId.
func (h *AgentHandler) UpdateGlobalAgentSkill(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	skillID, err := parseParamUUID(r, "skillId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateSkillRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	skill, err := h.svc.UpdateSkill(r.Context(), agentID, skillID, agentdom.UpdateSkillInput{
		SkillContent: req.SkillContent,
		Triggers:     req.Triggers,
		IsEnabled:    req.IsEnabled,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SkillFromEntity(skill))
}

// DeleteGlobalAgentSkill handles DELETE /admin/agents/:agentId/skills/:skillId.
func (h *AgentHandler) DeleteGlobalAgentSkill(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	skillID, err := parseParamUUID(r, "skillId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteSkill(r.Context(), agentID, skillID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "skill deleted"})
}

// --- Environment Variables ---------------------------------------------------

// ListEnvVars handles GET /projects/:projectId/agents/:agentId/env-vars.
func (h *AgentHandler) ListEnvVars(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	envVars, err := h.svc.ListEnvVars(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentEnvVarResponse, 0, len(envVars))
	for _, v := range envVars {
		resp = append(resp, dto.EnvVarFromEntity(v))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// AddEnvVar handles POST /projects/:projectId/agents/:agentId/env-vars.
func (h *AgentHandler) AddEnvVar(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.AddEnvVarRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.Key == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "key is required"))
		return
	}
	if req.Value == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "value is required"))
		return
	}
	envVar, err := h.svc.AddEnvVar(r.Context(), agentID, agentdom.AddEnvVarInput{
		Key:   req.Key,
		Value: req.Value,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.EnvVarFromEntity(envVar))
}

// UpdateEnvVar handles PATCH /projects/:projectId/agents/:agentId/env-vars/:envVarId.
func (h *AgentHandler) UpdateEnvVar(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	envVarID, err := parseParamUUID(r, "envVarId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateEnvVarRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.Value == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "value is required"))
		return
	}
	envVar, err := h.svc.UpdateEnvVar(r.Context(), agentID, envVarID, agentdom.UpdateEnvVarInput{
		Value: req.Value,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.EnvVarFromEntity(envVar))
}

// DeleteEnvVar handles DELETE /projects/:projectId/agents/:agentId/env-vars/:envVarId.
func (h *AgentHandler) DeleteEnvVar(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	envVarID, err := parseParamUUID(r, "envVarId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteEnvVar(r.Context(), agentID, envVarID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "environment variable deleted"})
}

// --- Hooks ------------------------------------------------------------------

func validateAddHookRequest(req dto.AddHookRequest) error {
	event := strings.TrimSpace(req.Event)
	timeout := agentdom.DefaultHookTimeoutSeconds
	if req.TimeoutSeconds != nil {
		timeout = *req.TimeoutSeconds
	}
	blocking := event == agentdom.HookEventToolCallBefore
	if req.Blocking != nil {
		blocking = *req.Blocking
	}
	onError := strings.TrimSpace(req.OnError)
	if onError == "" {
		onError = agentdom.HookOnErrorOpen
	}
	position := 0
	if req.Position != nil {
		position = *req.Position
	}
	return agentdom.ValidateHook(&agentdom.AgentHook{
		Event:          event,
		Command:        req.Command,
		TimeoutSeconds: timeout,
		Blocking:       blocking,
		OnError:        onError,
		Position:       position,
	})
}

// ListHooks handles GET /projects/:projectId/agents/:agentId/hooks.
func (h *AgentHandler) ListHooks(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	hooks, err := h.svc.ListHooks(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentHookResponse, 0, len(hooks))
	for _, hook := range hooks {
		resp = append(resp, dto.HookFromEntity(hook))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// AddHook handles POST /projects/:projectId/agents/:agentId/hooks.
func (h *AgentHandler) AddHook(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.AddHookRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := validateAddHookRequest(req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	hook, err := h.svc.AddHook(r.Context(), agentID, agentdom.AddHookInput{
		Event:          req.Event,
		Matcher:        req.Matcher,
		Command:        req.Command,
		TimeoutSeconds: req.TimeoutSeconds,
		Blocking:       req.Blocking,
		OnError:        req.OnError,
		Enabled:        req.Enabled,
		Position:       req.Position,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.HookFromEntity(hook))
}

// UpdateHook handles PATCH /projects/:projectId/agents/:agentId/hooks/:hookId.
func (h *AgentHandler) UpdateHook(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	hookID, err := parseParamUUID(r, "hookId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateHookRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	hook, err := h.svc.UpdateHook(r.Context(), agentID, hookID, agentdom.UpdateHookInput{
		Event:          req.Event,
		Matcher:        req.Matcher,
		Command:        req.Command,
		TimeoutSeconds: req.TimeoutSeconds,
		Blocking:       req.Blocking,
		OnError:        req.OnError,
		Enabled:        req.Enabled,
		Position:       req.Position,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.HookFromEntity(hook))
}

// DeleteHook handles DELETE /projects/:projectId/agents/:agentId/hooks/:hookId.
func (h *AgentHandler) DeleteHook(w http.ResponseWriter, r *http.Request) {
	_, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	hookID, err := parseParamUUID(r, "hookId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteHook(r.Context(), agentID, hookID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "hook deleted"})
}

// --- Global Agent Environment Variables (admin) ------------------------------

// ListGlobalAgentEnvVars handles GET /admin/agents/:agentId/env-vars.
func (h *AgentHandler) ListGlobalAgentEnvVars(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	envVars, err := h.svc.ListEnvVars(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentEnvVarResponse, 0, len(envVars))
	for _, v := range envVars {
		resp = append(resp, dto.EnvVarFromEntity(v))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// AddGlobalAgentEnvVar handles POST /admin/agents/:agentId/env-vars.
func (h *AgentHandler) AddGlobalAgentEnvVar(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.AddEnvVarRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.Key == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "key is required"))
		return
	}
	if req.Value == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "value is required"))
		return
	}
	envVar, err := h.svc.AddEnvVar(r.Context(), agentID, agentdom.AddEnvVarInput{
		Key:   req.Key,
		Value: req.Value,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.EnvVarFromEntity(envVar))
}

// UpdateGlobalAgentEnvVar handles PATCH /admin/agents/:agentId/env-vars/:envVarId.
func (h *AgentHandler) UpdateGlobalAgentEnvVar(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	envVarID, err := parseParamUUID(r, "envVarId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateEnvVarRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.Value == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "value is required"))
		return
	}
	envVar, err := h.svc.UpdateEnvVar(r.Context(), agentID, envVarID, agentdom.UpdateEnvVarInput{
		Value: req.Value,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.EnvVarFromEntity(envVar))
}

// DeleteGlobalAgentEnvVar handles DELETE /admin/agents/:agentId/env-vars/:envVarId.
func (h *AgentHandler) DeleteGlobalAgentEnvVar(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	envVarID, err := parseParamUUID(r, "envVarId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteEnvVar(r.Context(), agentID, envVarID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "environment variable deleted"})
}

// --- Global Agent Hooks (admin) ----------------------------------------------

// ListGlobalAgentHooks handles GET /admin/agents/:agentId/hooks.
func (h *AgentHandler) ListGlobalAgentHooks(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	hooks, err := h.svc.ListHooks(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentHookResponse, 0, len(hooks))
	for _, hook := range hooks {
		resp = append(resp, dto.HookFromEntity(hook))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// AddGlobalAgentHook handles POST /admin/agents/:agentId/hooks.
func (h *AgentHandler) AddGlobalAgentHook(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.AddHookRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := validateAddHookRequest(req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	hook, err := h.svc.AddHook(r.Context(), agentID, agentdom.AddHookInput{
		Event:          req.Event,
		Matcher:        req.Matcher,
		Command:        req.Command,
		TimeoutSeconds: req.TimeoutSeconds,
		Blocking:       req.Blocking,
		OnError:        req.OnError,
		Enabled:        req.Enabled,
		Position:       req.Position,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.HookFromEntity(hook))
}

// UpdateGlobalAgentHook handles PATCH /admin/agents/:agentId/hooks/:hookId.
func (h *AgentHandler) UpdateGlobalAgentHook(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	hookID, err := parseParamUUID(r, "hookId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateHookRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	hook, err := h.svc.UpdateHook(r.Context(), agentID, hookID, agentdom.UpdateHookInput{
		Event:          req.Event,
		Matcher:        req.Matcher,
		Command:        req.Command,
		TimeoutSeconds: req.TimeoutSeconds,
		Blocking:       req.Blocking,
		OnError:        req.OnError,
		Enabled:        req.Enabled,
		Position:       req.Position,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.HookFromEntity(hook))
}

// DeleteGlobalAgentHook handles DELETE /admin/agents/:agentId/hooks/:hookId.
func (h *AgentHandler) DeleteGlobalAgentHook(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.parseGlobalAgent(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	hookID, err := parseParamUUID(r, "hookId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteHook(r.Context(), agentID, hookID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "hook deleted"})
}

// --- Chat Sessions ----------------------------------------------------------

// ListChatSessions handles GET /projects/:projectId/agents/:agentId/chat-sessions.
func (h *AgentHandler) ListChatSessions(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	memberID, err := callerMemberID(r, h.memberRepo, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	sessions, err := h.svc.ListChatSessions(r.Context(), projectID, agentID, memberID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentChatSessionResponse, 0, len(sessions))
	for _, s := range sessions {
		resp = append(resp, dto.ChatSessionFromEntity(s))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// StartChatSession handles POST /projects/:projectId/agents/:agentId/chat-sessions.
func (h *AgentHandler) StartChatSession(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.StartChatSessionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.Message == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "message is required"))
		return
	}
	if err := agentdom.ValidateContextItems(req.ContextItems); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}
	memberID, err := callerMemberID(r, h.memberRepo, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	session, conv, err := h.svc.StartChatSession(r.Context(), projectID, agentID, memberID, req.Message, req.EnvironmentID, req.FolderID, req.ContextItems, req.OnBusy)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// A switched-off chat_message trigger makes the service no-op: no session,
	// no conversation, and no error.
	presenter.Created(w, r, chatSessionResponse(session, conv))
}

// ResolveAutoAgent handles POST /projects/:projectId/agents/resolve-auto —
// Auto mode's first step: given the user's opening message, pick which of
// the project's agents the frontend should then call StartChatSession with.
func (h *AgentHandler) ResolveAutoAgent(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.ResolveAutoAgentRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "message is required"))
		return
	}

	scopeCtx, err := scopedContext(r, h.listScoper, iam.ActionConversationsWrite, projectID, "agent")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agents, err := h.svc.ListAllAgents(scopeCtx, projectID, "")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if len(agents) == 0 {
		presenter.Error(w, r, apierr.New(apierr.CodeAgentNotFound, "no agents available to choose from"))
		return
	}

	agentID, confidence := resolveAutoAgent(r.Context(), h.jevClientForProject(r.Context(), projectID), agents, req.Message)
	if agentID == uuid.Nil {
		presenter.Error(w, r, apierr.New(apierr.CodeAgentNotFound, "no agents available to choose from"))
		return
	}
	presenter.OK(w, r, dto.ResolveAutoAgentResponse{AgentID: agentID, Confidence: confidence})
}

// jevClientForProject builds a Jev client from projectID's own stored
// credentials, or nil if the project hasn't configured Jev, can't be read,
// or this handler has no project service configured (see
// WithJevProjectService). Every caller treats a nil/unconfigured result as
// "resolve without Jev" — never an error.
func (h *AgentHandler) jevClientForProject(ctx context.Context, projectID uuid.UUID) *jev.Client {
	if h.projectSvc == nil {
		return nil
	}
	project, err := h.projectSvc.GetByID(ctx, projectID)
	if err != nil {
		return nil
	}
	return jev.ClientForProject(project.JevAPIKeySecret, project.JevBaseURL, project.JevModel, h.encryptor, h.jevPrivateHosts)
}

// resolveAutoAgent picks one of candidates via Jev's choice primitive,
// based on message, and always returns a real agent ID — never an error the
// caller must handle. Unlike the confidence-gated Jev features elsewhere in
// this codebase (task auto-fill, automation condition nodes), there is no
// "leave it blank" option here: a new chat needs an agent to start with
// regardless. So confidence is only ever informational (returned for the
// frontend to display, e.g. "auto-picked, not very confident"), never a
// gate — starting a conversation is a reversible, low-stakes action (the
// user can simply address a different agent on their next message), unlike
// this codebase's higher-stakes Jev-gated actions (auto-assigning a task,
// routing an automation). On any failure to get a usable answer (Jev not
// configured, call error, malformed response), this falls back to
// candidates[0] — arbitrary but deterministic, so Auto mode always resolves
// to *someone* rather than blocking the chat.
func resolveAutoAgent(ctx context.Context, jevClient *jev.Client, candidates []*agentdom.Agent, message string) (agentID uuid.UUID, confidence float64) {
	// An agent whose chat_message trigger is off would only no-op the send,
	// so Auto must never resolve to one.
	enabled := candidates[:0:0]
	for _, a := range candidates {
		if a.AllowsTriggerType(agentdom.TriggerTypeChatMessage) {
			enabled = append(enabled, a)
		}
	}
	candidates = enabled
	if len(candidates) == 0 {
		return uuid.Nil, 0
	}
	if len(candidates) == 1 || !jevClient.Enabled() {
		return candidates[0].ID, 0
	}

	criteria := make(map[string]any, len(candidates))
	byID := make(map[string]*agentdom.Agent, len(candidates))
	for _, a := range candidates {
		criteria[a.ID.String()] = a.ComposeJevDescription()
		byID[a.ID.String()] = a
	}

	resp, err := jevClient.SystemOne(ctx, message, map[string]jev.Question{
		"agent": {
			Type:         jev.TypeChoice,
			Instructions: "Which agent is best suited to handle this conversation, based on the user's opening message?",
			Criteria:     criteria,
		},
	})
	if err != nil {
		return candidates[0].ID, 0
	}
	ans, ok := resp.Answers["agent"]
	if !ok {
		return candidates[0].ID, 0
	}
	picked, ok := byID[ans.Choice]
	if !ok {
		return candidates[0].ID, 0
	}
	if ans.Confidence != nil {
		confidence = *ans.Confidence
	}
	return picked.ID, confidence
}

// SendChatMessage handles POST /projects/:projectId/agents/:agentId/chat-sessions/:sessionId/messages.
func (h *AgentHandler) SendChatMessage(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	sessionID, err := parseParamUUID(r, "sessionId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SendChatMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.Message == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "message is required"))
		return
	}
	if err := agentdom.ValidateContextItems(req.ContextItems); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}
	memberID, err := callerMemberID(r, h.memberRepo, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	conv, err := h.svc.SendChatMessage(r.Context(), projectID, agentID, sessionID, memberID, req.Message, req.ContextItems, req.OnBusy)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// See StartChatSession: a switched-off chat_message trigger no-ops, and
	// the conversation is null rather than an error.
	presenter.Created(w, r, map[string]any{"conversation": conversationOrNil(conv)})
}

// --- Global Chat Sessions -----------------------------------------------------
//
// Chatting with a global agent from the home page / admin pages — no
// project context. The router requires conversations:read / conversations:write
// on the agent. The caller is always a JWT-authenticated human; there is
// no project_members.id to resolve (unlike resolveMemberID above), only the
// raw user ID from the JWT subject (see callerAccountID).

// ListGlobalChatSessions handles GET /agents/:agentId/chat-sessions (global).
func (h *AgentHandler) ListGlobalChatSessions(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	sessions, err := h.svc.ListGlobalChatSessions(r.Context(), agentID, accountID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentChatSessionResponse, 0, len(sessions))
	for _, s := range sessions {
		resp = append(resp, dto.ChatSessionFromEntity(s))
	}
	presenter.OK(w, r, map[string]any{"items": resp})
}

// ResolveGlobalAutoAgent handles POST /agents/resolve-auto (global) — Auto
// mode's first step for a global (no-project) chat. Like ResolveAutoAgent, it
// only picks among the agents the caller may write conversations on, so it
// never names one that starting the chat would then refuse.
func (h *AgentHandler) ResolveGlobalAutoAgent(w http.ResponseWriter, r *http.Request) {
	var req dto.ResolveAutoAgentRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "message is required"))
		return
	}

	ctx, err := platformScopedContext(r, h.listScoper, iam.ActionConversationsWrite, "agent")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agents, err := h.svc.ListAllGlobalAgents(ctx)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if len(agents) == 0 {
		presenter.Error(w, r, apierr.New(apierr.CodeAgentNotFound, "no agents available to choose from"))
		return
	}

	// No project in a global (cross-project) chat, so no per-project Jev
	// credentials to draw on — resolves deterministically (candidates[0]),
	// same as any project that simply hasn't configured Jev.
	agentID, confidence := resolveAutoAgent(r.Context(), nil, agents, req.Message)
	if agentID == uuid.Nil {
		presenter.Error(w, r, apierr.New(apierr.CodeAgentNotFound, "no agents available to choose from"))
		return
	}
	presenter.OK(w, r, dto.ResolveAutoAgentResponse{AgentID: agentID, Confidence: confidence})
}

// StartGlobalChatSession handles POST /agents/:agentId/chat-sessions (global).
func (h *AgentHandler) StartGlobalChatSession(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.StartChatSessionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.Message == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "message is required"))
		return
	}
	if err := agentdom.ValidateContextItems(req.ContextItems); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	session, conv, err := h.svc.StartGlobalChatSession(r.Context(), agentID, accountID, req.Message, req.ContextItems, req.OnBusy)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// See StartChatSession: a switched-off chat_message trigger no-ops.
	presenter.Created(w, r, chatSessionResponse(session, conv))
}

// SendGlobalChatMessage handles POST /agents/chat-sessions/:sessionId/messages (global).
func (h *AgentHandler) SendGlobalChatMessage(w http.ResponseWriter, r *http.Request) {
	sessionID, err := parseParamUUID(r, "sessionId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SendChatMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid request body"))
		return
	}
	if req.Message == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "message is required"))
		return
	}
	if err := agentdom.ValidateContextItems(req.ContextItems); err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	conv, err := h.svc.SendGlobalChatMessage(r.Context(), sessionID, accountID, req.Message, req.ContextItems, req.OnBusy)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// See StartChatSession: a switched-off chat_message trigger no-ops.
	presenter.Created(w, r, map[string]any{"conversation": conversationOrNil(conv)})
}

// --- Write with AI ----------------------------------------------------------

// WriteTaskDescriptionWithAI handles POST /projects/:projectId/tasks/:taskId/write-with-ai.
// It triggers the selected agent to write the description for the given task.
func (h *AgentHandler) WriteTaskDescriptionWithAI(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	taskID, err := parseParamUUID(r, "taskId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.WriteWithAIRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if req.AgentID == uuid.Nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "agent_id is required"))
		return
	}

	if h.taskChecker == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "task checker not configured"))
		return
	}
	if err := h.taskChecker.TaskBelongsToProject(r.Context(), projectID, taskID); err != nil {
		presenter.Error(w, r, err)
		return
	}

	memberID, err := callerMemberID(r, h.memberRepo, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	conv, err := h.svc.TriggerDescriptionWrite(r.Context(), projectID, req.AgentID, taskID, memberID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	if conv != nil && h.activityRec != nil {
		content, _ := json.Marshal(map[string]any{
			"conversation_id": conv.ID.String(),
			"agent_id":        req.AgentID.String(),
		})
		agentID := req.AgentID
		_ = h.activityRec.RecordActivity(r.Context(), taskdom.RecordActivityInput{
			TaskID:       taskID,
			ProjectID:    projectID,
			ActorID:      &agentID,
			Origin:       taskdom.OriginAgent,
			ActivityType: taskdom.ActivityTypeAgentSessionStarted,
			Content:      content,
		})
	}

	presenter.Created(w, r, map[string]any{"conversation": conversationOrNil(conv)})
}

// conversationOrNil renders a trigger's conversation, or null when the
// trigger no-opped because its type is switched off for the agent (see
// agentdom.Agent's trigger switches) — ConversationFromEntity dereferences
// its argument.
func conversationOrNil(conv *agentdom.AgentConversation) any {
	if conv == nil {
		return nil
	}
	return dto.ConversationFromEntity(conv)
}

// chatSessionResponse renders a start-chat-session response. Both fields are
// null when the agent's chat_message trigger is switched off, which makes the
// service no-op without an error.
func chatSessionResponse(session *agentdom.AgentChatSession, conv *agentdom.AgentConversation) map[string]any {
	body := map[string]any{"session": nil, "conversation": nil}
	if session != nil {
		body["session"] = dto.ChatSessionFromEntity(session)
	}
	if conv != nil {
		body["conversation"] = dto.ConversationFromEntity(conv)
	}
	return body
}

// --- helpers ----------------------------------------------------------------

func parseParamUUID(r *http.Request, param string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, param))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, fmt.Sprintf("invalid %s", param))
	}
	return id, nil
}

// --- Skill templates --------------------------------------------------------

// ListSkillTemplates handles GET /agents/skill-templates.
// Returns the hardcoded built-in skill template catalog.
func (h *AgentHandler) ListSkillTemplates(w http.ResponseWriter, r *http.Request) {
	templates := agentsvc.ListSkillTemplates()
	resp := make([]dto.SkillTemplateResponse, 0, len(templates))
	for _, t := range templates {
		resp = append(resp, dto.SkillTemplateFromEntity(t))
	}
	presenter.OK(w, r, resp)
}

// --- LLM models proxy -------------------------------------------------------

// GetLLMModels handles GET /agents/llm-models.
// It proxies the request to the ai-agent service and returns the verified
// LLM models grouped by provider.
func (h *AgentHandler) GetLLMModels(w http.ResponseWriter, r *http.Request) {
	if h.aiAgentURL == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "agent-runner service URL not configured"))
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, h.aiAgentURL+"/llm/models", nil)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to create request"))
		return
	}
	resp, err := h.httpClient.Do(req)
	if err != nil {
		if r.Context().Err() != nil {
			return // the client went away; the runner may be fine, so nothing to log or write
		}
		// PACA_AGENT_RUNNER=no scales agent-runner to 0 (scripts/install.sh:776-778).
		// Agent pages fetch this list (apps/web/src/routes/_authenticated/projects/$projectId/agents/index.tsx:44-45).
		// {} matches the expected provider-keyed shape (apps/web/src/lib/agent-api.ts:2073-2079).
		slog.Warn("llm models: agent-runner unreachable, returning empty list", "error", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{}"))
		return
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to read agent-runner response"))
		return
	}

	if resp.StatusCode != http.StatusOK {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "agent-runner service returned an error"))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// --- ACP local bridge --------------------------------------------------------

// GenerateACPBridgeToken handles POST
// /projects/:projectId/agents/:agentId/acp-bridge-token. It issues a new
// local-bridge auth token, returning the plaintext once — the caller must
// copy it now, since only its hash is persisted.
func (h *AgentHandler) GenerateACPBridgeToken(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	token, err := h.svc.GenerateACPBridgeToken(r.Context(), projectID, agentID)
	if err == nil {
		err = h.revokeAgentGrants(r.Context(), agentID)
	}
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// Best-effort: force-close any bridge session still connected with the
	// token that was just replaced, so it can't keep using it indefinitely.
	// Run in the background (own context, not r.Context()) so a slow or
	// unreachable ai-agent doesn't add latency to token generation itself.
	go h.disconnectACPBridge(agentID)
	presenter.OK(w, r, h.acpBridgeTokenResponse(agentID, token))
}

// acpBridgeTokenResponse builds the commands that start the bridge. The token
// goes in the environment, not in a flag, so it never shows in the process
// list and the bridge keeps it from the agent it spawns.
func (h *AgentHandler) acpBridgeTokenResponse(agentID uuid.UUID, token string) dto.GenerateACPBridgeTokenResponse {
	run := fmt.Sprintf("paca agent bridge --agent-id %s", agentID)
	if h.publicURL != "" {
		run += fmt.Sprintf(" --server %s", h.publicURL)
	}
	return dto.GenerateACPBridgeTokenResponse{
		Token:                token,
		RunCommand:           fmt.Sprintf("PACA_ACP_TOKEN=%s %s", token, run),
		RunCommandPowerShell: fmt.Sprintf("$env:PACA_ACP_TOKEN='%s'; %s", token, run),
	}
}

// --- Provider CLI ------------------------------------------------------------

// VerifyCLILogin handles POST
// /projects/:projectId/agents/:agentId/verify-cli-login. It probes (never
// an interactive CLI invocation — see agentsvc.Service.VerifyCLILogin's own
// doc comment) whether a provider_cli agent's underlying CLI is currently
// authenticated inside its default environment, and, on success, persists
// the verification timestamp. See EnvironmentHandler.VerifyCLILogin for the
// environment-scoped sibling used before an agent exists yet (the
// create-agent dialog's own "Verify login" button).
func (h *AgentHandler) VerifyCLILogin(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	authenticated, err := h.svc.VerifyCLILogin(r.Context(), projectID, agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.VerifyCLILoginResponse{Authenticated: authenticated})
}

// GenerateGlobalACPBridgeToken handles POST
// /admin/agents/:agentId/acp-bridge-token — GenerateACPBridgeToken's
// global-agent sibling.
func (h *AgentHandler) GenerateGlobalACPBridgeToken(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	token, err := h.svc.GenerateGlobalACPBridgeToken(r.Context(), agentID)
	if err == nil {
		err = h.revokeAgentGrants(r.Context(), agentID)
	}
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	go h.disconnectACPBridge(agentID)
	presenter.OK(w, r, h.acpBridgeTokenResponse(agentID, token))
}

// DisconnectACPBridge is disconnectACPBridge for whoever else ends an agent's
// access.
func (h *AgentHandler) DisconnectACPBridge(agentID uuid.UUID) { h.disconnectACPBridge(agentID) }

// disconnectACPBridge best-effort force-closes any bridge session currently
// connected for agentID by calling ai-agent's internal POST
// /agent-bridge/disconnect/:agentId (see routes/bridge.py). Called after a
// bridge token is regenerated — errors are logged, not surfaced, since the
// token has already been persisted regardless of whether this succeeds; a
// stale session left connected in the failure case is bounded by the
// presence TTL and will eventually be treated as offline.
func (h *AgentHandler) disconnectACPBridge(agentID uuid.UUID) {
	if h.aiAgentURL == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), aiAgentHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(
		ctx, http.MethodPost,
		fmt.Sprintf("%s/agent-bridge/disconnect/%s", h.aiAgentURL, agentID), nil,
	)
	if err != nil {
		return
	}
	req.Header.Set("X-Internal-Token", h.aiAgentInternalKey)
	resp, err := h.httpClient.Do(req)
	if err != nil {
		slog.Warn("disconnect ACP bridge session after token regeneration", "agent_id", agentID, "error", err)
		return
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		slog.Warn("disconnect ACP bridge session after token regeneration", "agent_id", agentID, "status", resp.StatusCode)
	}
}

// GetACPBridgeStatus handles GET
// /projects/:projectId/agents/:agentId/acp-bridge-status. It proxies to the
// ai-agent service's internal presence check so the frontend can show a live
// connected/disconnected badge for the agent's local bridge.
func (h *AgentHandler) GetACPBridgeStatus(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agent, err := h.svc.GetAgent(r.Context(), projectID, agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.proxyACPBridgeStatus(w, r, agent)
}

// GetGlobalACPBridgeStatus handles GET /admin/agents/:agentId/acp-bridge-status
// — GetACPBridgeStatus's global-agent sibling.
func (h *AgentHandler) GetGlobalACPBridgeStatus(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agent, err := h.svc.GetGlobalAgent(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.proxyACPBridgeStatus(w, r, agent)
}

// proxyACPBridgeStatus proxies to ai-agent's internal bridge presence check
// for agent, shared by GetACPBridgeStatus and GetGlobalACPBridgeStatus once
// each has resolved+verified the agent via its own ownership check.
func (h *AgentHandler) proxyACPBridgeStatus(w http.ResponseWriter, r *http.Request, agent *agentdom.Agent) {
	if agent.AgentType != agentdom.AgentTypeACP {
		presenter.Error(w, r, agentdom.ErrAgentTypeInvalid)
		return
	}
	if h.aiAgentURL == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "agent-runner service URL not configured"))
		return
	}

	req, err := http.NewRequestWithContext(
		r.Context(), http.MethodGet,
		fmt.Sprintf("%s/agent-bridge/status/%s", h.aiAgentURL, agent.ID), nil,
	)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to create request"))
		return
	}
	req.Header.Set("X-Internal-Token", h.aiAgentInternalKey)
	resp, err := h.httpClient.Do(req)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to reach agent-runner service"))
		return
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "failed to read agent-runner response"))
		return
	}
	if resp.StatusCode != http.StatusOK {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "agent-runner service returned an error"))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// GenerateAgentMCPKey handles POST
// /projects/:projectId/agents/:agentId/mcp-agent-key. It issues a new MCP
// API key bound to this specific agent, replacing any existing one, and
// returns the plaintext once — the caller must copy it now, since only its
// hash is persisted. Gated on PermissionAgentsWrite by the router, same as
// GenerateACPBridgeToken.
func (h *AgentHandler) GenerateAgentMCPKey(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	token, err := h.svc.GenerateAgentMCPKey(r.Context(), projectID, agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.GenerateMCPAgentKeyResponse{Token: token})
}

// GenerateGlobalAgentMCPKey handles POST /admin/agents/:agentId/mcp-agent-key
// — GenerateAgentMCPKey's global-agent sibling.
func (h *AgentHandler) GenerateGlobalAgentMCPKey(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	token, err := h.svc.GenerateGlobalAgentMCPKey(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.GenerateMCPAgentKeyResponse{Token: token})
}

// --- Avatar -------------------------------------------------------------------

// InitiateAvatarUpload handles POST /projects/:projectId/agents/:agentId/avatar/initiate-upload.
func (h *AgentHandler) InitiateAvatarUpload(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	uploaderID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req dto.InitiateUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	session, err := h.svc.InitiateAvatarUpload(r.Context(), projectID, agentID, req.FileName, req.ContentType, req.FileSize, uploaderID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.UploadSessionFromDomain(session))
}

// CompleteAvatarUpload handles POST /projects/:projectId/agents/:agentId/avatar/complete-upload.
func (h *AgentHandler) CompleteAvatarUpload(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.CompleteAvatarUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	a, err := h.svc.CompleteAvatarUpload(r.Context(), projectID, agentID, req.FileID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toAgentResponse(r.Context(), a))
}

// DeleteAvatar handles DELETE /projects/:projectId/agents/:agentId/avatar.
func (h *AgentHandler) DeleteAvatar(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	a, err := h.svc.RemoveAvatar(r.Context(), projectID, agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toAgentResponse(r.Context(), a))
}

// InitiateGlobalAvatarUpload handles POST /admin/agents/:agentId/avatar/initiate-upload.
func (h *AgentHandler) InitiateGlobalAvatarUpload(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	uploaderID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req dto.InitiateUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	session, err := h.svc.InitiateGlobalAvatarUpload(r.Context(), agentID, req.FileName, req.ContentType, req.FileSize, uploaderID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.UploadSessionFromDomain(session))
}

// CompleteGlobalAvatarUpload handles POST /admin/agents/:agentId/avatar/complete-upload.
func (h *AgentHandler) CompleteGlobalAvatarUpload(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.CompleteAvatarUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	a, err := h.svc.CompleteGlobalAvatarUpload(r.Context(), agentID, req.FileID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toAgentResponse(r.Context(), a))
}

// DeleteGlobalAvatar handles DELETE /admin/agents/:agentId/avatar.
func (h *AgentHandler) DeleteGlobalAvatar(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseParamUUID(r, "agentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	a, err := h.svc.RemoveGlobalAvatar(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toAgentResponse(r.Context(), a))
}

// --- Activity Feed ------------------------------------------------------------

// agentActivityEntityTypes are the entity types the agent tab shows — the two
// with a detail page it can link to.
var agentActivityEntityTypes = []string{string(events.EntityTask), string(events.EntityDoc)}

// ListAgentActivities handles GET /projects/:projectId/agents/:agentId/activities
// — the project activity log narrowed to entries the agent made.
//
// Supported query params (all optional, combine with AND):
//   - type=<task|doc>|<task,doc>            filter by one or more entity types
//   - created_after=<YYYY-MM-DD|RFC3339>    activities created on/after this date/instant
//   - created_before=<YYYY-MM-DD|RFC3339>   activities created before this date/instant
//   - search=<text>                         matches the linked task/doc title or activity content
//   - cursor=<opaque>, page_size=<1-200>    keyset pagination (see next_cursor in response)
func (h *AgentHandler) ListAgentActivities(w http.ResponseWriter, r *http.Request) {
	projectID, agentID, err := h.parseAgentForProject(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if h.memberRepo == nil || h.activities == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "activity log not available"))
		return
	}
	member, err := h.memberRepo.FindMember(r.Context(), projectID, agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, 20, 200)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	f, err := parseActivityFilter(r, "type", agentActivityEntityTypes)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	f.ProjectID = projectID
	f.ActorMemberIDs = []uuid.UUID{member.ID}
	if len(f.EntityTypes) == 0 {
		f.EntityTypes = agentActivityEntityTypes
	}

	ctx, err := scopedContexts(r, h.listScoper, projectID, activityReads...)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items, hasMore, err := h.activities.List(ctx, f, pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AgentActivityResponse, 0, len(items))
	for _, item := range items {
		resp = append(resp, dto.AgentActivityFromEntity(item))
	}
	presenter.OK(w, r, map[string]any{
		"items":       resp,
		"page_size":   pageSize,
		"next_cursor": nextActivityCursor(items, hasMore),
	})
}
