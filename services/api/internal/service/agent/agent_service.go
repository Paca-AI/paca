// Package agentsvc implements the AI Agent application service.
package agentsvc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	environmentdom "github.com/Paca-AI/api/internal/domain/environment"
	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	roledom "github.com/Paca-AI/api/internal/domain/role"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/messaging"
	"github.com/Paca-AI/api/internal/platform/secret"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
)

// projectMemberWriter is the minimal interface this service needs to bust the
// member list cache after an agent is added or removed.
type projectMemberWriter interface {
	InvalidateMembersCache(ctx context.Context, projectID uuid.UUID) error
}

// groupAccess stores a change of an agent's allow-list and does what follows from
// it in the agent's project groups; *projectsvc.GroupAccess implements it.
type groupAccess interface {
	Change(ctx context.Context, accountID uuid.UUID, change func() error) error
}

// pluginFinder is the minimal interface to find VCS plugins.
type pluginFinder interface {
	FindByCapability(ctx context.Context, capability string) ([]*plugindom.Plugin, error)
}

// defaultParallelismLimit/parallelismLimitCap clamp Agent.ParallelismLimit
// the same way CreateAgent/UpdateAgent already clamp MaxIterations —
// applied by CreateAgent/UpdateAgent/CreateGlobalAgent/UpdateGlobalAgent at
// write time, and again defensively by checkParallelismCapacity in case a
// row (or a directly-constructed Agent, e.g. in a test) predates this field.
const (
	defaultParallelismLimit = 1
	parallelismLimitCap     = 10
)

// Service is the concrete AI Agent service.
type Service struct {
	repo       agentdom.Repository
	projRepo   projectMemberWriter
	publisher  *messaging.Publisher
	activity   activitysvc.Recorder
	pluginRepo pluginFinder
	encryptor  *secret.Encryptor
	avatarSvc  attachmentdom.AvatarService
	// environmentSvc resolves/validates static environments — used by
	// CreateAgent/UpdateAgent to validate default_environment_id (see
	// validateDefaultEnvironment) and by StartChatSession/
	// StartGlobalChatSession to resolve which environment+folder a new
	// conversation attaches to (see ResolveConversationWorkdir). Nil is a
	// valid, supported configuration (mirrors avatarSvc/encryptor above) —
	// every call site guards against it and behaves as if environments
	// don't exist yet, rather than panicking.
	environmentSvc environmentdom.Service
	// grants is told when an agent's access is revoked (a deleted agent loses
	// its attachments and memberships). Nil: nothing is announced.
	grants events.PolicyInvalidator
	// groupAccess is what follows a changed allow-list, which decides in which
	// projects of its groups an agent is a member. Nil: the list cannot change.
	groupAccess groupAccess
}

// New returns a configured agent service.
func New(repo agentdom.Repository, projRepo projectMemberWriter, publisher *messaging.Publisher, pluginRepo pluginFinder) *Service {
	return &Service{repo: repo, projRepo: projRepo, publisher: publisher, pluginRepo: pluginRepo, activity: activitysvc.NewRecorder(publisher)}
}

// WithEncryptor configures AES-256-GCM encryption for the LLM API key stored at rest.
func (s *Service) WithEncryptor(enc *secret.Encryptor) *Service {
	s.encryptor = enc
	return s
}

// WithAvatarService configures avatar upload support.
func (s *Service) WithAvatarService(svc attachmentdom.AvatarService) *Service {
	s.avatarSvc = svc
	return s
}

// WithEnvironmentService wires in the static-environment service — see the
// environmentSvc field's doc comment for what it's used for.
func (s *Service) WithEnvironmentService(svc environmentdom.Service) *Service {
	s.environmentSvc = svc
	return s
}

// WithGrantsNotifier wires in the policy cache invalidation called after an
// agent is deleted (its attachments and memberships go with it), which also
// announces the change to services/realtime.
func (s *Service) WithGrantsNotifier(inv events.PolicyInvalidator) *Service {
	s.grants = inv
	return s
}

// WithGroupAccess sets what follows a change of a global agent's allow-list.
// Without it UpdateGlobalAgent refuses such a change.
func (s *Service) WithGroupAccess(access groupAccess) *Service {
	s.groupAccess = access
	return s
}

// accessRevoked tells the policy cache that an agent's grants are gone.
func (s *Service) accessRevoked() {
	if s.grants != nil {
		s.grants.Invalidate()
	}
}

// validateDefaultEnvironment resolves and validates a candidate
// default_environment_id for an agent being created/updated in projectID:
// uuid.Nil clears it (returns nil, nil — see UpdateAgentInput.
// DefaultEnvironmentID's doc comment for why uuid.Nil, not a bare nil
// pointer, means "clear"); any other value must resolve to a real
// environment belonging to projectID, and the agent must be project-scoped
// (a global agent has no single project's environments to default to —
// see Agent.DefaultEnvironmentID's doc comment).
func (s *Service) validateDefaultEnvironment(ctx context.Context, projectID uuid.UUID, candidate uuid.UUID, scope agentdom.AgentScope) (*uuid.UUID, error) {
	if candidate == uuid.Nil {
		return nil, nil
	}
	if scope == agentdom.AgentScopeGlobal {
		return nil, agentdom.ErrDefaultEnvironmentInvalid
	}
	if s.environmentSvc == nil {
		return nil, agentdom.ErrDefaultEnvironmentInvalid
	}
	if _, err := s.environmentSvc.GetEnvironment(ctx, projectID, candidate); err != nil {
		return nil, agentdom.ErrDefaultEnvironmentInvalid
	}
	id := candidate
	return &id, nil
}

// validateDefaultFolder resolves and validates a candidate
// default_folder_id for an agent being created/updated in projectID:
// uuid.Nil clears it (same convention validateDefaultEnvironment uses);
// any other value must belong to resolvedEnvID — the agent's own
// (already-resolved, by validateDefaultEnvironment, earlier in the same
// call) default environment, since a default folder is meaningless without
// one to scope it to (see Agent.DefaultFolderID's doc comment) — and the
// agent must be project-scoped. The folder is looked up by id among the
// environment's folders, so no folder list is ever loaded.
func (s *Service) validateDefaultFolder(ctx context.Context, projectID uuid.UUID, candidate uuid.UUID, resolvedEnvID *uuid.UUID, scope agentdom.AgentScope) (*uuid.UUID, error) {
	if candidate == uuid.Nil {
		return nil, nil
	}
	if scope == agentdom.AgentScopeGlobal {
		return nil, agentdom.ErrDefaultFolderInvalid
	}
	if resolvedEnvID == nil {
		return nil, agentdom.ErrDefaultFolderInvalid
	}
	if s.environmentSvc == nil {
		return nil, agentdom.ErrDefaultFolderInvalid
	}
	folders, _, _, err := s.environmentSvc.ListFolders(ctx, projectID, *resolvedEnvID,
		environmentdom.FolderFilter{IDs: []uuid.UUID{candidate}}, nil, 1)
	if err != nil || len(folders) == 0 {
		return nil, agentdom.ErrDefaultFolderInvalid
	}
	id := candidate
	return &id, nil
}

// uuidPtrEqual reports whether a and b are both nil, or both non-nil and
// equal — UpdateAgent's own way of detecting whether
// validateDefaultEnvironment actually changed a.DefaultEnvironmentID
// (rather than re-resolving to the same value it already had) without
// duplicating a nil-then-dereference check inline at each call site.
func uuidPtrEqual(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// llmOnlyFields groups the values that only apply to LLM agents, so call
// sites name each one instead of passing three positional strings.
type llmOnlyFields struct {
	SystemPrompt      string
	GitCommitterName  string
	GitCommitterEmail string
}

func llmOnlyFieldsFromUpdate(systemPrompt, committerName, committerEmail *string) llmOnlyFields {
	var f llmOnlyFields
	if systemPrompt != nil {
		f.SystemPrompt = *systemPrompt
	}
	if committerName != nil {
		f.GitCommitterName = *committerName
	}
	if committerEmail != nil {
		f.GitCommitterEmail = *committerEmail
	}
	return f
}

// rejectLLMOnlyFields returns a *agentdom.FieldNotSupportedError (matching
// ErrFieldNotSupportedForAgentType), naming each offending field, when a
// non-empty system_prompt or git committer identity is supplied for a
// non-LLM agent — these are LLM-only (see the doc comment on
// Agent.SystemPrompt), so accepting them would report success while never
// storing or using the value. Empty values are tolerated so a generic client
// payload that echoes defaults still works.
func rejectLLMOnlyFields(f llmOnlyFields) error {
	var fields []string
	if f.SystemPrompt != "" {
		fields = append(fields, "system_prompt")
	}
	if f.GitCommitterName != "" {
		fields = append(fields, "git_committer_name")
	}
	if f.GitCommitterEmail != "" {
		fields = append(fields, "git_committer_email")
	}
	if len(fields) == 0 {
		return nil
	}
	return &agentdom.FieldNotSupportedError{Fields: fields}
}

// redirectsStoredAPIKey reports whether in moves a's stored model API key to
// another destination without entering it again. Call it before applying in.
func redirectsStoredAPIKey(a *agentdom.Agent, in agentdom.UpdateAgentInput) bool {
	if a.LLMAPIKeySecret != "" && in.LLMAPIKey == nil &&
		(in.LLMProvider != nil && !strings.EqualFold(*in.LLMProvider, a.LLMProvider) ||
			in.LLMBaseURL != nil && *in.LLMBaseURL != a.LLMBaseURL) {
		return true
	}
	return a.CLIAPIKeySecret != "" && in.CLIAPIKey == nil &&
		in.CLIProvider != nil && (a.CLIProvider == nil || *in.CLIProvider != *a.CLIProvider)
}

// checkEnvVarDestination rejects a variable that would change where the
// agent's stored API key is sent.
func checkEnvVarDestination(a *agentdom.Agent, key string) error {
	if a.HasStoredAPIKey() && agentdom.EnvVarRedirectsAPIKey(key) {
		return agentdom.ErrEnvVarRedirectsAPIKey
	}
	return nil
}

// encryptKey encrypts plaintext if an encryptor is configured; otherwise returns plaintext unchanged.
func (s *Service) encryptKey(plaintext string) (string, error) {
	return s.encryptor.Protect(plaintext)
}

// -------------------------------------------------------------------------
// Agents
// -------------------------------------------------------------------------

// ListAgents returns one page of the agents visible in the given project. See
// AgentRepository.ListAgents.
func (s *Service) ListAgents(ctx context.Context, projectID uuid.UUID, filter agentdom.AgentFilter, cursorAfter *string, limit int) ([]*agentdom.Agent, bool, error) {
	return s.repo.ListAgents(ctx, projectID, filter, cursorAfter, limit)
}

// ListAllAgents returns every agent visible in the given project, optionally
// narrowed to a single AgentScope. See AgentRepository.ListAllAgents.
func (s *Service) ListAllAgents(ctx context.Context, projectID uuid.UUID, scope agentdom.AgentScope) ([]*agentdom.Agent, error) {
	return s.repo.ListAllAgents(ctx, projectID, scope)
}

// GetAgent returns a single agent visible in projectID — its own
// project-scoped agent, or a global agent currently invited into the
// project (see FindVisibleAgentInProject) — so a project's agent detail
// page resolves the same agents its list view shows, rather than 404ing on
// an invited global agent.
func (s *Service) GetAgent(ctx context.Context, projectID, agentID uuid.UUID) (*agentdom.Agent, error) {
	return s.repo.FindVisibleAgentInProject(ctx, projectID, agentID)
}

// maxACPModelEffortLen caps acp_model / acp_effort; real model names and
// effort levels are far shorter.
const maxACPModelEffortLen = 200

// normalizeACPModelEffort trims both values and rejects ones that are too long
// or contain control characters (the model is passed to the bridge as an
// environment variable, where a NUL would make the spawn fail).
func normalizeACPModelEffort(model, effort string) (string, string, error) {
	model, effort = strings.TrimSpace(model), strings.TrimSpace(effort)
	for _, v := range []string{model, effort} {
		if len(v) > maxACPModelEffortLen || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return "", "", agentdom.ErrACPModelInvalid
		}
	}
	return model, effort, nil
}

// CreateAgent validates input, creates the agent, and sets up project membership.
func (s *Service) CreateAgent(ctx context.Context, projectID uuid.UUID, in agentdom.CreateAgentInput) (*agentdom.Agent, error) {
	handle := strings.TrimSpace(in.Handle)
	if handle == "" {
		return nil, agentdom.ErrAgentHandleInvalid
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, agentdom.ErrAgentNameInvalid
	}

	agentType := in.AgentType
	if agentType == "" {
		agentType = agentdom.AgentTypeLLM
	}
	if agentType != agentdom.AgentTypeLLM && agentType != agentdom.AgentTypeACP && agentType != agentdom.AgentTypeProviderCLI {
		return nil, agentdom.ErrAgentTypeInvalid
	}

	now := time.Now()
	a := &agentdom.Agent{
		ID:               uuid.New(),
		ProjectID:        projectID,
		Name:             name,
		Handle:           handle,
		Description:      strings.TrimSpace(in.Description),
		AgentType:        agentType,
		MaxIterations:    in.MaxIterations,
		TimeoutMinutes:   in.TimeoutMinutes,
		ParallelismLimit: in.ParallelismLimit,
		CreatedBy:        in.CreatedBy,
		CreatedAt:        now,
		UpdatedAt:        now,

		AssignedCommentTrigger:       in.AssignedCommentTrigger,
		AssignedCommentWindowMinutes: clampAssignedCommentWindow(in.AssignedCommentWindowMinutes),

		TriggerTaskAssigned:      triggerEnabledOrDefault(in.TriggerTaskAssigned),
		TriggerCommentMention:    triggerEnabledOrDefault(in.TriggerCommentMention),
		TriggerDescriptionWrite:  triggerEnabledOrDefault(in.TriggerDescriptionWrite),
		TriggerAutomationMessage: triggerEnabledOrDefault(in.TriggerAutomationMessage),
		TriggerChatMessage:       triggerEnabledOrDefault(in.TriggerChatMessage),

		ACPAutoApprove: in.ACPAutoApprove == nil || *in.ACPAutoApprove,
	}

	switch agentType {
	case agentdom.AgentTypeACP:
		if !agentdom.ValidACPProviders[in.ACPProvider] {
			return nil, agentdom.ErrACPProviderInvalid
		}
		if in.ACPProvider == agentdom.ACPProviderCustom && len(in.ACPCommand) == 0 {
			return nil, agentdom.ErrACPCommandRequired
		}
		if err := rejectLLMOnlyFields(llmOnlyFields{in.SystemPrompt, in.GitCommitterName, in.GitCommitterEmail}); err != nil {
			return nil, err
		}
		provider := in.ACPProvider
		a.ACPProvider = &provider
		a.ACPCommand = in.ACPCommand
		model, effort, err := normalizeACPModelEffort(in.ACPModel, in.ACPEffort)
		if err != nil {
			return nil, err
		}
		a.ACPModel, a.ACPEffort = model, effort
	case agentdom.AgentTypeProviderCLI:
		if !agentdom.ValidCLIProviders[in.CLIProvider] {
			return nil, agentdom.ErrCLIProviderInvalid
		}
		if err := rejectLLMOnlyFields(llmOnlyFields{in.SystemPrompt, in.GitCommitterName, in.GitCommitterEmail}); err != nil {
			return nil, err
		}
		authMode := in.CLIAuthMode
		if authMode == "" {
			authMode = agentdom.CLIAuthModeLogin
		}
		if authMode != agentdom.CLIAuthModeAPIKey && authMode != agentdom.CLIAuthModeLogin {
			return nil, agentdom.ErrCLIAuthModeInvalid
		}
		if authMode == agentdom.CLIAuthModeAPIKey && !agentdom.CLIProvidersWithAPIKeyAuth[in.CLIProvider] {
			return nil, agentdom.ErrCLIProviderNoAPIKeyAuth
		}
		provider := in.CLIProvider
		a.CLIProvider = &provider
		a.CLIModel = in.CLIModel
		a.CLIAuthMode = authMode
		if in.CLIAPIKey != "" {
			encryptedKey, err := s.encryptKey(in.CLIAPIKey)
			if err != nil {
				return nil, fmt.Errorf("encrypt CLI API key: %w", err)
			}
			a.CLIAPIKeySecret = encryptedKey
		}
		// System prompt and git committer identity are meaningless here too
		// (same reasoning as the ACP case below) — the underlying CLI owns
		// its own persona/system-prompt mechanism and its own git identity.
	default:
		encryptedKey, err := s.encryptKey(in.LLMAPIKey)
		if err != nil {
			return nil, fmt.Errorf("encrypt LLM API key: %w", err)
		}
		a.LLMProvider = in.LLMProvider
		a.LLMModel = in.LLMModel
		a.LLMAPIKeySecret = encryptedKey
		a.LLMBaseURL = in.LLMBaseURL
		// System prompt and git committer identity are LLM-only (see the
		// doc comment on Agent.SystemPrompt) — an ACP agent's local CLI
		// owns both of these itself, so non-LLM creates reject them up front
		// (see rejectLLMOnlyFields) rather than storing nothing silently.
		a.SystemPrompt = in.SystemPrompt
		a.GitCommitterName = in.GitCommitterName
		a.GitCommitterEmail = in.GitCommitterEmail
		a.DockerEnabled = in.DockerEnabled
		if a.GitCommitterName == "" {
			a.GitCommitterName = "paca-agent"
		}
		if a.GitCommitterEmail == "" {
			a.GitCommitterEmail = "280579135+paca-agent@users.noreply.github.com"
		}
	}
	const maxIterationsLimit = 500
	const defaultMaxIterations = 500
	const timeoutMinutesLimit = 480 // 8 hours

	if a.MaxIterations <= 0 {
		a.MaxIterations = defaultMaxIterations
	} else if a.MaxIterations > maxIterationsLimit {
		a.MaxIterations = maxIterationsLimit
	}
	if a.TimeoutMinutes <= 0 {
		a.TimeoutMinutes = 30
	} else if a.TimeoutMinutes > timeoutMinutesLimit {
		a.TimeoutMinutes = timeoutMinutesLimit
	}
	if a.ParallelismLimit <= 0 {
		a.ParallelismLimit = defaultParallelismLimit
	} else if a.ParallelismLimit > parallelismLimitCap {
		a.ParallelismLimit = parallelismLimitCap
	}

	if in.DefaultEnvironmentID != nil {
		envID, err := s.validateDefaultEnvironment(ctx, projectID, *in.DefaultEnvironmentID, agentdom.AgentScopeProject)
		if err != nil {
			return nil, err
		}
		a.DefaultEnvironmentID = envID
	}
	if in.DefaultFolderID != nil {
		folderID, err := s.validateDefaultFolder(ctx, projectID, *in.DefaultFolderID, a.DefaultEnvironmentID, agentdom.AgentScopeProject)
		if err != nil {
			return nil, err
		}
		a.DefaultFolderID = folderID
	}
	// provider_cli agents never fall back to an ephemeral sandbox — their
	// CLI's login state must persist across conversations, which only a
	// static environment's volume provides (see Agent.DefaultEnvironmentID's
	// doc comment). Checked after resolution above so an *invalid*
	// environment ID still surfaces the more specific ErrDefaultEnvironmentInvalid.
	if agentType == agentdom.AgentTypeProviderCLI && a.DefaultEnvironmentID == nil {
		return nil, agentdom.ErrDefaultEnvironmentRequiredForCLIProvider
	}
	if err := agentdom.ValidateParallelismLimit(a); err != nil {
		return nil, err
	}

	// CreateAgent grants membership holding in.RoleIDs. That every role exists
	// and may be attached in this project is checked in the repository
	// transaction (roledom.ErrNotAttachable: a role of another project or an
	// unknown id never gets attached, GHSA-xxc8-ggm7-vmxp); who may hand which
	// roles out is decided by the roles:assign gate on the route.
	if len(in.RoleIDs) == 0 {
		return nil, roledom.ErrRoleRequired
	}

	// Atomically create the agent and its project membership in one transaction.
	memberID := uuid.New()
	if err := s.repo.CreateAgentWithMembership(ctx, a, memberID, projectID, in.RoleIDs, in.CreatedBy); err != nil {
		return nil, fmt.Errorf("create agent with membership: %w", err)
	}
	a.MemberID = &memberID

	// Best-effort cache invalidation so the new member appears immediately.
	_ = s.projRepo.InvalidateMembersCache(ctx, projectID)

	s.recordAgent(ctx, projectID, a, TopicProjectAgentCreated)
	return a, nil
}

// UpdateAgent patches mutable fields of an existing agent.
func (s *Service) UpdateAgent(ctx context.Context, projectID, agentID uuid.UUID, in agentdom.UpdateAgentInput) (*agentdom.Agent, error) {
	a, err := s.GetAgent(ctx, projectID, agentID)
	if err != nil {
		return nil, err
	}
	if redirectsStoredAPIKey(a, in) {
		return nil, agentdom.ErrAPIKeyReentryRequired
	}

	if in.Name != nil {
		a.Name = strings.TrimSpace(*in.Name)
	}
	if in.Handle != nil {
		a.Handle = strings.TrimSpace(*in.Handle)
	}
	if in.Description != nil {
		a.Description = strings.TrimSpace(*in.Description)
	}
	// LLM/ACP/provider_cli fields are guarded by the agent's existing
	// (immutable) type — agent_type can't be changed through this API, so
	// applying another shape's fields would only ever leave stale/wrong
	// data on the agent (e.g. an encrypted LLM API key sitting unused on an
	// ACP agent). A request that happens to include more than one type's
	// fields (e.g. a generic client payload) silently has the irrelevant
	// ones ignored rather than erroring, matching CreateAgent's per-type
	// field selection. Anything other than the explicit ACP/provider_cli
	// types is treated as LLM (its default, as in CreateAgent) so an agent
	// loaded with an unset AgentType isn't silently locked out of updating
	// its LLM fields. SystemPrompt and the git committer identity fields
	// are LLM-only too (see the doc comment on Agent.SystemPrompt), but
	// unlike the fields above a non-empty value on an ACP or provider_cli
	// agent is rejected (rejectLLMOnlyFields) — dropping a role prompt
	// silently left callers believing it was configured.
	if a.AgentType != agentdom.AgentTypeLLM && a.AgentType != "" {
		if err := rejectLLMOnlyFields(llmOnlyFieldsFromUpdate(in.SystemPrompt, in.GitCommitterName, in.GitCommitterEmail)); err != nil {
			return nil, err
		}
	}
	if a.AgentType == agentdom.AgentTypeLLM || a.AgentType == "" {
		if in.LLMProvider != nil {
			a.LLMProvider = *in.LLMProvider
		}
		if in.LLMModel != nil {
			a.LLMModel = *in.LLMModel
		}
		if in.LLMAPIKey != nil {
			encryptedKey, err := s.encryptKey(*in.LLMAPIKey)
			if err != nil {
				return nil, fmt.Errorf("encrypt LLM API key: %w", err)
			}
			a.LLMAPIKeySecret = encryptedKey
		}
		if in.LLMBaseURL != nil {
			a.LLMBaseURL = *in.LLMBaseURL
		}
		if in.SystemPrompt != nil {
			a.SystemPrompt = *in.SystemPrompt
		}
		if in.GitCommitterName != nil {
			a.GitCommitterName = *in.GitCommitterName
		}
		if in.GitCommitterEmail != nil {
			a.GitCommitterEmail = *in.GitCommitterEmail
		}
		if in.DockerEnabled != nil {
			a.DockerEnabled = *in.DockerEnabled
		}
	}
	if a.AgentType == agentdom.AgentTypeACP {
		if in.ACPProvider != nil {
			if !agentdom.ValidACPProviders[*in.ACPProvider] {
				return nil, agentdom.ErrACPProviderInvalid
			}
			a.ACPProvider = in.ACPProvider
		}
		if in.ACPCommand != nil {
			a.ACPCommand = in.ACPCommand
		}
		if in.ACPAutoApprove != nil {
			a.ACPAutoApprove = *in.ACPAutoApprove
		}
		if in.ACPModel != nil || in.ACPEffort != nil {
			model, effort := a.ACPModel, a.ACPEffort
			if in.ACPModel != nil {
				model = *in.ACPModel
			}
			if in.ACPEffort != nil {
				effort = *in.ACPEffort
			}
			var err error
			if a.ACPModel, a.ACPEffort, err = normalizeACPModelEffort(model, effort); err != nil {
				return nil, err
			}
		}
		if a.ACPProvider != nil && *a.ACPProvider == agentdom.ACPProviderCustom && len(a.ACPCommand) == 0 {
			return nil, agentdom.ErrACPCommandRequired
		}
	}
	if a.AgentType == agentdom.AgentTypeProviderCLI {
		if in.CLIProvider != nil {
			if !agentdom.ValidCLIProviders[*in.CLIProvider] {
				return nil, agentdom.ErrCLIProviderInvalid
			}
			a.CLIProvider = in.CLIProvider
		}
		if in.CLIModel != nil {
			a.CLIModel = *in.CLIModel
		}
		if in.CLIAuthMode != nil {
			if *in.CLIAuthMode != agentdom.CLIAuthModeAPIKey && *in.CLIAuthMode != agentdom.CLIAuthModeLogin {
				return nil, agentdom.ErrCLIAuthModeInvalid
			}
			a.CLIAuthMode = *in.CLIAuthMode
		}
		if a.CLIAuthMode == agentdom.CLIAuthModeAPIKey && a.CLIProvider != nil && !agentdom.CLIProvidersWithAPIKeyAuth[*a.CLIProvider] {
			return nil, agentdom.ErrCLIProviderNoAPIKeyAuth
		}
		if in.CLIAPIKey != nil {
			encryptedKey, err := s.encryptKey(*in.CLIAPIKey)
			if err != nil {
				return nil, fmt.Errorf("encrypt CLI API key: %w", err)
			}
			a.CLIAPIKeySecret = encryptedKey
		}
	}
	const maxIterationsLimit = 500
	const defaultMaxIterations = 500
	const timeoutMinutesLimit = 480

	if in.MaxIterations != nil {
		v := *in.MaxIterations
		if v <= 0 {
			v = defaultMaxIterations
		} else if v > maxIterationsLimit {
			v = maxIterationsLimit
		}
		a.MaxIterations = v
	}
	if in.TimeoutMinutes != nil {
		v := *in.TimeoutMinutes
		if v <= 0 {
			v = 30
		} else if v > timeoutMinutesLimit {
			v = timeoutMinutesLimit
		}
		a.TimeoutMinutes = v
	}
	oldParallelismLimit := a.ParallelismLimit
	if oldParallelismLimit <= 0 {
		oldParallelismLimit = defaultParallelismLimit
	}
	if in.ParallelismLimit != nil {
		v := *in.ParallelismLimit
		if v <= 0 {
			v = defaultParallelismLimit
		} else if v > parallelismLimitCap {
			v = parallelismLimitCap
		}
		a.ParallelismLimit = v
	}
	applyAssignedCommentPatch(a, in)
	applyTriggerTogglePatch(a, in)
	if in.DefaultEnvironmentID != nil {
		envID, err := s.validateDefaultEnvironment(ctx, projectID, *in.DefaultEnvironmentID, a.AgentScope)
		if err != nil {
			return nil, err
		}
		envChanged := !uuidPtrEqual(a.DefaultEnvironmentID, envID)
		a.DefaultEnvironmentID = envID
		// The agent's existing default folder belongs to the OLD
		// environment — if the environment just changed and this same
		// request didn't also specify a new default_folder_id (handled
		// below, which would overwrite this), the stale folder reference
		// can never be valid again, so it's cleared here rather than left
		// dangling for validateDefaultFolder to reject on every future
		// update until someone notices.
		if envChanged && in.DefaultFolderID == nil {
			a.DefaultFolderID = nil
		}
	}
	if in.DefaultFolderID != nil {
		folderID, err := s.validateDefaultFolder(ctx, projectID, *in.DefaultFolderID, a.DefaultEnvironmentID, a.AgentScope)
		if err != nil {
			return nil, err
		}
		a.DefaultFolderID = folderID
	}
	// Same "never falls back to ephemeral" guarantee as CreateAgent — also
	// catches an update that tries to CLEAR default_environment_id (via
	// DefaultEnvironmentID: &uuid.Nil) on an existing provider_cli agent.
	if a.AgentType == agentdom.AgentTypeProviderCLI && a.DefaultEnvironmentID == nil {
		return nil, agentdom.ErrDefaultEnvironmentRequiredForCLIProvider
	}
	if err := agentdom.ValidateParallelismLimit(a); err != nil {
		return nil, err
	}
	a.UpdatedAt = time.Now()

	if err := s.repo.UpdateAgent(ctx, a); err != nil {
		return nil, err
	}
	// Raising the limit frees slots with no terminal-status event of their
	// own to react to — see AdvanceQueue's doc comment. Best-effort: a
	// missed catch-up here just leaves the newly-freed slot(s) idle until the
	// next conversation of this agent's actually finishes (which advances
	// the queue anyway), not a correctness problem.
	if a.ParallelismLimit > oldParallelismLimit {
		_, _ = s.AdvanceQueue(ctx, a.ID, a.ParallelismLimit-oldParallelismLimit)
	}
	s.recordAgent(ctx, projectID, a, TopicProjectAgentUpdated)
	return a, nil
}

// DeleteAgent soft-deletes an agent and its membership. A global agent goes the
// way DeleteGlobalAgent takes, out of every project and project group.
func (s *Service) DeleteAgent(ctx context.Context, projectID, agentID uuid.UUID) error {
	a, err := s.GetAgent(ctx, projectID, agentID)
	if err != nil {
		return err
	}
	if a.AgentScope == agentdom.AgentScopeGlobal {
		if err := s.DeleteGlobalAgent(ctx, a.ID); err != nil {
			return err
		}
		s.recordAgent(ctx, projectID, a, TopicProjectAgentDeleted)
		return nil
	}
	// Atomically soft-delete the agent and its project membership in one transaction.
	if err := s.repo.SoftDeleteAgentWithMembership(ctx, projectID, a.ID); err != nil {
		return err
	}
	// Best-effort cache invalidation so the deleted member disappears immediately.
	_ = s.projRepo.InvalidateMembersCache(ctx, projectID)
	s.accessRevoked()
	s.recordAgent(ctx, projectID, a, TopicProjectAgentDeleted)
	return nil
}

// Activity topics for a project agent's own configuration. The work an agent
// does is recorded by the task/doc services, with the agent as actor. Not
// "agent.*": services/realtime routes that prefix to the tasks room as
// conversation events.
const (
	TopicProjectAgentCreated = "project_agent.created"
	TopicProjectAgentUpdated = "project_agent.updated"
	TopicProjectAgentDeleted = "project_agent.deleted"
)

// recordAgent fans a project agent's create/update/delete out to the
// activity log; the actor comes from the request context.
func (s *Service) recordAgent(ctx context.Context, projectID uuid.UUID, a *agentdom.Agent, topic string) {
	s.activity.Record(ctx, activitysvc.Entry{
		ProjectID:  projectID,
		EntityType: events.EntityAgent,
		EntityID:   a.ID,
		Topic:      topic,
		Payload:    map[string]any{"project_id": projectID.String(), "agent_id": a.ID.String(), "name": a.Name, "handle": a.Handle},
	})
}

// -------------------------------------------------------------------------
// Global agents (AgentScope == AgentScopeGlobal)
//
// These are intentionally self-contained rather than sharing bodies with
// CreateAgent/UpdateAgent/DeleteAgent above: the two shapes diverge in how
// they establish project access (a project-scoped agent gets exactly one
// project_members row at creation time; a global agent gets zero, and is
// attached to projects later via the invite flow, see
// project.MemberService.AddMember), and keeping them separate means the
// existing, tested project-scoped methods are never touched by this change.
// -------------------------------------------------------------------------

// ListGlobalAgents returns one page of the global-scope agents.
func (s *Service) ListGlobalAgents(ctx context.Context, filter agentdom.AgentFilter, cursorAfter *string, limit int) ([]*agentdom.Agent, bool, error) {
	return s.repo.ListGlobalAgents(ctx, filter, cursorAfter, limit)
}

// ListAllGlobalAgents returns every global-scope agent.
func (s *Service) ListAllGlobalAgents(ctx context.Context) ([]*agentdom.Agent, error) {
	return s.repo.ListAllGlobalAgents(ctx)
}

// GetGlobalAgent returns a single agent after verifying it is global-scope.
func (s *Service) GetGlobalAgent(ctx context.Context, agentID uuid.UUID) (*agentdom.Agent, error) {
	a, err := s.repo.FindAgentByID(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if a.AgentScope != agentdom.AgentScopeGlobal {
		return nil, agentdom.ErrAgentNotFound
	}
	return a, nil
}

// CreateGlobalAgent validates input and creates a global-scope agent. Unlike
// CreateAgent, no project_members row is created — the agent starts out
// invited into zero projects. It starts with the default global role (the
// same one a new user gets), like a new user does; a different role, or none,
// is a separate action (PUT /admin/agents/{agentId}/roles), so creation carries no role.
func (s *Service) CreateGlobalAgent(ctx context.Context, in agentdom.CreateGlobalAgentInput) (*agentdom.Agent, error) {
	handle := strings.TrimSpace(in.Handle)
	if handle == "" {
		return nil, agentdom.ErrAgentHandleInvalid
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, agentdom.ErrAgentNameInvalid
	}

	agentType := in.AgentType
	if agentType == "" {
		agentType = agentdom.AgentTypeLLM
	}
	// provider_cli is rejected explicitly (a clearer error than falling
	// through to the generic type-invalid one) — a global agent has no
	// single project's environments to default to, and provider_cli
	// requires one (see Agent.DefaultEnvironmentID's doc comment).
	if agentType == agentdom.AgentTypeProviderCLI {
		return nil, agentdom.ErrCLIProviderNotSupportedForGlobalAgents
	}
	if agentType != agentdom.AgentTypeLLM && agentType != agentdom.AgentTypeACP {
		return nil, agentdom.ErrAgentTypeInvalid
	}

	now := time.Now()
	a := &agentdom.Agent{
		ID:         uuid.New(),
		AgentScope: agentdom.AgentScopeGlobal,

		AllowedProjectIDs: in.AllowedProjectIDs,
		Name:              name,
		Handle:            handle,
		Description:       strings.TrimSpace(in.Description),
		AgentType:         agentType,
		MaxIterations:     in.MaxIterations,
		TimeoutMinutes:    in.TimeoutMinutes,
		ParallelismLimit:  in.ParallelismLimit,
		CreatedBy:         in.CreatedBy,
		CreatedAt:         now,
		UpdatedAt:         now,

		AssignedCommentTrigger:       in.AssignedCommentTrigger,
		AssignedCommentWindowMinutes: clampAssignedCommentWindow(in.AssignedCommentWindowMinutes),

		TriggerTaskAssigned:      triggerEnabledOrDefault(in.TriggerTaskAssigned),
		TriggerCommentMention:    triggerEnabledOrDefault(in.TriggerCommentMention),
		TriggerDescriptionWrite:  triggerEnabledOrDefault(in.TriggerDescriptionWrite),
		TriggerAutomationMessage: triggerEnabledOrDefault(in.TriggerAutomationMessage),
		TriggerChatMessage:       triggerEnabledOrDefault(in.TriggerChatMessage),

		ACPAutoApprove: in.ACPAutoApprove == nil || *in.ACPAutoApprove,
	}

	if agentType == agentdom.AgentTypeACP {
		if !agentdom.ValidACPProviders[in.ACPProvider] {
			return nil, agentdom.ErrACPProviderInvalid
		}
		if in.ACPProvider == agentdom.ACPProviderCustom && len(in.ACPCommand) == 0 {
			return nil, agentdom.ErrACPCommandRequired
		}
		if err := rejectLLMOnlyFields(llmOnlyFields{in.SystemPrompt, in.GitCommitterName, in.GitCommitterEmail}); err != nil {
			return nil, err
		}
		provider := in.ACPProvider
		a.ACPProvider = &provider
		a.ACPCommand = in.ACPCommand
		model, effort, err := normalizeACPModelEffort(in.ACPModel, in.ACPEffort)
		if err != nil {
			return nil, err
		}
		a.ACPModel, a.ACPEffort = model, effort
	} else {
		encryptedKey, err := s.encryptKey(in.LLMAPIKey)
		if err != nil {
			return nil, fmt.Errorf("encrypt LLM API key: %w", err)
		}
		a.LLMProvider = in.LLMProvider
		a.LLMModel = in.LLMModel
		a.LLMAPIKeySecret = encryptedKey
		a.LLMBaseURL = in.LLMBaseURL
		a.SystemPrompt = in.SystemPrompt
		a.GitCommitterName = in.GitCommitterName
		a.GitCommitterEmail = in.GitCommitterEmail
		a.DockerEnabled = in.DockerEnabled
		if a.GitCommitterName == "" {
			a.GitCommitterName = "paca-agent"
		}
		if a.GitCommitterEmail == "" {
			a.GitCommitterEmail = "280579135+paca-agent@users.noreply.github.com"
		}
	}
	const maxIterationsLimit = 500
	const defaultMaxIterations = 500
	const timeoutMinutesLimit = 480 // 8 hours

	if a.MaxIterations <= 0 {
		a.MaxIterations = defaultMaxIterations
	} else if a.MaxIterations > maxIterationsLimit {
		a.MaxIterations = maxIterationsLimit
	}
	if a.TimeoutMinutes <= 0 {
		a.TimeoutMinutes = 30
	} else if a.TimeoutMinutes > timeoutMinutesLimit {
		a.TimeoutMinutes = timeoutMinutesLimit
	}
	if a.ParallelismLimit <= 0 {
		a.ParallelismLimit = defaultParallelismLimit
	} else if a.ParallelismLimit > parallelismLimitCap {
		a.ParallelismLimit = parallelismLimitCap
	}
	if err := agentdom.ValidateParallelismLimit(a); err != nil {
		return nil, err
	}

	// The repository attaches the default role in the same transaction.
	if err := s.repo.CreateGlobalAgent(ctx, a); err != nil {
		return nil, fmt.Errorf("create global agent: %w", err)
	}
	return a, nil
}

// UpdateGlobalAgent patches mutable fields of an existing global agent. Its
// roles are not among them — they change through PUT /admin/agents/{agentId}/roles.
func (s *Service) UpdateGlobalAgent(ctx context.Context, agentID uuid.UUID, in agentdom.UpdateAgentInput) (*agentdom.Agent, error) {
	if in.AllowedProjectIDs != nil && s.groupAccess == nil {
		return nil, errors.New("agent svc: the allow-list cannot change without WithGroupAccess")
	}
	a, err := s.GetGlobalAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if redirectsStoredAPIKey(a, in) {
		return nil, agentdom.ErrAPIKeyReentryRequired
	}

	if in.Name != nil {
		a.Name = strings.TrimSpace(*in.Name)
	}
	if in.Handle != nil {
		a.Handle = strings.TrimSpace(*in.Handle)
	}
	if in.Description != nil {
		a.Description = strings.TrimSpace(*in.Description)
	}
	// See the equivalent block in UpdateAgent for why LLM/ACP fields are
	// guarded by the agent's existing (immutable) type.
	if a.AgentType != agentdom.AgentTypeLLM && a.AgentType != "" {
		if err := rejectLLMOnlyFields(llmOnlyFieldsFromUpdate(in.SystemPrompt, in.GitCommitterName, in.GitCommitterEmail)); err != nil {
			return nil, err
		}
	}
	if a.AgentType != agentdom.AgentTypeACP {
		if in.LLMProvider != nil {
			a.LLMProvider = *in.LLMProvider
		}
		if in.LLMModel != nil {
			a.LLMModel = *in.LLMModel
		}
		if in.LLMAPIKey != nil {
			encryptedKey, err := s.encryptKey(*in.LLMAPIKey)
			if err != nil {
				return nil, fmt.Errorf("encrypt LLM API key: %w", err)
			}
			a.LLMAPIKeySecret = encryptedKey
		}
		if in.LLMBaseURL != nil {
			a.LLMBaseURL = *in.LLMBaseURL
		}
		if in.SystemPrompt != nil {
			a.SystemPrompt = *in.SystemPrompt
		}
		if in.GitCommitterName != nil {
			a.GitCommitterName = *in.GitCommitterName
		}
		if in.GitCommitterEmail != nil {
			a.GitCommitterEmail = *in.GitCommitterEmail
		}
		if in.DockerEnabled != nil {
			a.DockerEnabled = *in.DockerEnabled
		}
	}
	if a.AgentType == agentdom.AgentTypeACP {
		if in.ACPProvider != nil {
			if !agentdom.ValidACPProviders[*in.ACPProvider] {
				return nil, agentdom.ErrACPProviderInvalid
			}
			a.ACPProvider = in.ACPProvider
		}
		if in.ACPCommand != nil {
			a.ACPCommand = in.ACPCommand
		}
		if in.ACPAutoApprove != nil {
			a.ACPAutoApprove = *in.ACPAutoApprove
		}
		if in.ACPModel != nil || in.ACPEffort != nil {
			model, effort := a.ACPModel, a.ACPEffort
			if in.ACPModel != nil {
				model = *in.ACPModel
			}
			if in.ACPEffort != nil {
				effort = *in.ACPEffort
			}
			var err error
			if a.ACPModel, a.ACPEffort, err = normalizeACPModelEffort(model, effort); err != nil {
				return nil, err
			}
		}
		if a.ACPProvider != nil && *a.ACPProvider == agentdom.ACPProviderCustom && len(a.ACPCommand) == 0 {
			return nil, agentdom.ErrACPCommandRequired
		}
	}
	const maxIterationsLimit = 500
	const defaultMaxIterations = 500
	const timeoutMinutesLimit = 480

	if in.MaxIterations != nil {
		v := *in.MaxIterations
		if v <= 0 {
			v = defaultMaxIterations
		} else if v > maxIterationsLimit {
			v = maxIterationsLimit
		}
		a.MaxIterations = v
	}
	if in.TimeoutMinutes != nil {
		v := *in.TimeoutMinutes
		if v <= 0 {
			v = 30
		} else if v > timeoutMinutesLimit {
			v = timeoutMinutesLimit
		}
		a.TimeoutMinutes = v
	}
	oldParallelismLimit := a.ParallelismLimit
	if oldParallelismLimit <= 0 {
		oldParallelismLimit = defaultParallelismLimit
	}
	if in.ParallelismLimit != nil {
		v := *in.ParallelismLimit
		if v <= 0 {
			v = defaultParallelismLimit
		} else if v > parallelismLimitCap {
			v = parallelismLimitCap
		}
		a.ParallelismLimit = v
	}
	applyAssignedCommentPatch(a, in)
	applyTriggerTogglePatch(a, in)
	if err := agentdom.ValidateParallelismLimit(a); err != nil {
		return nil, err
	}
	a.UpdatedAt = time.Now()

	if err := s.repo.UpdateAgent(ctx, a); err != nil {
		return nil, err
	}
	if in.AllowedProjectIDs != nil {
		if err := s.groupAccess.Change(ctx, a.ID, func() error {
			return s.repo.SetAllowedProjectIDs(ctx, a.ID, in.AllowedProjectIDs.IDs)
		}); err != nil {
			return nil, err
		}
		a.AllowedProjectIDs = in.AllowedProjectIDs.IDs
	}
	// See UpdateAgent's identical catch-up call for why.
	if a.ParallelismLimit > oldParallelismLimit {
		_, _ = s.AdvanceQueue(ctx, a.ID, a.ParallelismLimit-oldParallelismLimit)
	}
	return a, nil
}

// DeleteGlobalAgent soft-deletes a global agent and every project_members
// row referencing it, across every project it was invited into.
func (s *Service) DeleteGlobalAgent(ctx context.Context, agentID uuid.UUID) error {
	a, err := s.GetGlobalAgent(ctx, agentID)
	if err != nil {
		return err
	}
	// Snapshot affected projects before the cascade delete so their
	// member-list caches can be invalidated once membership is actually gone.
	projectIDs, err := s.repo.ListInvitedProjectIDs(ctx, a.ID)
	if err != nil {
		return err
	}
	if err := s.repo.SoftDeleteGlobalAgentCascade(ctx, a.ID); err != nil {
		return err
	}
	for _, projectID := range projectIDs {
		_ = s.projRepo.InvalidateMembersCache(ctx, projectID)
	}
	s.accessRevoked()
	return nil
}

// ListInvitedProjectIDs returns the IDs of every project a global agent
// currently has an active project_members row in.
func (s *Service) ListInvitedProjectIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error) {
	return s.repo.ListInvitedProjectIDs(ctx, agentID)
}

// generateHashedSecret returns a fresh 32 random bytes as both its hex
// plaintext and the hex SHA-256 hash of that plaintext — the shared
// generation step behind every "issue a new bridge token / MCP key" method
// below, all of which persist only the hash and return the plaintext once.
func generateHashedSecret() (plaintext, hash string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	plaintext = hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(plaintext))
	return plaintext, hex.EncodeToString(sum[:]), nil
}

// GenerateACPBridgeToken issues a new local-bridge auth token for an ACP-type
// agent, replacing any existing one. Only the token's SHA-256 hash is
// persisted (services/ai-agent hashes an incoming token the same way to
// verify it) — the plaintext is returned once here and cannot be recovered
// afterward.
func (s *Service) GenerateACPBridgeToken(ctx context.Context, projectID, agentID uuid.UUID) (string, error) {
	a, err := s.GetAgent(ctx, projectID, agentID)
	if err != nil {
		return "", err
	}
	if a.AgentType != agentdom.AgentTypeACP {
		return "", agentdom.ErrAgentTypeInvalid
	}
	plaintext, hash, err := generateHashedSecret()
	if err != nil {
		return "", fmt.Errorf("generate bridge token: %w", err)
	}
	if err := s.repo.SetACPBridgeTokenHash(ctx, agentID, hash); err != nil {
		return "", fmt.Errorf("store bridge token hash: %w", err)
	}
	return plaintext, nil
}

// GenerateGlobalACPBridgeToken is GenerateACPBridgeToken's global-agent
// sibling — identical token generation, ownership verified via
// GetGlobalAgent (AgentScope == global) instead of a projectID match.
func (s *Service) GenerateGlobalACPBridgeToken(ctx context.Context, agentID uuid.UUID) (string, error) {
	a, err := s.GetGlobalAgent(ctx, agentID)
	if err != nil {
		return "", err
	}
	if a.AgentType != agentdom.AgentTypeACP {
		return "", agentdom.ErrAgentTypeInvalid
	}
	plaintext, hash, err := generateHashedSecret()
	if err != nil {
		return "", fmt.Errorf("generate bridge token: %w", err)
	}
	if err := s.repo.SetACPBridgeTokenHash(ctx, agentID, hash); err != nil {
		return "", fmt.Errorf("store bridge token hash: %w", err)
	}
	return plaintext, nil
}

// GenerateAgentMCPKey issues a new MCP API key for an ACP-type agent,
// replacing any existing one, and returns the plaintext once — only its
// SHA-256 hash is persisted. Overwriting the hash means the previous key
// stops authenticating immediately (see AgentRepository.ReplaceAPIKeyHash).
func (s *Service) GenerateAgentMCPKey(ctx context.Context, projectID, agentID uuid.UUID) (string, error) {
	a, err := s.GetAgent(ctx, projectID, agentID)
	if err != nil {
		return "", err
	}
	if a.AgentType != agentdom.AgentTypeACP {
		return "", agentdom.ErrAgentTypeInvalid
	}
	plaintext, hash, err := generateHashedSecret()
	if err != nil {
		return "", fmt.Errorf("generate MCP API key: %w", err)
	}
	if err := s.repo.ReplaceAPIKeyHash(ctx, agentID, hash); err != nil {
		return "", fmt.Errorf("store MCP API key hash: %w", err)
	}
	return plaintext, nil
}

// GenerateGlobalAgentMCPKey is GenerateAgentMCPKey's global-agent sibling —
// ownership verified via GetGlobalAgent instead of a projectID match.
func (s *Service) GenerateGlobalAgentMCPKey(ctx context.Context, agentID uuid.UUID) (string, error) {
	a, err := s.GetGlobalAgent(ctx, agentID)
	if err != nil {
		return "", err
	}
	if a.AgentType != agentdom.AgentTypeACP {
		return "", agentdom.ErrAgentTypeInvalid
	}
	plaintext, hash, err := generateHashedSecret()
	if err != nil {
		return "", fmt.Errorf("generate MCP API key: %w", err)
	}
	if err := s.repo.ReplaceAPIKeyHash(ctx, agentID, hash); err != nil {
		return "", fmt.Errorf("store MCP API key hash: %w", err)
	}
	return plaintext, nil
}

// VerifyCLILogin probes whether a provider_cli agent's underlying CLI is
// currently authenticated inside its default environment (each CLI's own
// real status subcommand where one is confirmed to exist, a file-existence
// guess only as a last resort — see environmentdom.Service.VerifyCLIAuth's
// doc comment), and, on success, persists the verification timestamp via
// SetCLILoginVerifiedAt. Returns ErrAgentNotProviderCLI for any other
// agent_type, and ErrDefaultEnvironmentRequiredForCLIProvider if somehow
// called on a provider_cli agent with no default environment (shouldn't
// happen — CreateAgent/UpdateAgent both enforce one — but checked
// defensively rather than assumed).
func (s *Service) VerifyCLILogin(ctx context.Context, projectID, agentID uuid.UUID) (bool, error) {
	a, err := s.GetAgent(ctx, projectID, agentID)
	if err != nil {
		return false, err
	}
	if a.AgentType != agentdom.AgentTypeProviderCLI {
		return false, agentdom.ErrAgentNotProviderCLI
	}
	if a.DefaultEnvironmentID == nil || a.CLIProvider == nil {
		return false, agentdom.ErrDefaultEnvironmentRequiredForCLIProvider
	}
	if s.environmentSvc == nil {
		return false, fmt.Errorf("environment service not configured")
	}
	authenticated, err := s.environmentSvc.VerifyCLIAuth(ctx, projectID, *a.DefaultEnvironmentID, *a.CLIProvider)
	if err != nil {
		return false, err
	}
	if authenticated {
		if err := s.repo.SetCLILoginVerifiedAt(ctx, agentID, time.Now()); err != nil {
			return false, err
		}
	}
	return authenticated, nil
}

// ErrAvatarServiceRequired indicates a missing AvatarService dependency when
// an avatar-upload path is invoked.
var ErrAvatarServiceRequired = errors.New("agent svc: avatar service required")

// InitiateAvatarUpload starts an avatar upload for a project-scoped agent.
func (s *Service) InitiateAvatarUpload(ctx context.Context, projectID, agentID uuid.UUID, fileName, contentType string, fileSize int64, uploadedBy uuid.UUID) (*attachmentdom.UploadSession, error) {
	if s.avatarSvc == nil {
		return nil, ErrAvatarServiceRequired
	}
	if _, err := s.GetAgent(ctx, projectID, agentID); err != nil {
		return nil, err
	}
	return s.avatarSvc.InitiateAvatarUpload(ctx, attachmentdom.AvatarUploadInput{
		OwnerKind:   attachmentdom.AvatarOwnerAgent,
		OwnerID:     agentID,
		FileName:    fileName,
		ContentType: contentType,
		FileSize:    fileSize,
		UploadedBy:  uploadedBy,
	})
}

// CompleteAvatarUpload finishes an avatar upload for a project-scoped agent.
func (s *Service) CompleteAvatarUpload(ctx context.Context, projectID, agentID, fileID uuid.UUID) (*agentdom.Agent, error) {
	a, err := s.GetAgent(ctx, projectID, agentID)
	if err != nil {
		return nil, err
	}
	return s.completeAvatarUpload(ctx, a, fileID)
}

// RemoveAvatar clears a project-scoped agent's avatar.
func (s *Service) RemoveAvatar(ctx context.Context, projectID, agentID uuid.UUID) (*agentdom.Agent, error) {
	a, err := s.GetAgent(ctx, projectID, agentID)
	if err != nil {
		return nil, err
	}
	return s.removeAvatar(ctx, a)
}

// InitiateGlobalAvatarUpload is InitiateAvatarUpload's global-agent sibling.
func (s *Service) InitiateGlobalAvatarUpload(ctx context.Context, agentID uuid.UUID, fileName, contentType string, fileSize int64, uploadedBy uuid.UUID) (*attachmentdom.UploadSession, error) {
	if s.avatarSvc == nil {
		return nil, ErrAvatarServiceRequired
	}
	if _, err := s.GetGlobalAgent(ctx, agentID); err != nil {
		return nil, err
	}
	return s.avatarSvc.InitiateAvatarUpload(ctx, attachmentdom.AvatarUploadInput{
		OwnerKind:   attachmentdom.AvatarOwnerAgent,
		OwnerID:     agentID,
		FileName:    fileName,
		ContentType: contentType,
		FileSize:    fileSize,
		UploadedBy:  uploadedBy,
	})
}

// CompleteGlobalAvatarUpload is CompleteAvatarUpload's global-agent sibling.
func (s *Service) CompleteGlobalAvatarUpload(ctx context.Context, agentID, fileID uuid.UUID) (*agentdom.Agent, error) {
	a, err := s.GetGlobalAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	return s.completeAvatarUpload(ctx, a, fileID)
}

// RemoveGlobalAvatar is RemoveAvatar's global-agent sibling.
func (s *Service) RemoveGlobalAvatar(ctx context.Context, agentID uuid.UUID) (*agentdom.Agent, error) {
	a, err := s.GetGlobalAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	return s.removeAvatar(ctx, a)
}

// completeAvatarUpload is the shared tail of CompleteAvatarUpload and
// CompleteGlobalAvatarUpload once the agent has been loaded and its scope
// verified by the caller.
func (s *Service) completeAvatarUpload(ctx context.Context, a *agentdom.Agent, fileID uuid.UUID) (*agentdom.Agent, error) {
	if s.avatarSvc == nil {
		return nil, ErrAvatarServiceRequired
	}
	keys, err := s.avatarSvc.CompleteAvatarUpload(ctx, attachmentdom.AvatarCompleteInput{
		OwnerKind: attachmentdom.AvatarOwnerAgent,
		OwnerID:   a.ID,
		FileID:    fileID,
	})
	if err != nil {
		return nil, err
	}

	oldKey, oldThumbKey := a.AvatarKey, a.AvatarThumbKey
	a.AvatarKey = &keys.Key
	a.AvatarThumbKey = &keys.ThumbKey
	if err := s.repo.UpdateAgent(ctx, a); err != nil {
		return nil, err
	}

	s.avatarSvc.DeleteAvatarObjects(ctx, oldKey, oldThumbKey)
	return a, nil
}

// removeAvatar is the shared tail of RemoveAvatar and RemoveGlobalAvatar
// once the agent has been loaded and its scope verified by the caller.
func (s *Service) removeAvatar(ctx context.Context, a *agentdom.Agent) (*agentdom.Agent, error) {
	if s.avatarSvc == nil {
		return nil, ErrAvatarServiceRequired
	}
	oldKey, oldThumbKey := a.AvatarKey, a.AvatarThumbKey
	if oldKey == nil && oldThumbKey == nil {
		return a, nil
	}
	a.AvatarKey = nil
	a.AvatarThumbKey = nil
	if err := s.repo.UpdateAgent(ctx, a); err != nil {
		return nil, err
	}

	s.avatarSvc.DeleteAvatarObjects(ctx, oldKey, oldThumbKey)
	return a, nil
}

// requireGooseManagedAgent rejects MCP server / skill / environment
// variable mutations targeting an ACP-type agent (renamed from
// requireNonACPAgent — the name now reflects what it actually permits, not
// just what it excludes). ACP agents run entirely in the user's own local
// CLI via paca agent bridge; services/ai-agent's acp_dispatch.py never reads
// any of these tables when dispatching an ACP turn, so accepting the write
// here would silently no-op rather than have any effect — better to reject
// it outright.
//
// llm and provider_cli agents both pass this check, deliberately: an llm
// agent's skills/MCP servers are read by Goose's own native discovery;
// a provider_cli agent's are instead synced into the underlying CLI's own
// config files on every conversation attach (see
// docs/ai-agent/overview.md's provider_cli section) — Paca-side storage and
// the create/update/delete API are identical for both types, only the
// *consumer* of that configuration differs at execution time.
//
// Read (List*) operations are left permissive for every type since
// returning an empty list is harmless.
func (s *Service) requireGooseManagedAgent(ctx context.Context, agentID uuid.UUID) error {
	_, err := s.gooseManagedAgent(ctx, agentID)
	return err
}

func (s *Service) gooseManagedAgent(ctx context.Context, agentID uuid.UUID) (*agentdom.Agent, error) {
	agent, err := s.repo.FindAgentByID(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if agent.AgentType == agentdom.AgentTypeACP {
		return nil, agentdom.ErrNotSupportedForACPAgent
	}
	return agent, nil
}

// -------------------------------------------------------------------------
// MCP Servers
// -------------------------------------------------------------------------

// ListMCPServers returns all MCP servers for the given agent.
func (s *Service) ListMCPServers(ctx context.Context, agentID uuid.UUID) ([]*agentdom.AgentMCPServer, error) {
	return s.repo.ListMCPServers(ctx, agentID)
}

// AddMCPServer creates a new MCP server for the given agent.
func (s *Service) AddMCPServer(ctx context.Context, agentID uuid.UUID, in agentdom.AddMCPServerInput) (*agentdom.AgentMCPServer, error) {
	if in.Transport == "stdio" && (in.Command == nil || *in.Command == "") {
		return nil, agentdom.ErrMCPServerCommandRequired
	}
	if err := s.requireGooseManagedAgent(ctx, agentID); err != nil {
		return nil, err
	}

	now := time.Now()
	srv := &agentdom.AgentMCPServer{
		ID:         uuid.New(),
		AgentID:    agentID,
		ServerName: strings.TrimSpace(in.ServerName),
		Transport:  in.Transport,
		Command:    in.Command,
		Args:       in.Args,
		URL:        in.URL,
		Env:        in.Env,
		Headers:    in.Headers,
		IsEnabled:  true,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if srv.Args == nil {
		srv.Args = []string{}
	}
	if srv.Env == nil {
		srv.Env = map[string]string{}
	}
	if srv.Headers == nil {
		srv.Headers = map[string]string{}
	}
	var err error
	if srv.Env, err = s.sealMCPValues(srv.Env, nil); err != nil {
		return nil, err
	}
	if srv.Headers, err = s.sealMCPValues(srv.Headers, nil); err != nil {
		return nil, err
	}
	if err := s.repo.CreateMCPServer(ctx, srv); err != nil {
		return nil, err
	}
	return srv, nil
}

// UpdateMCPServer patches mutable fields of an existing MCP server.
func (s *Service) UpdateMCPServer(ctx context.Context, agentID, serverID uuid.UUID, in agentdom.UpdateMCPServerInput) (*agentdom.AgentMCPServer, error) {
	srv, err := s.repo.FindMCPServerByID(ctx, serverID)
	if err != nil {
		return nil, err
	}
	if srv.AgentID != agentID {
		return nil, agentdom.ErrMCPServerNotFound
	}
	if err := s.requireGooseManagedAgent(ctx, agentID); err != nil {
		return nil, err
	}
	if redirectsStoredMCPValues(srv, in) {
		return nil, agentdom.ErrMCPSecretsReentryRequired
	}
	if in.Command != nil {
		srv.Command = in.Command
	}
	if in.Args != nil {
		srv.Args = in.Args
	}
	if in.URL != nil {
		srv.URL = in.URL
	}
	if in.Env != nil {
		if srv.Env, err = s.sealMCPValues(in.Env, srv.Env); err != nil {
			return nil, err
		}
	}
	if in.Headers != nil {
		if srv.Headers, err = s.sealMCPValues(in.Headers, srv.Headers); err != nil {
			return nil, err
		}
	}
	if in.IsEnabled != nil {
		srv.IsEnabled = *in.IsEnabled
	}
	srv.UpdatedAt = time.Now()
	if err := s.repo.UpdateMCPServer(ctx, srv); err != nil {
		return nil, err
	}
	return srv, nil
}

// redirectsStoredMCPValues reports whether in changes where srv's stored values
// go (headers to the URL, env to the command line) while keeping any of them.
func redirectsStoredMCPValues(srv *agentdom.AgentMCPServer, in agentdom.UpdateMCPServerInput) bool {
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	if in.URL != nil && *in.URL != deref(srv.URL) && keepsStoredValue(in.Headers, srv.Headers) {
		return true
	}
	commandChanged := in.Command != nil && *in.Command != deref(srv.Command) ||
		in.Args != nil && !slices.Equal(in.Args, srv.Args)
	return commandChanged && keepsStoredValue(in.Env, srv.Env)
}

// keepsStoredValue reports whether applying updated (see sealMCPValues)
// would carry any stored value over. A nil map leaves them all in place.
func keepsStoredValue(updated, stored map[string]string) bool {
	for k, old := range stored {
		if old == "" {
			continue // an import's "must be filled" placeholder
		}
		if v, ok := updated[k]; updated == nil || ok && v == agentdom.MaskedValue {
			return true
		}
	}
	return false
}

// sealMCPValues returns updated encrypted for storage, keeping the stored value
// wherever updated holds agentdom.MaskedValue for the same name. API reads mask
// all values, so a client that sends a map back unchanged must not overwrite
// the secrets with the mask.
func (s *Service) sealMCPValues(updated, stored map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(updated))
	for k, v := range updated {
		if old, ok := stored[k]; ok && v == agentdom.MaskedValue {
			out[k] = old
			continue
		}
		sealed, err := s.encryptor.Seal(v)
		if err != nil {
			return nil, fmt.Errorf("encrypt MCP value %q: %w", k, err)
		}
		out[k] = sealed
	}
	return out, nil
}

// DeleteMCPServer removes an MCP server after verifying ownership.
func (s *Service) DeleteMCPServer(ctx context.Context, agentID, serverID uuid.UUID) error {
	srv, err := s.repo.FindMCPServerByID(ctx, serverID)
	if err != nil {
		return err
	}
	if srv.AgentID != agentID {
		return agentdom.ErrMCPServerNotFound
	}
	if err := s.requireGooseManagedAgent(ctx, agentID); err != nil {
		return err
	}
	return s.repo.DeleteMCPServer(ctx, serverID)
}

// -------------------------------------------------------------------------
// Skills
// -------------------------------------------------------------------------

// ListSkills returns all skills for the given agent.
func (s *Service) ListSkills(ctx context.Context, agentID uuid.UUID) ([]*agentdom.AgentSkill, error) {
	return s.repo.ListSkills(ctx, agentID)
}

// AddSkill creates a new skill for the given agent.
func (s *Service) AddSkill(ctx context.Context, agentID uuid.UUID, in agentdom.AddSkillInput) (*agentdom.AgentSkill, error) {
	name := strings.TrimSpace(in.SkillName)
	if err := agentdom.ValidateSkillName(name); err != nil {
		return nil, err
	}
	if err := s.requireGooseManagedAgent(ctx, agentID); err != nil {
		return nil, err
	}
	now := time.Now()
	skill := &agentdom.AgentSkill{
		ID:           uuid.New(),
		AgentID:      agentID,
		SkillName:    name,
		SkillSource:  in.SkillSource,
		SkillContent: in.SkillContent,
		SourceURL:    in.SourceURL,
		Triggers:     in.Triggers,
		IsEnabled:    true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if skill.Triggers == nil {
		skill.Triggers = []string{}
	}
	if err := s.repo.CreateSkill(ctx, skill); err != nil {
		return nil, err
	}
	return skill, nil
}

// UpdateSkill patches mutable fields of an existing skill.
func (s *Service) UpdateSkill(ctx context.Context, agentID, skillID uuid.UUID, in agentdom.UpdateSkillInput) (*agentdom.AgentSkill, error) {
	skill, err := s.repo.FindSkillByID(ctx, skillID)
	if err != nil {
		return nil, err
	}
	if skill.AgentID != agentID {
		return nil, agentdom.ErrSkillNotFound
	}
	if err := s.requireGooseManagedAgent(ctx, agentID); err != nil {
		return nil, err
	}
	if in.SkillContent != nil {
		skill.SkillContent = *in.SkillContent
	}
	if in.Triggers != nil {
		skill.Triggers = in.Triggers
	}
	if in.IsEnabled != nil {
		skill.IsEnabled = *in.IsEnabled
	}
	skill.UpdatedAt = time.Now()
	if err := s.repo.UpdateSkill(ctx, skill); err != nil {
		return nil, err
	}
	return skill, nil
}

// DeleteSkill removes a skill after verifying ownership.
func (s *Service) DeleteSkill(ctx context.Context, agentID, skillID uuid.UUID) error {
	skill, err := s.repo.FindSkillByID(ctx, skillID)
	if err != nil {
		return err
	}
	if skill.AgentID != agentID {
		return agentdom.ErrSkillNotFound
	}
	if err := s.requireGooseManagedAgent(ctx, agentID); err != nil {
		return err
	}
	return s.repo.DeleteSkill(ctx, skillID)
}

// -------------------------------------------------------------------------
// Environment Variables
// -------------------------------------------------------------------------

// ListEnvVars returns all secret environment variables for the given agent.
func (s *Service) ListEnvVars(ctx context.Context, agentID uuid.UUID) ([]*agentdom.AgentEnvironmentVariable, error) {
	return s.repo.ListEnvVars(ctx, agentID)
}

// AddEnvVar creates a new secret environment variable for the given agent.
func (s *Service) AddEnvVar(ctx context.Context, agentID uuid.UUID, in agentdom.AddEnvVarInput) (*agentdom.AgentEnvironmentVariable, error) {
	key := strings.TrimSpace(in.Key)
	if err := agentdom.ValidateEnvVarKey(key); err != nil {
		return nil, err
	}
	agent, err := s.gooseManagedAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if err := checkEnvVarDestination(agent, key); err != nil {
		return nil, err
	}
	if existing, err := s.repo.FindEnvVarByKey(ctx, agentID, key); err == nil && existing != nil {
		return nil, agentdom.ErrEnvVarKeyTaken
	}
	encryptedValue, err := s.encryptKey(in.Value)
	if err != nil {
		return nil, fmt.Errorf("encrypt environment variable value: %w", err)
	}
	now := time.Now()
	v := &agentdom.AgentEnvironmentVariable{
		ID:             uuid.New(),
		AgentID:        agentID,
		Key:            key,
		EncryptedValue: encryptedValue,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.repo.CreateEnvVar(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

// UpdateEnvVar replaces the value of an existing environment variable.
func (s *Service) UpdateEnvVar(ctx context.Context, agentID, envVarID uuid.UUID, in agentdom.UpdateEnvVarInput) (*agentdom.AgentEnvironmentVariable, error) {
	v, err := s.repo.FindEnvVarByID(ctx, envVarID)
	if err != nil {
		return nil, err
	}
	if v.AgentID != agentID {
		return nil, agentdom.ErrEnvVarNotFound
	}
	agent, err := s.gooseManagedAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if err := checkEnvVarDestination(agent, v.Key); err != nil {
		return nil, err
	}
	encryptedValue, err := s.encryptKey(in.Value)
	if err != nil {
		return nil, fmt.Errorf("encrypt environment variable value: %w", err)
	}
	v.EncryptedValue = encryptedValue
	v.UpdatedAt = time.Now()
	if err := s.repo.UpdateEnvVar(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

// DeleteEnvVar removes an environment variable after verifying ownership.
func (s *Service) DeleteEnvVar(ctx context.Context, agentID, envVarID uuid.UUID) error {
	v, err := s.repo.FindEnvVarByID(ctx, envVarID)
	if err != nil {
		return err
	}
	if v.AgentID != agentID {
		return agentdom.ErrEnvVarNotFound
	}
	if err := s.requireGooseManagedAgent(ctx, agentID); err != nil {
		return err
	}
	return s.repo.DeleteEnvVar(ctx, envVarID)
}

// -------------------------------------------------------------------------
// Hooks
// -------------------------------------------------------------------------

// requireLLMHookAgent verifies the agent exists and can own hooks. Local ACP
// agents are unsupported; provider_cli is rejected until it gets its own
// blocking seam because GOOSE_MODE=auto never emits permission requests.
func (s *Service) requireLLMHookAgent(ctx context.Context, agentID uuid.UUID) (*agentdom.Agent, error) {
	agent, err := s.repo.FindAgentByID(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if agent.AgentType != agentdom.AgentTypeLLM {
		return nil, agentdom.ErrHookNotSupportedForAgentType
	}
	return agent, nil
}

// ListHooks returns all hooks for the given agent.
func (s *Service) ListHooks(ctx context.Context, agentID uuid.UUID) ([]*agentdom.AgentHook, error) {
	return s.repo.ListHooks(ctx, agentID)
}

// AddHook creates a new hook for the given llm agent.
func (s *Service) AddHook(ctx context.Context, agentID uuid.UUID, in agentdom.AddHookInput) (*agentdom.AgentHook, error) {
	if _, err := s.requireLLMHookAgent(ctx, agentID); err != nil {
		return nil, err
	}
	event := strings.TrimSpace(in.Event)
	timeout := agentdom.DefaultHookTimeoutSeconds
	if in.TimeoutSeconds != nil {
		timeout = *in.TimeoutSeconds
	}
	blocking := event == agentdom.HookEventToolCallBefore
	if in.Blocking != nil {
		blocking = *in.Blocking
	}
	onError := strings.TrimSpace(in.OnError)
	if onError == "" {
		onError = agentdom.HookOnErrorOpen
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	position := 0
	if in.Position != nil {
		position = *in.Position
	}
	now := time.Now()
	hook := &agentdom.AgentHook{
		ID:             uuid.New(),
		AgentID:        agentID,
		Event:          event,
		Matcher:        strings.TrimSpace(in.Matcher),
		Command:        strings.TrimSpace(in.Command),
		TimeoutSeconds: timeout,
		Blocking:       blocking,
		OnError:        onError,
		Enabled:        enabled,
		Position:       position,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := agentdom.ValidateHook(hook); err != nil {
		return nil, err
	}
	if err := s.repo.CreateHook(ctx, hook); err != nil {
		return nil, err
	}
	return hook, nil
}

// UpdateHook patches mutable fields of an existing hook.
func (s *Service) UpdateHook(ctx context.Context, agentID, hookID uuid.UUID, in agentdom.UpdateHookInput) (*agentdom.AgentHook, error) {
	hook, err := s.repo.FindHookByID(ctx, hookID)
	if err != nil {
		return nil, err
	}
	if hook.AgentID != agentID {
		return nil, agentdom.ErrHookNotFound
	}
	if _, err := s.requireLLMHookAgent(ctx, agentID); err != nil {
		return nil, err
	}
	if in.Event != nil {
		hook.Event = strings.TrimSpace(*in.Event)
		if in.Blocking == nil {
			hook.Blocking = hook.Event == agentdom.HookEventToolCallBefore
		}
	}
	if in.Matcher != nil {
		hook.Matcher = strings.TrimSpace(*in.Matcher)
	}
	if in.Command != nil {
		hook.Command = strings.TrimSpace(*in.Command)
	}
	if in.TimeoutSeconds != nil {
		hook.TimeoutSeconds = *in.TimeoutSeconds
	}
	if in.Blocking != nil {
		hook.Blocking = *in.Blocking
	}
	if in.OnError != nil {
		hook.OnError = strings.TrimSpace(*in.OnError)
	}
	if in.Enabled != nil {
		hook.Enabled = *in.Enabled
	}
	if in.Position != nil {
		hook.Position = *in.Position
	}
	if err := agentdom.ValidateHook(hook); err != nil {
		return nil, err
	}
	hook.UpdatedAt = time.Now()
	if err := s.repo.UpdateHook(ctx, hook); err != nil {
		return nil, err
	}
	return hook, nil
}

// DeleteHook removes a hook after verifying ownership.
func (s *Service) DeleteHook(ctx context.Context, agentID, hookID uuid.UUID) error {
	hook, err := s.repo.FindHookByID(ctx, hookID)
	if err != nil {
		return err
	}
	if hook.AgentID != agentID {
		return agentdom.ErrHookNotFound
	}
	if _, err := s.requireLLMHookAgent(ctx, agentID); err != nil {
		return err
	}
	return s.repo.DeleteHook(ctx, hookID)
}

// -------------------------------------------------------------------------
// Conversations
// -------------------------------------------------------------------------

// ListConversations returns a page of conversations matching the filter.
func (s *Service) ListConversations(ctx context.Context, in agentdom.ListConversationsFilter, limit int) ([]*agentdom.AgentConversation, bool, error) {
	return s.repo.ListConversations(ctx, in, limit)
}

// GetConversation returns a single conversation after verifying project
// ownership and, for owner-private conversations, chat-session ownership.
func (s *Service) GetConversation(ctx context.Context, projectID, conversationID, memberID uuid.UUID) (*agentdom.AgentConversation, error) {
	c, err := s.repo.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	// A soft-deleted conversation is gone as far as any user-facing read is
	// concerned — see SoftDeleteConversation's doc comment for why the
	// underlying row is kept instead of hard-deleted. Deliberately checked
	// here (not by filtering FindConversationByID's own SQL), since
	// worker.AgentQueueConsumer's internal lookup on that same method must
	// keep resolving a just-deleted row.
	if c.DeletedAt != nil {
		return nil, agentdom.ErrConversationNotFound
	}
	if c.ProjectID != projectID {
		return nil, agentdom.ErrConversationNotFound
	}
	if err := s.authorizeConversationAccess(ctx, c, memberID); err != nil {
		return nil, err
	}
	return c, nil
}

// GetConversationForAgent implements agentdom.Service.GetConversationForAgent
// — see its doc comment. Whether the calling agent may read conversations at
// all is decided by the router's conversations:read gate on the agent API
// routes, from the agent account the API key proves; this only applies the
// data rules that gate can't see.
func (s *Service) GetConversationForAgent(ctx context.Context, conversationID, callerAgentID uuid.UUID) (*agentdom.AgentConversation, error) {
	target, err := s.repo.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	// A soft-deleted conversation is gone (deleting one stops it first, so
	// there is no live turn left to keep readable).
	if target.DeletedAt != nil {
		return nil, agentdom.ErrConversationNotFound
	}
	// An owner-private chat belongs to the one chat-session member who owns it.
	// An agent has no member identity, and the same agent can be chatting with
	// many members at once, so nothing the agent sends can show that the human
	// it is acting for is that owner: never reachable through this path, the
	// agent's own chats included, however the permission is granted.
	if target.Audience == agentdom.AudienceOwnerPrivate {
		return nil, agentdom.ErrConversationNotFound
	}
	return target, nil
}

// authorizeConversationAccess fails closed (ErrConversationNotFound) when a
// project-scoped owner-private conversation is not owned by memberID.
// project-shared conversations are readable by any project member, whose
// membership is already enforced by the router's project-scope middleware.
// A memberID of uuid.Nil (no human context) only reaches project-shared
// conversations: what protects an owner-private conversation from a nil
// caller is the session-ownership comparison below, since session.MemberID is
// always a real project_members.id, which uuid.Nil can never equal.
func (s *Service) authorizeConversationAccess(ctx context.Context, c *agentdom.AgentConversation, memberID uuid.UUID) error {
	if c.Audience != agentdom.AudienceOwnerPrivate {
		return nil
	}
	// A project-scoped owner-private conversation is always session-backed
	// (global chat has project_id IS NULL and never reaches this path), so the
	// owner is the chat session's member, not triggered_by_member_id (which a
	// pre-fix cross-member send could have pointed at a different member).
	if c.ChatSessionID == nil {
		return agentdom.ErrConversationNotFound
	}
	session, err := s.repo.FindChatSessionByID(ctx, *c.ChatSessionID)
	if err != nil || session.MemberID != memberID {
		return agentdom.ErrConversationNotFound
	}
	return nil
}

// ListConversationEvents returns one keyset-paginated window of events for a
// conversation (see agentdom.ConversationEventWindow), plus its total count.
func (s *Service) ListConversationEvents(ctx context.Context, conversationID uuid.UUID, window agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
	return s.repo.ListConversationEvents(ctx, conversationID, window)
}

// StopConversation stops a conversation that is not already finished.
//
// Unlike every other terminal-status transition (finished/failed, and a
// paused-chat "stopped"), this one is decided and written here rather than
// by ai-agent's own turn-end logic — ai-agent's _post_turn_status
// deliberately no-ops on a full-teardown stop since this call already owns
// the write. That means this is also the only place that can durably notify
// worker.AutomationConsumer (via StreamAgentConversationStatus) that a
// trigger_ai_agent-started conversation it might be waiting on just reached
// a terminal status — ai-agent has no turn-end hook to do it from here,
// since the stop can land while no turn is even in flight.
func (s *Service) StopConversation(ctx context.Context, projectID, conversationID, memberID uuid.UUID) error {
	c, err := s.GetConversation(ctx, projectID, conversationID, memberID)
	if err != nil {
		return err
	}
	return s.stopConversation(ctx, c, projectID)
}

// stopConversation is StopConversation/StopGlobalConversation's shared
// body, factored out so DeleteConversation/DeleteGlobalConversation's
// auto-stop-then-delete step (a still-active conversation is stopped first,
// then deleted, as one user-facing action) can reuse it against an
// already-fetched/authorized c instead of re-running GetConversation.
// projectID is uuid.Nil for a global conversation — StopGlobalConversation's
// stop-trigger payload never carried a project_id key, unlike
// StopConversation's, which always did.
func (s *Service) stopConversation(ctx context.Context, c *agentdom.AgentConversation, projectID uuid.UUID) error {
	if agentdom.ConversationStatus(c.Status).IsTerminal() {
		return agentdom.ErrConversationAlreadyStopped
	}
	if err := s.repo.UpdateConversationStatus(ctx, c.ID, string(agentdom.ConversationStatusStopped)); err != nil {
		return err
	}
	// If this conversation was still sitting in the parallelism backlog
	// (agent_pending_triggers — see PendingTrigger's doc comment), remove
	// its row so AdvanceQueue can never dequeue and dispatch it after it's
	// already been marked stopped. wasQueued is false when it had already
	// been dispatched (no pending-trigger row to begin with) — agent-runner
	// was never told about a conversation this never reached, so there's
	// nothing there to interrupt.
	wasQueued, _ := s.repo.DeletePendingTriggerByConversationID(ctx, c.ID)
	// Best-effort: a failure here shouldn't fail the stop itself (the
	// conversation is already marked stopped and agent-runner is about to
	// be told to tear it down) — same posture as
	// sprintsvc.publishSprintActivity. A graph walk genuinely left waiting
	// on this conversation stays paused until the automation is
	// edited/deactivated; there's no separate timeout/reaper for a pending
	// wait today.
	if s.publisher != nil {
		_ = s.publisher.AppendFlat(ctx, events.StreamAgentConversationStatus, map[string]any{
			"conversation_id": c.ID.String(),
			"status":          string(agentdom.ConversationStatusStopped),
		})
		s.publishConversationRealtime(ctx, c, events.TopicAgentConversationStopped)
	}
	if wasQueued {
		return nil
	}
	payload := map[string]any{"conversation_id": c.ID.String()}
	if projectID != uuid.Nil {
		payload["project_id"] = projectID.String()
	}
	return s.publishTrigger(ctx, events.TopicAgentStop, payload)
}

// publishConversationRealtime sends the same realtime conversation event
// agent-runner publishes for terminal transitions. Used by server-side state
// changes (currently user stop) that already wrote the durable status first,
// so the runner's conditional StopRunningConversation does not need to write
// or publish a second contradictory terminal status.
func (s *Service) publishConversationRealtime(ctx context.Context, c *agentdom.AgentConversation, topic string) {
	if s.publisher == nil {
		return
	}
	payload := map[string]any{"conversation_id": c.ID.String()}
	if c.ProjectID != uuid.Nil {
		payload["project_id"] = c.ProjectID.String()
	}
	if c.ActorAccountID != nil {
		payload["actor_account_id"] = c.ActorAccountID.String()
	}
	events.PublishRealtime(ctx, s.publisher, events.Event{
		Topic:     topic,
		ProjectID: c.ProjectID,
		Payload:   payload,
	})
}

// UpdateConversationTitle implements agentdom.Service.UpdateConversationTitle.
func (s *Service) UpdateConversationTitle(ctx context.Context, projectID, conversationID, memberID uuid.UUID, title string) (*agentdom.AgentConversation, error) {
	if _, err := s.GetConversation(ctx, projectID, conversationID, memberID); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateConversationTitle(ctx, conversationID, title); err != nil {
		return nil, err
	}
	return s.repo.FindConversationByID(ctx, conversationID)
}

// DeleteConversation implements agentdom.Service.DeleteConversation.
func (s *Service) DeleteConversation(ctx context.Context, projectID, conversationID, memberID uuid.UUID) error {
	c, err := s.GetConversation(ctx, projectID, conversationID, memberID)
	if err != nil {
		return err
	}
	if !agentdom.ConversationStatus(c.Status).IsTerminal() {
		if err := s.stopConversation(ctx, c, projectID); err != nil {
			return err
		}
	}
	return s.repo.SoftDeleteConversation(ctx, conversationID)
}

// PauseConversation interrupts a conversation's in-flight turn without
// touching its sandbox — it goes back to "paused" once ai-agent processes
// the interrupt. No DB write here: ai-agent's run_conversation writes the
// resulting status itself once the turn actually pauses.
func (s *Service) PauseConversation(ctx context.Context, projectID, conversationID, memberID uuid.UUID) error {
	c, err := s.GetConversation(ctx, projectID, conversationID, memberID)
	if err != nil {
		return err
	}
	if agentdom.ConversationStatus(c.Status) != agentdom.ConversationStatusRunning {
		return agentdom.ErrConversationNotRunning
	}
	return s.publishTrigger(ctx, events.TopicAgentPause, map[string]any{
		"conversation_id": conversationID.String(),
		"project_id":      projectID.String(),
	})
}

// AnswerPermissionRequest implements agentdom.Service.AnswerPermissionRequest.
func (s *Service) AnswerPermissionRequest(ctx context.Context, projectID, conversationID, memberID uuid.UUID, requestID, optionID string) error {
	c, err := s.GetConversation(ctx, projectID, conversationID, memberID)
	if err != nil {
		return err
	}
	return s.answerPermissionRequest(ctx, c, requestID, optionID, map[string]any{
		"project_id":  projectID.String(),
		"answered_by": memberID.String(),
	})
}

// answerPermissionRequest is AnswerPermissionRequest's and
// AnswerGlobalPermissionRequest's shared body, on a conversation the caller may
// act on. Nothing is written here: only the bridge knows whether the agent is
// still waiting, so of two people answering at once it takes the first.
func (s *Service) answerPermissionRequest(ctx context.Context, c *agentdom.AgentConversation, requestID, optionID string, payload map[string]any) error {
	req, err := s.repo.FindPermissionRequest(ctx, c.ID, requestID)
	if err != nil {
		return err
	}
	if err := req.CheckAnswer(optionID); err != nil {
		return err
	}
	// A turn that ended without its bridge left the request open.
	if agentdom.ConversationStatus(c.Status) != agentdom.ConversationStatusRunning {
		return agentdom.ErrConversationNotRunning
	}
	payload["conversation_id"] = c.ID.String()
	payload["request_id"] = requestID
	payload["option_id"] = optionID
	return s.publishTrigger(ctx, events.TopicAgentPermissionAnswer, payload)
}

// Heartbeat refreshes a chat conversation's idle timer. Fires on a ~30s
// interval per open browser tab (see apps/web) — deliberately does not touch
// Postgres; ai-agent cross-checks project_id in-memory before honoring it
// (see worker._handle_control in services/ai-agent). GetConversation is
// still called here so the API layer itself enforces project ownership,
// rather than resting the whole authorization boundary on ai-agent's
// in-memory check.
func (s *Service) Heartbeat(ctx context.Context, projectID, conversationID, memberID uuid.UUID) error {
	if _, err := s.GetConversation(ctx, projectID, conversationID, memberID); err != nil {
		return err
	}
	return s.publishTrigger(ctx, events.TopicAgentHeartbeat, map[string]any{
		"conversation_id": conversationID.String(),
		"project_id":      projectID.String(),
	})
}

// SendConversationMessage publishes a chat message to an active conversation.
//
// ACP-type agents, and any conversation attached to a static environment,
// route through resumeConversationMessage instead: unlike an ordinary LLM
// agent's ephemeral sandbox (where a follow-up message only ever makes
// sense while a turn is actually running — its sandbox is gone for good
// once the turn ends), an ACP agent's local bridge daemon keeps a
// conversation alive by conversation_id regardless of which trigger type
// started it (task_assigned, comment_mention, description_write,
// automation_message — not just chat_message), and a static environment's
// container/Pod likewise outlives any one conversation's status (see
// docker.Manager.StopEnvironment's doc comment) — so either can always be
// resumed here too, from any status, not just chat_message ones —
// mirroring SendChatMessage's own terminal-status resume carve-out for
// chat sessions.
//
// onBusy ("" | agentdom.OnBusyQueue | agentdom.OnBusyForce) only matters on
// that resume path — see resumeConversationMessage's doc comment — since
// the plain running-conversation branch below never has a capacity
// decision to make (it requires the conversation to already be running).
func (s *Service) SendConversationMessage(ctx context.Context, projectID, conversationID uuid.UUID, message string, memberID uuid.UUID, contextItems []agentdom.ContextItemRef, onBusy string) error {
	if err := validateOnBusy(onBusy); err != nil {
		return err
	}
	c, err := s.GetConversation(ctx, projectID, conversationID, memberID)
	if err != nil {
		return err
	}

	agent, err := s.GetAgent(ctx, projectID, c.AgentID)
	if err != nil {
		return err
	}
	if !agent.AllowsProject(projectID) {
		return agentdom.ErrProjectNotAllowed
	}
	if agent.AgentType == agentdom.AgentTypeACP || c.EnvironmentID != nil {
		return s.resumeConversationMessage(ctx, projectID, c, message, memberID, contextItems, onBusy)
	}

	if agentdom.ConversationStatus(c.Status) != agentdom.ConversationStatusRunning {
		return agentdom.ErrConversationNotRunning
	}
	payload := map[string]any{
		"conversation_id": conversationID.String(),
		"project_id":      projectID.String(),
		"message":         message,
		"member_id":       memberID.String(),
	}
	if len(contextItems) > 0 {
		b, _ := json.Marshal(contextItems)
		payload["context_items"] = string(b)
	}
	return s.publishTrigger(ctx, events.TopicAgentChatMessage, payload)
}

// resumeConversationMessage resumes a conversation of any trigger type from
// any status other than running/queued (busy), so it can be continued from
// the chat box instead of being stuck once its first turn ends — used for
// ACP-type agents (see SendConversationMessage's own doc comment) and for
// any conversation attached to a static environment.
//
// This is "starting a turn" exactly as much as any other dispatch in this
// file — an env-attached conversation resumed here shares its working
// directory with every other conversation in the same folder just like a
// freshly created one does — so it runs the same checkDispatchCapacity
// decision SendChatMessage's own paused/terminal resume branches do, and
// for the same reason: without it, ACP/environment-backed agents (forced
// to ParallelismLimit=1 by requiresSerialDispatch) could have a reply-in-
// place resume race a second concurrent turn straight past that limit. See
// onBusy's own doc comment (agentdom.OnBusyQueue) for "" | queue | force.
func (s *Service) resumeConversationMessage(ctx context.Context, projectID uuid.UUID, c *agentdom.AgentConversation, message string, memberID uuid.UUID, contextItems []agentdom.ContextItemRef, onBusy string) error {
	status := agentdom.ConversationStatus(c.Status)
	if status == agentdom.ConversationStatusRunning || status == agentdom.ConversationStatusQueued {
		// Still mid-turn (or not yet picked up by the worker) — reject
		// instead of dispatching a second start_turn/attach on top of one
		// that hasn't finished: for ACP, ConversationRunner.start_turn's
		// own "still running" guard would report the *in-flight* turn as
		// failed, not queue this message behind it; for an
		// environment-backed conversation, a concurrent turn is already
		// attached to the same goose serve session.
		return agentdom.ErrConversationBusy
	}

	// Validate the environment/folder still resolves *before* the capacity
	// check/claim below moves status off of its current terminal/paused
	// value — a claim that then failed validation would otherwise be stuck
	// there with no rollback (mirrors SendChatMessage's own early-validate-
	// before-claim comment; the later resolveWorkdirForConversation call
	// below, which builds the actual trigger payload, is a cheap, harmless
	// duplicate read on this now-validated path).
	if c.EnvironmentID != nil {
		if _, _, err := s.resolveWorkdirForConversation(ctx, projectID, c); err != nil {
			return err
		}
	}

	// Decide dispatchNow *before* claiming, same ordering SendChatMessage's
	// resume branches use — an "ask" rejection must leave c untouched at
	// its current status rather than stuck mid-claim. c's own
	// EnvironmentID/EnvironmentFolderID feed the folder half: resuming in
	// place still occupies that folder as far as another conversation
	// sharing it is concerned.
	dispatchNow, err := s.checkDispatchCapacity(ctx, c.AgentID, c.EnvironmentID, c.EnvironmentFolderID, onBusy)
	if err != nil {
		return err
	}
	targetStatus := string(agentdom.ConversationStatusRunning)
	if !dispatchNow {
		targetStatus = string(agentdom.ConversationStatusQueued)
	}

	// Claim atomically so two concurrent replies can't both win and
	// double-publish a resume trigger for the same conversation_id — same
	// race guard as SendChatMessage's resume paths.
	claimed, err := s.repo.ClaimConversationStatus(ctx, c.ID, string(status), targetStatus)
	if err != nil {
		return err
	}
	if !claimed {
		return agentdom.ErrConversationBusy
	}

	// Re-resolve into a live (environmentID, workdir) pair for the trigger
	// payload — needed on every resume, not just the first (see
	// resolveWorkdirForConversation's doc comment). nil for an ACP
	// conversation (c.EnvironmentID is always nil there — ACP sandboxing is
	// owned by the user's own local client, not agent-runner).
	envID, workdir, err := s.resolveWorkdirForConversation(ctx, projectID, c)
	if err != nil {
		return err
	}

	payload := map[string]any{
		"conversation_id": c.ID.String(),
		"project_id":      c.ProjectID.String(),
		"agent_id":        c.AgentID.String(),
		"trigger_type":    c.TriggerType,
		"actor_member_id": memberID.String(),
		"message":         message,
		"repo_plugin_ids": strings.Join(s.gatherRepoPluginIDs(ctx), ","),
	}
	// The bridge finds the agent session by task_id (see sessionKeyFor in
	// apps/cli), so a resume must name the same task as the first turn.
	if c.TaskID != nil {
		payload["task_id"] = c.TaskID.String()
	}
	if c.CommentID != nil {
		payload["comment_id"] = c.CommentID.String()
	}
	if envID != nil {
		payload["environment_id"] = envID.String()
		payload["workdir"] = workdir
	}
	if len(contextItems) > 0 {
		b, _ := json.Marshal(contextItems)
		payload["context_items"] = string(b)
	}
	// needsClaim=false: already claimed atomically above, straight to
	// targetStatus — never left at "queued" without a pending-trigger row
	// the way a freshly-created conversation would be.
	return s.deliverTrigger(ctx, c.AgentID, c.ID, dispatchNow, false, events.TopicAgentChatMessage, payload, c.EnvironmentID, c.EnvironmentFolderID)
}

// -------------------------------------------------------------------------
// Global Conversations (ProjectID == uuid.Nil) — siblings of the
// Conversations methods above, scoped to "no project" instead of a given
// projectID, with the actor identified by ActorAccountID instead of a
// project_members.id. Global-chat conversations never gather repo/PR tools
// (repo_plugin_ids is omitted from their trigger payloads) — repository
// access is inherently project-shaped and out of scope for a conversation
// with no project context.
// -------------------------------------------------------------------------

// ListGlobalConversations returns a page of the caller's own global-chat
// conversations matching the filter. GlobalOnly and ActorAccountID are forced
// server-side — a caller can never list another user's global conversations
// by passing a different actor, unlike the project-scoped listing which is
// visible to the whole project team.
func (s *Service) ListGlobalConversations(ctx context.Context, actorAccountID uuid.UUID, in agentdom.ListConversationsFilter, limit int) ([]*agentdom.AgentConversation, bool, error) {
	in.GlobalOnly = true
	in.ProjectID = nil
	in.ActorAccountID = &actorAccountID
	return s.repo.ListConversations(ctx, in, limit)
}

// GetGlobalConversation returns a single conversation after verifying it is
// both a global-chat conversation (ProjectID == uuid.Nil) AND owned by
// actorAccountID — the global-chat equivalent of GetConversation's projectID
// ownership check. The route's gate only decides which agents a caller may
// chat with: without the actor check, anyone allowed to chat with the same
// agent could read, control, or inject messages into another user's
// global-chat conversation simply by knowing its ID.
func (s *Service) GetGlobalConversation(ctx context.Context, conversationID, actorAccountID uuid.UUID) (*agentdom.AgentConversation, error) {
	c, err := s.repo.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	// See GetConversation's identical check for why this is enforced here
	// rather than in FindConversationByID's own SQL.
	if c.DeletedAt != nil {
		return nil, agentdom.ErrConversationNotFound
	}
	if c.ProjectID != uuid.Nil || c.ActorAccountID == nil || *c.ActorAccountID != actorAccountID {
		return nil, agentdom.ErrConversationNotFound
	}
	return c, nil
}

// StopGlobalConversation stops a global conversation that is not already finished.
func (s *Service) StopGlobalConversation(ctx context.Context, conversationID, actorAccountID uuid.UUID) error {
	c, err := s.GetGlobalConversation(ctx, conversationID, actorAccountID)
	if err != nil {
		return err
	}
	// See stopConversation's doc comment — a global-chat conversation can be
	// queued behind a busy global agent too, and AdvanceQueue needs the
	// StreamAgentConversationStatus publish there to ever learn this
	// agent's slot just freed. uuid.Nil omits project_id from the
	// stop-trigger payload, matching this method's behavior before it was
	// factored out.
	return s.stopConversation(ctx, c, uuid.Nil)
}

// UpdateGlobalConversationTitle implements
// agentdom.Service.UpdateGlobalConversationTitle.
func (s *Service) UpdateGlobalConversationTitle(ctx context.Context, conversationID, actorAccountID uuid.UUID, title string) (*agentdom.AgentConversation, error) {
	if _, err := s.GetGlobalConversation(ctx, conversationID, actorAccountID); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateConversationTitle(ctx, conversationID, title); err != nil {
		return nil, err
	}
	return s.repo.FindConversationByID(ctx, conversationID)
}

// DeleteGlobalConversation implements agentdom.Service.DeleteGlobalConversation.
func (s *Service) DeleteGlobalConversation(ctx context.Context, conversationID, actorAccountID uuid.UUID) error {
	c, err := s.GetGlobalConversation(ctx, conversationID, actorAccountID)
	if err != nil {
		return err
	}
	if !agentdom.ConversationStatus(c.Status).IsTerminal() {
		if err := s.stopConversation(ctx, c, uuid.Nil); err != nil {
			return err
		}
	}
	return s.repo.SoftDeleteConversation(ctx, conversationID)
}

// PauseGlobalConversation interrupts a global conversation's in-flight turn.
func (s *Service) PauseGlobalConversation(ctx context.Context, conversationID, actorAccountID uuid.UUID) error {
	c, err := s.GetGlobalConversation(ctx, conversationID, actorAccountID)
	if err != nil {
		return err
	}
	if agentdom.ConversationStatus(c.Status) != agentdom.ConversationStatusRunning {
		return agentdom.ErrConversationNotRunning
	}
	return s.publishTrigger(ctx, events.TopicAgentPause, map[string]any{
		"conversation_id": conversationID.String(),
	})
}

// AnswerGlobalPermissionRequest implements agentdom.Service.AnswerGlobalPermissionRequest.
func (s *Service) AnswerGlobalPermissionRequest(ctx context.Context, conversationID, actorAccountID uuid.UUID, requestID, optionID string) error {
	c, err := s.GetGlobalConversation(ctx, conversationID, actorAccountID)
	if err != nil {
		return err
	}
	return s.answerPermissionRequest(ctx, c, requestID, optionID, map[string]any{})
}

// GlobalHeartbeat refreshes a global conversation's idle timer.
func (s *Service) GlobalHeartbeat(ctx context.Context, conversationID, actorAccountID uuid.UUID) error {
	if _, err := s.GetGlobalConversation(ctx, conversationID, actorAccountID); err != nil {
		return err
	}
	return s.publishTrigger(ctx, events.TopicAgentHeartbeat, map[string]any{
		"conversation_id": conversationID.String(),
	})
}

// SendGlobalConversationMessage publishes a chat message to an active global conversation.
func (s *Service) SendGlobalConversationMessage(ctx context.Context, conversationID uuid.UUID, message string, actorAccountID uuid.UUID, contextItems []agentdom.ContextItemRef, onBusy string) error {
	if err := validateOnBusy(onBusy); err != nil {
		return err
	}
	c, err := s.GetGlobalConversation(ctx, conversationID, actorAccountID)
	if err != nil {
		return err
	}

	agent, err := s.repo.FindAgentByID(ctx, c.AgentID)
	if err != nil {
		return err
	}
	if agent.AgentType == agentdom.AgentTypeACP {
		return s.sendACPGlobalConversationMessage(ctx, c, message, actorAccountID, contextItems, onBusy)
	}

	if agentdom.ConversationStatus(c.Status) != agentdom.ConversationStatusRunning {
		return agentdom.ErrConversationNotRunning
	}
	payload := map[string]any{
		"conversation_id":  conversationID.String(),
		"agent_id":         c.AgentID.String(),
		"message":          message,
		"actor_account_id": actorAccountID.String(),
	}
	if len(contextItems) > 0 {
		b, _ := json.Marshal(contextItems)
		payload["context_items"] = string(b)
	}
	return s.publishTrigger(ctx, events.TopicAgentChatMessage, payload)
}

// sendACPGlobalConversationMessage is resumeConversationMessage's
// global-chat, ACP-only sibling — see that function's doc comment for why
// ACP conversations can always be resumed regardless of trigger type or
// terminal status, and for why this resume path needs its own capacity
// check the same way. No environment carve-out here, unlike
// resumeConversationMessage: a global-scope agent can never have a default
// environment (see agentdom.Agent.DefaultEnvironmentID's doc comment), so
// a global conversation's EnvironmentID is always nil and only the
// agent-level check (checkParallelismCapacity, not checkDispatchCapacity)
// applies.
func (s *Service) sendACPGlobalConversationMessage(ctx context.Context, c *agentdom.AgentConversation, message string, actorAccountID uuid.UUID, contextItems []agentdom.ContextItemRef, onBusy string) error {
	status := agentdom.ConversationStatus(c.Status)
	if status == agentdom.ConversationStatusRunning || status == agentdom.ConversationStatusQueued {
		return agentdom.ErrConversationBusy
	}

	dispatchNow, err := s.checkParallelismCapacity(ctx, c.AgentID, onBusy)
	if err != nil {
		return err
	}
	targetStatus := string(agentdom.ConversationStatusRunning)
	if !dispatchNow {
		targetStatus = string(agentdom.ConversationStatusQueued)
	}

	claimed, err := s.repo.ClaimConversationStatus(ctx, c.ID, string(status), targetStatus)
	if err != nil {
		return err
	}
	if !claimed {
		return agentdom.ErrConversationBusy
	}
	payload := map[string]any{
		"conversation_id":  c.ID.String(),
		"agent_id":         c.AgentID.String(),
		"trigger_type":     c.TriggerType,
		"actor_account_id": actorAccountID.String(),
		"message":          message,
	}
	if len(contextItems) > 0 {
		b, _ := json.Marshal(contextItems)
		payload["context_items"] = string(b)
	}
	// needsClaim=false: already claimed atomically above. envID/folderID
	// nil: see this function's own doc comment.
	return s.deliverTrigger(ctx, c.AgentID, c.ID, dispatchNow, false, events.TopicAgentChatMessage, payload, nil, nil)
}

// -------------------------------------------------------------------------
// Chat Sessions
// -------------------------------------------------------------------------

// ListChatSessions returns all chat sessions for the given agent and member.
func (s *Service) ListChatSessions(ctx context.Context, projectID, agentID, memberID uuid.UUID) ([]*agentdom.AgentChatSession, error) {
	if _, err := s.GetAgent(ctx, projectID, agentID); err != nil {
		return nil, err
	}
	return s.repo.ListChatSessions(ctx, agentID, memberID)
}

// StartChatSession creates a new chat session and publishes the initial message trigger.
// environmentID/folderID come from the request and are optional:
// environmentID nil falls back to the agent's own DefaultEnvironmentID (see
// resolveChatEnvironment); folderID nil auto-selects the environment's sole
// folder, or fails with ErrFolderNotFound if that's ambiguous — the caller
// must ask the user to pick.
func (s *Service) StartChatSession(ctx context.Context, projectID, agentID, memberID uuid.UUID, message string, environmentID, folderID *uuid.UUID, contextItems []agentdom.ContextItemRef, onBusy string) (*agentdom.AgentChatSession, *agentdom.AgentConversation, error) {
	if err := validateOnBusy(onBusy); err != nil {
		return nil, nil, err
	}
	agent, err := s.GetAgent(ctx, projectID, agentID)
	if err != nil {
		return nil, nil, err
	}
	// Switched off: no chat session, no conversation, no dispatch, and no
	// error — see agentdom.Agent's trigger switches.
	if !agent.AllowsTriggerType(agentdom.TriggerTypeChatMessage) {
		return nil, nil, nil
	}

	// Resolved before the capacity check below (which needs it to also
	// enforce checkFolderCapacity), not just before createConversation —
	// resolveConversationEnvironment has no side effects, so reordering it
	// earlier is free, and keeps "an ask rejection leaves nothing behind"
	// true for the folder constraint too, not just the agent one.
	envID, resolvedFolderID, workdir, err := s.resolveConversationEnvironment(ctx, projectID, agentID, environmentID, folderID)
	if err != nil {
		return nil, nil, err
	}
	// Starting a session always creates a brand new conversation (there is
	// no existing one yet to be "busy"), so the capacity check applies
	// unconditionally here — decided once, before anything is persisted, so
	// an "ask" rejection leaves no chat session or conversation behind.
	if err := s.requireProjectAllowed(ctx, projectID, agentID); err != nil {
		return nil, nil, err
	}
	dispatchNow, err := s.checkDispatchCapacity(ctx, agentID, envID, resolvedFolderID, onBusy)
	if err != nil {
		return nil, nil, err
	}

	now := time.Now()

	session := &agentdom.AgentChatSession{
		ID:            uuid.New(),
		AgentID:       agentID,
		ProjectID:     projectID,
		MemberID:      memberID,
		LastMessageAt: &now,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := s.repo.CreateChatSession(ctx, session); err != nil {
		return nil, nil, err
	}

	conv, err := s.createConversation(ctx, projectID, agentID, &memberID, agentdom.AgentConversation{
		TriggerType:         "chat_message",
		ChatSessionID:       &session.ID,
		EnvironmentID:       envID,
		EnvironmentFolderID: resolvedFolderID,
	})
	if err != nil {
		return nil, nil, err
	}

	// needsClaim=true: this conversation was just created fresh above, still
	// "queued", never claimed by anything else.
	if err := s.publishChatTrigger(ctx, agentID, conv.ID, session.ID, projectID, memberID, message, s.gatherRepoPluginIDs(ctx), envID, resolvedFolderID, workdir, contextItems, dispatchNow, true); err != nil {
		return nil, nil, err
	}

	return session, conv, nil
}

// resolveConversationEnvironment resolves which static environment+folder
// (if any) a new conversation should attach to, regardless of what
// triggered it — chat message, task assignment, comment mention,
// description write, or automation message all share this one resolution
// path. environmentID, when nil, falls back to the agent's own
// DefaultEnvironmentID (agentdom.Agent.DefaultEnvironmentID) — the only
// trigger that ever passes a non-nil environmentID/folderID of its own
// (an explicit per-conversation override) is StartChatSession; every other
// caller (TriggerTaskAssigned et al.) passes nil for both, deferring
// entirely to the agent's default. Returns (nil, nil, "", nil) when
// neither the caller nor the agent names an environment and the agent is
// NOT provider_cli — the conversation then gets an ephemeral
// per-conversation sandbox as it always has, unchanged.
//
// For a provider_cli agent deferring to its own default (environmentID ==
// nil on entry — the common case, per the doc above), a still-unresolved
// environment returns ErrDefaultEnvironmentRequiredForCLIProvider instead
// of the usual silent (nil, nil, "", nil): that type's CLI login state must
// persist across conversations, which only a static environment's volume
// provides, so it must never silently fall through to an ephemeral
// sandbox. The agent is only fetched when environmentID == nil, same
// condition as before this check existed — a provider_cli agent can never
// exist at all when s.environmentSvc == nil (CreateAgent's
// validateDefaultEnvironment already requires environmentSvc to resolve a
// default_environment_id, and provider_cli agents require one), so no
// fetch is needed on that branch either. The narrow gap this leaves — a
// caller-supplied explicit environmentID/folderID (StartChatSession only)
// that fails to resolve for a provider_cli agent — falls through to the
// ordinary silent-ephemeral path rather than erroring; ResolveConversationWorkdir
// already returns a real error for an explicit environmentID it can't
// resolve (see its own doc comment: only environmentID == nil resolves to
// (nil, nil, nil)), so this gap should be unreachable in practice.
func (s *Service) resolveConversationEnvironment(ctx context.Context, projectID, agentID uuid.UUID, environmentID, folderID *uuid.UUID) (envID, resolvedFolderID *uuid.UUID, workdir string, err error) {
	if s.environmentSvc == nil {
		return nil, nil, "", nil
	}
	var agent *agentdom.Agent
	if environmentID == nil {
		agent, err = s.repo.FindAgentByID(ctx, agentID)
		if err != nil {
			return nil, nil, "", err
		}
		environmentID = agent.DefaultEnvironmentID
		// agent.DefaultFolderID only ever belongs to agent.DefaultEnvironmentID
		// — only consulted here, in the branch that just defaulted
		// environmentID itself from that same environment, and only when
		// the caller didn't already pick a folder of its own. A caller
		// that passed an explicit environmentID (possibly a different one)
		// must never inherit this agent's default folder, since it could
		// belong to the wrong environment entirely.
		if environmentID != nil && folderID == nil {
			folderID = agent.DefaultFolderID
		}
	}
	if environmentID == nil {
		if agent != nil && agent.AgentType == agentdom.AgentTypeProviderCLI {
			return nil, nil, "", agentdom.ErrDefaultEnvironmentRequiredForCLIProvider
		}
		return nil, nil, "", nil
	}
	env, folder, err := s.environmentSvc.ResolveConversationWorkdir(ctx, projectID, environmentID, folderID)
	if err != nil {
		return nil, nil, "", err
	}
	if env == nil || folder == nil {
		// e.g. the agent's default environment/folder was since deleted.
		if agent != nil && agent.AgentType == agentdom.AgentTypeProviderCLI {
			return nil, nil, "", agentdom.ErrDefaultEnvironmentRequiredForCLIProvider
		}
		return nil, nil, "", nil
	}
	return &env.ID, &folder.ID, folder.Path, nil
}

// resolveWorkdirForConversation re-resolves an already-created
// conversation's environment_id/environment_folder_id back into a live
// (environmentID, workdir) pair for a trigger payload. Needed on every
// trigger a conversation publishes, not just its first — agent-runner's
// goose serve process runs continuously per environment (see
// docs/ai-agent/environment-management.md's "no new in-memory registry"
// design), so a resumed conversation's later turns need to keep telling
// agent-runner which environment+folder to run NewSession against just as
// much as the very first turn did.
func (s *Service) resolveWorkdirForConversation(ctx context.Context, projectID uuid.UUID, c *agentdom.AgentConversation) (envID *uuid.UUID, workdir string, err error) {
	if s.environmentSvc == nil || c.EnvironmentID == nil {
		return nil, "", nil
	}
	_, folder, err := s.environmentSvc.ResolveConversationWorkdir(ctx, projectID, c.EnvironmentID, c.EnvironmentFolderID)
	if err != nil {
		return nil, "", err
	}
	if folder == nil {
		return nil, "", nil
	}
	return c.EnvironmentID, folder.Path, nil
}

// SendChatMessage sends a message to an existing chat session and publishes the trigger.
//
// The ai-agent service keeps a chat session's sandbox alive between replies
// instead of tearing it down after every turn (see docs/ai-agent's
// pause/resume design) — a conversation that reaches a natural per-turn
// finish is left with status "paused" rather than "finished". A reply while
// paused resumes that same conversation (same conversation_id, so the agent
// keeps the sandbox/history) instead of cold-starting a new one.
//
// ACP-type agents get the same treatment even once a conversation goes
// terminal (finished/failed/stopped): unlike an LLM agent's cloud sandbox,
// which is gone for good once its chat conversation ends, an ACP agent's
// local bridge daemon (apps/cli) keeps the underlying Conversation
// object alive in memory for as long as the daemon keeps running. So a reply
// can always continue the *same* conversation_id, no matter how long ago it
// went terminal — see runner.ConversationRunner.start_turn's resume branch.
//
// An LLM-type conversation attached to a static environment
// (environmentdom.Environment) gets the same terminal-status resume too, for
// the analogous reason: the environment's container outlives the
// conversation's own status (it isn't torn down when a conversation ends —
// see docker.Manager.StopEnvironment's doc comment on the server), so
// "stopped"/"failed" here means "no turn is currently in flight," not "there
// is nothing left to attach to." Only an ordinary (non-environment) LLM
// conversation going terminal still falls through to a brand-new
// conversation_id below — its ephemeral sandbox really is gone for good.
func (s *Service) SendChatMessage(ctx context.Context, projectID, agentID, sessionID, memberID uuid.UUID, message string, contextItems []agentdom.ContextItemRef, onBusy string) (*agentdom.AgentConversation, error) {
	if err := validateOnBusy(onBusy); err != nil {
		return nil, err
	}
	session, err := s.repo.FindChatSessionByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	// The route is authorized on project/<P>/agent/<agentID> from the URL,
	// so the session must belong to exactly that project and agent — never
	// let a caller reach agent A's session through an agent B they may use.
	if session.ProjectID != projectID || session.AgentID != agentID {
		return nil, agentdom.ErrChatSessionNotFound
	}
	// A chat session is owner-private: only its owning member may post to it
	// (previously any project member could, which let a non-owner both read
	// and inject into someone else's session).
	if session.MemberID != memberID {
		return nil, agentdom.ErrChatSessionNotFound
	}
	agent, err := s.GetAgent(ctx, projectID, agentID)
	if err != nil {
		return nil, err
	}
	// Switched off: no conversation, no dispatch, no error — see
	// StartChatSession.
	if !agent.AllowsTriggerType(agentdom.TriggerTypeChatMessage) {
		return nil, nil
	}
	if !agent.AllowsProject(projectID) {
		return nil, agentdom.ErrProjectNotAllowed
	}
	latest, err := s.repo.FindLatestConversationByChatSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}

	// dispatchNow is decided by whichever branch below actually goes on to
	// resume/create a conversation — see checkParallelismCapacity's doc
	// comment. It stays false only if that never happens (the function
	// returns early as busy first). freshConversation is true only for the
	// conv==nil branch below (a brand-new "queued" row, never claimed by
	// anything else yet) — see publishChatTrigger's needsClaim doc comment.
	var dispatchNow, freshConversation bool
	conv := latest
	if latest != nil {
		// Validate a resumed conversation's environment/folder still
		// resolves *before* any ClaimConversationStatus call below moves
		// it to "running" — a claim that then failed validation would
		// otherwise be stuck there with no rollback (see
		// resolveWorkdirForConversation's own doc comment; the later call
		// at the bottom of this function, which builds the actual trigger
		// payload, is a cheap, harmless duplicate read on this now-
		// validated path).
		if latest.EnvironmentID != nil {
			if _, _, err := s.resolveWorkdirForConversation(ctx, projectID, latest); err != nil {
				return nil, err
			}
		}
		switch agentdom.ConversationStatus(latest.Status) {
		case agentdom.ConversationStatusRunning, agentdom.ConversationStatusQueued:
			// Still mid-turn (or not yet picked up by the worker) — reject
			// instead of racing a second conversation/sandbox into existence
			// for the same chat session.
			return nil, agentdom.ErrConversationBusy
		case agentdom.ConversationStatusPaused:
			// This session's own conversation is idle (not itself occupying
			// a running slot), so the capacity check runs fresh here —
			// before the claim below, so an "ask" rejection leaves the
			// conversation untouched at "paused" rather than stuck
			// mid-claim. latest.EnvironmentID/EnvironmentFolderID (already
			// validated above) feed checkDispatchCapacity's folder check —
			// resuming in place is still "starting a turn in this folder"
			// as far as another conversation sharing it is concerned.
			dispatchNow, err = s.checkDispatchCapacity(ctx, session.AgentID, latest.EnvironmentID, latest.EnvironmentFolderID, onBusy)
			if err != nil {
				return nil, err
			}
			targetStatus := string(agentdom.ConversationStatusRunning)
			if !dispatchNow {
				targetStatus = string(agentdom.ConversationStatusQueued)
			}
			// Resume — claim the conversation atomically so two concurrent
			// replies can't both win and double-publish a resume trigger for
			// the same conversation_id. The loser is told to retry as busy
			// rather than silently racing ai-agent's sandbox reattachment.
			claimed, err := s.repo.ClaimConversationStatus(ctx, latest.ID,
				string(agentdom.ConversationStatusPaused), targetStatus)
			if err != nil {
				return nil, err
			}
			if !claimed {
				return nil, agentdom.ErrConversationBusy
			}
		case agentdom.ConversationStatusFinished, agentdom.ConversationStatusFailed, agentdom.ConversationStatusStopped:
			if agent.AgentType == agentdom.AgentTypeACP || latest.EnvironmentID != nil {
				// See the paused case's identical checkDispatchCapacity call
				// above for why latest's own environment/folder feed in here
				// too (nil/nil for the ACP branch, which never has one).
				dispatchNow, err = s.checkDispatchCapacity(ctx, session.AgentID, latest.EnvironmentID, latest.EnvironmentFolderID, onBusy)
				if err != nil {
					return nil, err
				}
				targetStatus := string(agentdom.ConversationStatusRunning)
				if !dispatchNow {
					targetStatus = string(agentdom.ConversationStatusQueued)
				}
				// Resume — same atomic-claim treatment as the paused case
				// above, just starting from a terminal status instead of
				// "paused". Both kinds of conversation can reach "paused" (an
				// ACP bridge reports it when the user interrupts a turn) and
				// still go terminal from there (an explicit Stop, or a genuine
				// turn failure); either way there's a live bridge or container
				// to reattach to, not an ephemeral sandbox that's already
				// gone.
				claimed, err := s.repo.ClaimConversationStatus(ctx, latest.ID,
					latest.Status, targetStatus)
				if err != nil {
					return nil, err
				}
				if !claimed {
					return nil, agentdom.ErrConversationBusy
				}
			} else {
				// Terminal status, no persistent backing (an ordinary
				// ephemeral sandbox, already torn down) — fall through to
				// create a new conversation.
				conv = nil
			}
		}
	}

	if conv == nil {
		// A fresh conversation row: either this chat session's very first
		// message, or a non-environment LLM conversation whose ephemeral
		// sandbox is gone for good now that it's terminal — see the switch
		// above. No environment/folder to carry over in either case: an
		// environment-backed LLM conversation resumes in place instead (same
		// switch), so whenever this runs with latest non-nil,
		// latest.EnvironmentID is already guaranteed nil.
		dispatchNow, err = s.checkParallelismCapacity(ctx, session.AgentID, onBusy)
		if err != nil {
			return nil, err
		}
		freshConversation = true
		conv, err = s.createConversation(ctx, projectID, session.AgentID, &memberID, agentdom.AgentConversation{
			TriggerType:   "chat_message",
			ChatSessionID: &sessionID,
		})
		if err != nil {
			return nil, err
		}
	}
	// else: resume — reuse the same conversation_id so ai-agent reattaches
	// to the sandbox it kept alive rather than cold-starting a new one.

	// Re-resolve conv's environment/folder into a live (environmentID,
	// workdir) pair for the trigger payload — needed on every turn, not
	// just the first (see resolveWorkdirForConversation's doc comment).
	envID, workdir, err := s.resolveWorkdirForConversation(ctx, projectID, conv)
	if err != nil {
		return nil, err
	}
	if err := s.publishChatTrigger(ctx, session.AgentID, conv.ID, sessionID, projectID, memberID, message, s.gatherRepoPluginIDs(ctx), envID, conv.EnvironmentFolderID, workdir, contextItems, dispatchNow, freshConversation); err != nil {
		return nil, err
	}

	// Update last_message_at
	now := time.Now()
	session.LastMessageAt = &now
	_ = s.repo.UpdateChatSession(ctx, session)

	return conv, nil
}

// -------------------------------------------------------------------------
// Global Chat Sessions — siblings of the Chat Sessions methods above,
// keyed by actor_account_id instead of a project's memberID.
// -------------------------------------------------------------------------

// requireGlobalAgent fails with ErrAgentNotFound when agentID does not exist
// or is not a global-scope agent. Global chat routes are authorized on the
// platform resource "agent/<id>", not on the agent's project, so they must
// never reach project-scoped agents.
func (s *Service) requireGlobalAgent(ctx context.Context, agentID uuid.UUID) error {
	_, err := s.GetGlobalAgent(ctx, agentID)
	return err
}

// ListGlobalChatSessions returns all global chat sessions for the given
// agent and human actor.
func (s *Service) ListGlobalChatSessions(ctx context.Context, agentID, actorAccountID uuid.UUID) ([]*agentdom.AgentChatSession, error) {
	if err := s.requireGlobalAgent(ctx, agentID); err != nil {
		return nil, err
	}
	return s.repo.ListGlobalChatSessions(ctx, agentID, actorAccountID)
}

// StartGlobalChatSession creates a new global chat session and publishes
// the initial message trigger.
func (s *Service) StartGlobalChatSession(ctx context.Context, agentID, actorAccountID uuid.UUID, message string, contextItems []agentdom.ContextItemRef, onBusy string) (*agentdom.AgentChatSession, *agentdom.AgentConversation, error) {
	// validateOnBusy runs before the agent is looked up: a malformed onBusy
	// value is a client-input error that shouldn't depend on the target
	// agent — see TestStartGlobalChatSession_RejectsInvalidOnBusy, which
	// asserts this rejects before the agent is ever looked up.
	if err := validateOnBusy(onBusy); err != nil {
		return nil, nil, err
	}
	agent, err := s.GetGlobalAgent(ctx, agentID)
	if err != nil {
		return nil, nil, err
	}
	// Switched off: no chat session, no conversation, no dispatch, and no
	// error — see StartChatSession.
	if !agent.AllowsTriggerType(agentdom.TriggerTypeChatMessage) {
		return nil, nil, nil
	}
	// See StartChatSession's identical check for why this runs unconditionally
	// and before anything is persisted.
	dispatchNow, err := s.checkParallelismCapacity(ctx, agentID, onBusy)
	if err != nil {
		return nil, nil, err
	}

	now := time.Now()

	session := &agentdom.AgentChatSession{
		ID:             uuid.New(),
		AgentID:        agentID,
		ActorAccountID: &actorAccountID,
		LastMessageAt:  &now,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.repo.CreateChatSession(ctx, session); err != nil {
		return nil, nil, err
	}

	conv, err := s.createGlobalConversation(ctx, agentID, actorAccountID, agentdom.AgentConversation{
		TriggerType:   "chat_message",
		ChatSessionID: &session.ID,
	})
	if err != nil {
		return nil, nil, err
	}

	// needsClaim=true: this conversation was just created fresh above, still
	// "queued", never claimed by anything else.
	if err := s.publishGlobalChatTrigger(ctx, agentID, conv.ID, session.ID, actorAccountID, message, contextItems, dispatchNow, true); err != nil {
		return nil, nil, err
	}

	return session, conv, nil
}

// SendGlobalChatMessage sends a message to an existing global chat session
// and publishes the trigger. Mirrors SendChatMessage's resume/terminal
// handling — see its doc comment for the pause/resume rationale.
func (s *Service) SendGlobalChatMessage(ctx context.Context, sessionID, actorAccountID uuid.UUID, message string, contextItems []agentdom.ContextItemRef, onBusy string) (*agentdom.AgentConversation, error) {
	if err := validateOnBusy(onBusy); err != nil {
		return nil, err
	}
	session, err := s.repo.FindChatSessionByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if session.ProjectID != uuid.Nil || session.ActorAccountID == nil || *session.ActorAccountID != actorAccountID {
		return nil, agentdom.ErrChatSessionNotFound
	}
	agent, err := s.GetGlobalAgent(ctx, session.AgentID)
	if err != nil {
		return nil, err
	}
	// Switched off: no conversation, no dispatch, no error — see
	// StartChatSession.
	if !agent.AllowsTriggerType(agentdom.TriggerTypeChatMessage) {
		return nil, nil
	}

	latest, err := s.repo.FindLatestConversationByChatSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}

	// freshConversation: see SendChatMessage's identical variable doc comment.
	var dispatchNow, freshConversation bool
	conv := latest
	if latest != nil {
		switch agentdom.ConversationStatus(latest.Status) {
		case agentdom.ConversationStatusRunning, agentdom.ConversationStatusQueued:
			return nil, agentdom.ErrConversationBusy
		case agentdom.ConversationStatusPaused:
			dispatchNow, err = s.checkParallelismCapacity(ctx, session.AgentID, onBusy)
			if err != nil {
				return nil, err
			}
			targetStatus := string(agentdom.ConversationStatusRunning)
			if !dispatchNow {
				targetStatus = string(agentdom.ConversationStatusQueued)
			}
			claimed, err := s.repo.ClaimConversationStatus(ctx, latest.ID,
				string(agentdom.ConversationStatusPaused), targetStatus)
			if err != nil {
				return nil, err
			}
			if !claimed {
				return nil, agentdom.ErrConversationBusy
			}
		case agentdom.ConversationStatusFinished, agentdom.ConversationStatusFailed, agentdom.ConversationStatusStopped:
			agent, err := s.repo.FindAgentByID(ctx, session.AgentID)
			if err != nil {
				return nil, err
			}
			if agent.AgentType == agentdom.AgentTypeACP {
				dispatchNow, err = s.checkParallelismCapacity(ctx, session.AgentID, onBusy)
				if err != nil {
					return nil, err
				}
				targetStatus := string(agentdom.ConversationStatusRunning)
				if !dispatchNow {
					targetStatus = string(agentdom.ConversationStatusQueued)
				}
				claimed, err := s.repo.ClaimConversationStatus(ctx, latest.ID,
					latest.Status, targetStatus)
				if err != nil {
					return nil, err
				}
				if !claimed {
					return nil, agentdom.ErrConversationBusy
				}
			} else {
				conv = nil
			}
		}
	}

	if conv == nil {
		dispatchNow, err = s.checkParallelismCapacity(ctx, session.AgentID, onBusy)
		if err != nil {
			return nil, err
		}
		freshConversation = true
		conv, err = s.createGlobalConversation(ctx, session.AgentID, actorAccountID, agentdom.AgentConversation{
			TriggerType:   "chat_message",
			ChatSessionID: &sessionID,
		})
		if err != nil {
			return nil, err
		}
	}
	// else: resume — reuse the same conversation_id so ai-agent reattaches
	// to the sandbox it kept alive rather than cold-starting a new one.

	if err := s.publishGlobalChatTrigger(ctx, session.AgentID, conv.ID, sessionID, actorAccountID, message, contextItems, dispatchNow, freshConversation); err != nil {
		return nil, err
	}

	now := time.Now()
	session.LastMessageAt = &now
	_ = s.repo.UpdateChatSession(ctx, session)

	return conv, nil
}

// ListChatMessages returns conversation events for a chat session. Unreached
// by any route (see agentdom.ChatSessionService) — kept only to satisfy the
// interface until it grows a real caller. memberID is the caller's
// project_members.id and gates ownership so the eventual caller cannot read
// another member's private session.
func (s *Service) ListChatMessages(ctx context.Context, sessionID, memberID uuid.UUID, offset, limit int) ([]*agentdom.AgentConversationEvent, int64, error) {
	session, err := s.repo.FindChatSessionByID(ctx, sessionID)
	if err != nil {
		return nil, 0, err
	}
	if session.MemberID != memberID {
		return nil, 0, agentdom.ErrChatSessionNotFound
	}
	// TODO: We'd need to aggregate events from all conversations in this session.
	// For now, return events from the most recent conversation with this session_id.
	latest, err := s.repo.FindLatestConversationByChatSession(ctx, sessionID)
	if err != nil {
		return nil, 0, err
	}
	if latest == nil {
		return []*agentdom.AgentConversationEvent{}, 0, nil
	}
	// offset has no cursor equivalent (see agentdom.ConversationEventWindow):
	// fail loudly rather than silently ignoring it, in case this method ever
	// grows a real caller that expects offset-based paging to work.
	if offset != 0 {
		return nil, 0, fmt.Errorf("ListChatMessages: non-zero offset %d is not supported by cursor-based ListConversationEvents", offset)
	}
	return s.repo.ListConversationEvents(ctx, latest.ID, agentdom.ConversationEventWindow{Limit: limit})
}

// -------------------------------------------------------------------------
// Internal helpers
// -------------------------------------------------------------------------

func (s *Service) createConversation(ctx context.Context, projectID, agentID uuid.UUID, memberID *uuid.UUID, template agentdom.AgentConversation) (*agentdom.AgentConversation, error) {
	if err := s.requireProjectAllowed(ctx, projectID, agentID); err != nil {
		return nil, err
	}
	now := time.Now()
	conv := &agentdom.AgentConversation{
		ID:                  uuid.New(),
		AgentID:             agentID,
		ProjectID:           projectID,
		TriggerType:         template.TriggerType,
		TaskID:              template.TaskID,
		CommentID:           template.CommentID,
		ChatSessionID:       template.ChatSessionID,
		TriggeredByMemberID: memberID,
		// EnvironmentID/EnvironmentFolderID: resolved by every trigger
		// constructor via resolveConversationEnvironment before calling
		// this — see that method's own doc comment for how each one
		// resolves to the agent's DefaultEnvironmentID/DefaultFolderID
		// when it has no per-conversation override of its own. nil on the
		// template here just means resolution turned up nothing (no
		// default set, or no environmentSvc wired up), not that this
		// trigger type opted out.
		EnvironmentID:         template.EnvironmentID,
		EnvironmentFolderID:   template.EnvironmentFolderID,
		RetryOfConversationID: template.RetryOfConversationID,
		Status:                string(agentdom.ConversationStatusQueued),
		CreatedAt:             now,
		UpdatedAt:             now,
	}
	if err := s.repo.CreateConversation(ctx, conv); err != nil {
		return nil, err
	}
	return conv, nil
}

// requireProjectAllowed fails with agentdom.ErrProjectNotAllowed when the
// agent's project allowlist excludes projectID. Checked wherever a turn
// starts, because an agent invited before its allowlist was narrowed is still
// a member of the project.
func (s *Service) requireProjectAllowed(ctx context.Context, projectID, agentID uuid.UUID) error {
	agent, err := s.repo.FindAgentByID(ctx, agentID)
	if err != nil {
		return err
	}
	if !agent.AllowsProject(projectID) {
		return agentdom.ErrProjectNotAllowed
	}
	return nil
}

// createGlobalConversation is createConversation's global-chat sibling:
// there is no project_id and the actor is a user directly rather than a
// resolved project_members.id.
func (s *Service) createGlobalConversation(ctx context.Context, agentID, actorAccountID uuid.UUID, template agentdom.AgentConversation) (*agentdom.AgentConversation, error) {
	now := time.Now()
	conv := &agentdom.AgentConversation{
		ID:             uuid.New(),
		AgentID:        agentID,
		TriggerType:    template.TriggerType,
		ChatSessionID:  template.ChatSessionID,
		ActorAccountID: &actorAccountID,
		Status:         string(agentdom.ConversationStatusQueued),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.repo.CreateConversation(ctx, conv); err != nil {
		return nil, err
	}
	return conv, nil
}

// gatherRepoPlugins returns all installed Git provider plugins.
func (s *Service) gatherRepoPlugins(ctx context.Context) []*plugindom.Plugin {
	if s.pluginRepo == nil {
		return nil
	}
	plugins, err := s.pluginRepo.FindByCapability(ctx, plugindom.CapabilityGitProvider)
	if err != nil {
		return nil
	}
	return plugins
}

// gatherRepoPluginIDs returns the string Names (e.g. "com.paca.github") of all
// installed Git provider plugins. These are the identifiers
// used in plugin API paths and published to the agent trigger stream.
func (s *Service) gatherRepoPluginIDs(ctx context.Context) []string {
	names := []string{}
	for _, p := range s.gatherRepoPlugins(ctx) {
		names = append(names, p.Name)
	}
	return names
}

// TriggerTaskAssigned creates a conversation and publishes the trigger event
// when a task is assigned to an agent member. note, when non-empty, is
// prepended to the agent's initial prompt as trigger.message — used by the
// automation-workflow engine to tell the agent which status closes out its
// step (e.g. "set the status to 'Done' when you finish"). triggeredByMemberID
// is nil when the assignment came from the automation-workflow engine rather
// than a human member.
func (s *Service) TriggerTaskAssigned(ctx context.Context, projectID, agentID, taskID uuid.UUID, triggeredByMemberID *uuid.UUID, note string) (*agentdom.AgentConversation, error) {
	// FindAgentByID, not GetAgent/FindVisibleAgentInProject: this trigger's
	// callers (notification_consumer.go, automation_consumer.go) already
	// resolved agentID from a project-scoped member row before calling
	// here, same trust boundary resolveConversationEnvironment below
	// already relies on for this same agentID.
	agent, err := s.repo.FindAgentByID(ctx, agentID)
	if err != nil {
		return nil, err
	}
	// A switched-off trigger type is a no-op: no conversation, no dispatch,
	// and no error for the caller to retry or dead-letter (see
	// agentdom.Agent's trigger switches).
	if !agent.AllowsTriggerType(agentdom.TriggerTypeTaskAssigned) {
		return nil, nil
	}

	repoPlugins := s.gatherRepoPlugins(ctx)
	repoPluginIDs := make([]string, 0, len(repoPlugins))
	for _, p := range repoPlugins {
		repoPluginIDs = append(repoPluginIDs, p.Name)
	}

	var repoPluginID *uuid.UUID
	if len(repoPlugins) > 0 {
		id := repoPlugins[0].ID
		repoPluginID = &id
	}

	envID, resolvedFolderID, workdir, err := s.resolveConversationEnvironment(ctx, projectID, agentID, nil, nil)
	if err != nil {
		return nil, err
	}
	conv, err := s.createConversation(ctx, projectID, agentID, triggeredByMemberID, agentdom.AgentConversation{
		TriggerType:         "task_assigned",
		TaskID:              &taskID,
		RepoPluginID:        repoPluginID,
		EnvironmentID:       envID,
		EnvironmentFolderID: resolvedFolderID,
	})
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"conversation_id": conv.ID.String(),
		"project_id":      projectID.String(),
		"agent_id":        agentID.String(),
		"task_id":         taskID.String(),
		"trigger_type":    "task_assigned",
		"message":         note,
		"repo_plugin_ids": strings.Join(repoPluginIDs, ","),
	}
	if triggeredByMemberID != nil {
		payload["actor_member_id"] = triggeredByMemberID.String()
	}
	if envID != nil {
		payload["environment_id"] = envID.String()
		payload["workdir"] = workdir
	}
	_ = s.dispatchOrEnqueue(ctx, agentID, conv.ID, events.TopicAgentTaskAssigned, payload, envID, resolvedFolderID)
	return conv, nil
}

// TriggerDirectMessage fires message straight at agentID, with no task
// involved at all — used by the automation engine's trigger_ai_agent action
// when its trigger has no target task (cron/api_trigger/predecessor_done
// with no target_task_id configured, so there's nothing to assign, unlike
// TriggerTaskAssigned). triggeredByMemberID is nil, same as
// TriggerTaskAssigned's automation-triggered case — there's no human actor
// behind an automation firing.
func (s *Service) TriggerDirectMessage(ctx context.Context, projectID, agentID uuid.UUID, triggeredByMemberID *uuid.UUID, message string) (*agentdom.AgentConversation, error) {
	// FindAgentByID, not GetAgent/FindVisibleAgentInProject — see the same
	// note on TriggerTaskAssigned above.
	agent, err := s.repo.FindAgentByID(ctx, agentID)
	if err != nil {
		return nil, err
	}
	// Switched off: no conversation, no dispatch, no error — see
	// TriggerTaskAssigned.
	if !agent.AllowsTriggerType(agentdom.TriggerTypeAutomationMessage) {
		return nil, nil
	}

	repoPlugins := s.gatherRepoPlugins(ctx)
	repoPluginIDs := make([]string, 0, len(repoPlugins))
	for _, p := range repoPlugins {
		repoPluginIDs = append(repoPluginIDs, p.Name)
	}

	var repoPluginID *uuid.UUID
	if len(repoPlugins) > 0 {
		id := repoPlugins[0].ID
		repoPluginID = &id
	}

	envID, resolvedFolderID, workdir, err := s.resolveConversationEnvironment(ctx, projectID, agentID, nil, nil)
	if err != nil {
		return nil, err
	}
	conv, err := s.createConversation(ctx, projectID, agentID, triggeredByMemberID, agentdom.AgentConversation{
		TriggerType:         "automation_message",
		RepoPluginID:        repoPluginID,
		EnvironmentID:       envID,
		EnvironmentFolderID: resolvedFolderID,
	})
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"conversation_id": conv.ID.String(),
		"project_id":      projectID.String(),
		"agent_id":        agentID.String(),
		"trigger_type":    "automation_message",
		"message":         message,
		"repo_plugin_ids": strings.Join(repoPluginIDs, ","),
	}
	if triggeredByMemberID != nil {
		payload["actor_member_id"] = triggeredByMemberID.String()
	}
	if envID != nil {
		payload["environment_id"] = envID.String()
		payload["workdir"] = workdir
	}
	_ = s.dispatchOrEnqueue(ctx, agentID, conv.ID, events.TopicAgentAutomationMessage, payload, envID, resolvedFolderID)
	return conv, nil
}

// TriggerCommentMention creates a conversation and publishes a comment-mention trigger.
// message is the plain-text content of the comment so the agent's initial prompt
// is populated without requiring a separate MCP call.
func (s *Service) TriggerCommentMention(ctx context.Context, projectID, agentID, taskID, commentID, triggeredByMemberID uuid.UUID, message string) (*agentdom.AgentConversation, error) {
	return s.triggerCommentMention(ctx, projectID, agentID, &taskID, nil, commentID, triggeredByMemberID, message)
}

// TriggerDocCommentMention is TriggerCommentMention for a comment on a
// document: the conversation has no task, and the trigger carries the
// document id instead so the agent knows where to look and reply.
func (s *Service) TriggerDocCommentMention(ctx context.Context, projectID, agentID, documentID, commentID, triggeredByMemberID uuid.UUID, message string) (*agentdom.AgentConversation, error) {
	return s.triggerCommentMention(ctx, projectID, agentID, nil, &documentID, commentID, triggeredByMemberID, message)
}

// triggerCommentMention backs both comment-mention triggers; exactly one of
// taskID/documentID is set.
func (s *Service) triggerCommentMention(ctx context.Context, projectID, agentID uuid.UUID, taskID, documentID *uuid.UUID, commentID, triggeredByMemberID uuid.UUID, message string) (*agentdom.AgentConversation, error) {
	// FindAgentByID, not GetAgent/FindVisibleAgentInProject — see the same
	// note on TriggerTaskAssigned above.
	agent, err := s.repo.FindAgentByID(ctx, agentID)
	if err != nil {
		return nil, err
	}
	// Switched off: no conversation, no dispatch, no error — see
	// TriggerTaskAssigned. Covers both mention triggers and the
	// assigned-comment batches, which end in this same conversation.
	if !agent.AllowsTriggerType(agentdom.TriggerTypeCommentMention) {
		return nil, nil
	}

	repoPlugins := s.gatherRepoPlugins(ctx)
	repoPluginIDs := make([]string, 0, len(repoPlugins))
	for _, p := range repoPlugins {
		repoPluginIDs = append(repoPluginIDs, p.Name)
	}

	var repoPluginID *uuid.UUID
	if len(repoPlugins) > 0 {
		id := repoPlugins[0].ID
		repoPluginID = &id
	}

	envID, resolvedFolderID, workdir, err := s.resolveConversationEnvironment(ctx, projectID, agentID, nil, nil)
	if err != nil {
		return nil, err
	}
	conv, err := s.createConversation(ctx, projectID, agentID, &triggeredByMemberID, agentdom.AgentConversation{
		TriggerType:         "comment_mention",
		TaskID:              taskID,
		CommentID:           &commentID,
		RepoPluginID:        repoPluginID,
		EnvironmentID:       envID,
		EnvironmentFolderID: resolvedFolderID,
	})
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"conversation_id": conv.ID.String(),
		"project_id":      projectID.String(),
		"agent_id":        agentID.String(),
		"comment_id":      commentID.String(),
		"actor_member_id": triggeredByMemberID.String(),
		"trigger_type":    "comment_mention",
		"message":         message,
		"repo_plugin_ids": strings.Join(repoPluginIDs, ","),
	}
	if taskID != nil {
		payload["task_id"] = taskID.String()
	}
	if documentID != nil {
		payload["document_id"] = documentID.String()
	}
	if envID != nil {
		payload["environment_id"] = envID.String()
		payload["workdir"] = workdir
	}
	_ = s.dispatchOrEnqueue(ctx, agentID, conv.ID, events.TopicAgentCommentMention, payload, envID, resolvedFolderID)
	return conv, nil
}

// TriggerDescriptionWrite creates a conversation and publishes a trigger for
// the agent to write a description for the given task. Verifies agentID
// belongs to projectID; the caller is responsible for verifying taskID
// belongs to projectID (this service has no task-repository dependency).
func (s *Service) TriggerDescriptionWrite(ctx context.Context, projectID, agentID, taskID, triggeredByMemberID uuid.UUID) (*agentdom.AgentConversation, error) {
	agent, err := s.GetAgent(ctx, projectID, agentID)
	if err != nil {
		return nil, err
	}
	// Switched off: no conversation, no dispatch, no error — see
	// TriggerTaskAssigned.
	if !agent.AllowsTriggerType(agentdom.TriggerTypeDescriptionWrite) {
		return nil, nil
	}

	repoPlugins := s.gatherRepoPlugins(ctx)
	repoPluginIDs := make([]string, 0, len(repoPlugins))
	for _, p := range repoPlugins {
		repoPluginIDs = append(repoPluginIDs, p.Name)
	}

	var repoPluginID *uuid.UUID
	if len(repoPlugins) > 0 {
		id := repoPlugins[0].ID
		repoPluginID = &id
	}

	envID, resolvedFolderID, workdir, err := s.resolveConversationEnvironment(ctx, projectID, agentID, nil, nil)
	if err != nil {
		return nil, err
	}
	conv, err := s.createConversation(ctx, projectID, agentID, &triggeredByMemberID, agentdom.AgentConversation{
		TriggerType:         "description_write",
		TaskID:              &taskID,
		RepoPluginID:        repoPluginID,
		EnvironmentID:       envID,
		EnvironmentFolderID: resolvedFolderID,
	})
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"conversation_id": conv.ID.String(),
		"project_id":      projectID.String(),
		"agent_id":        agentID.String(),
		"task_id":         taskID.String(),
		"actor_member_id": triggeredByMemberID.String(),
		"trigger_type":    "description_write",
		"message":         descriptionWriteMessage,
		"repo_plugin_ids": strings.Join(repoPluginIDs, ","),
	}
	if envID != nil {
		payload["environment_id"] = envID.String()
		payload["workdir"] = workdir
	}
	_ = s.dispatchOrEnqueue(ctx, agentID, conv.ID, events.TopicAgentDescriptionWrite, payload, envID, resolvedFolderID)
	return conv, nil
}

// descriptionWriteMessage is the fixed instruction a description_write
// trigger carries.
const descriptionWriteMessage = "Please write a clear and detailed description for this task."

// RetryConversation implements agentdom.Service.RetryConversation — see its
// doc comment.
//
// A retry replays the original trigger: same agent, trigger type, task,
// comment and message, so the agent gets exactly the instructions the
// interrupted run got. The parts that can have changed since are resolved
// again: the agent's environment/folder (and its workdir), and the
// installed Git provider plugins. The payload's actor_member_id stays the
// original one (the commenter of a comment_mention, say), since it is part
// of what the agent is asked to do; the member who asked for the retry is
// recorded as the new conversation's TriggeredByMemberID.
func (s *Service) RetryConversation(ctx context.Context, projectID, conversationID, memberID uuid.UUID) (*agentdom.AgentConversation, error) {
	orig, err := s.GetConversation(ctx, projectID, conversationID, memberID)
	if err != nil {
		return nil, err
	}
	// Chats are continued in place by replying (SendConversationMessage /
	// SendChatMessage), never re-run as a fresh conversation.
	if orig.TriggerType == "chat_message" {
		return nil, agentdom.ErrConversationNotRetryable
	}
	switch agentdom.ConversationStatus(orig.Status) {
	case agentdom.ConversationStatusFailed, agentdom.ConversationStatusStopped:
	default:
		return nil, agentdom.ErrConversationNotRetryable
	}

	topic, payload, ok, err := s.repo.FindConversationTrigger(ctx, orig.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		topic, payload, ok = legacyRetryTrigger(orig)
		if !ok {
			return nil, agentdom.ErrConversationNotRetryable
		}
	}

	active, err := s.repo.HasActiveRetry(ctx, orig.ID)
	if err != nil {
		return nil, err
	}
	if active {
		return nil, agentdom.ErrConversationRetryInProgress
	}

	agent, err := s.GetAgent(ctx, projectID, orig.AgentID)
	if err != nil {
		return nil, err
	}
	if !agent.AllowsProject(projectID) {
		return nil, agentdom.ErrProjectNotAllowed
	}

	repoPlugins := s.gatherRepoPlugins(ctx)
	repoPluginIDs := make([]string, 0, len(repoPlugins))
	for _, p := range repoPlugins {
		repoPluginIDs = append(repoPluginIDs, p.Name)
	}
	var repoPluginID *uuid.UUID
	if len(repoPlugins) > 0 {
		id := repoPlugins[0].ID
		repoPluginID = &id
	}

	envID, folderID, workdir, err := s.resolveConversationEnvironment(ctx, projectID, orig.AgentID, nil, nil)
	if err != nil {
		return nil, err
	}

	var triggeredBy *uuid.UUID
	if memberID != uuid.Nil {
		triggeredBy = &memberID
	}
	origID := orig.ID
	conv, err := s.createConversation(ctx, projectID, orig.AgentID, triggeredBy, agentdom.AgentConversation{
		TriggerType:           orig.TriggerType,
		TaskID:                orig.TaskID,
		CommentID:             orig.CommentID,
		RepoPluginID:          repoPluginID,
		EnvironmentID:         envID,
		EnvironmentFolderID:   folderID,
		RetryOfConversationID: &origID,
	})
	if err != nil {
		return nil, err
	}

	next := make(map[string]any, len(payload)+3)
	for k, v := range payload {
		next[k] = v
	}
	next["conversation_id"] = conv.ID.String()
	next["repo_plugin_ids"] = strings.Join(repoPluginIDs, ",")
	delete(next, "environment_id")
	delete(next, "workdir")
	if envID != nil {
		next["environment_id"] = envID.String()
		next["workdir"] = workdir
	}
	// Same contract as every trigger constructor's own dispatchOrEnqueue
	// call: the conversation exists either way, and a dispatch failure
	// leaves it queued for the parallelism queue to pick up.
	_ = s.dispatchOrEnqueue(ctx, orig.AgentID, conv.ID, topic, next, envID, folderID)
	return conv, nil
}

// legacyRetryTrigger rebuilds the trigger of a conversation dispatched
// before triggers were stored (migration 000105), where the conversation
// row alone has everything needed: task_assigned (whose optional automation
// note is lost; it is only a hint about which status closes the step) and
// description_write (whose message is fixed). comment_mention and
// automation_message carry a message that was never stored, so those can't
// be rebuilt.
func legacyRetryTrigger(c *agentdom.AgentConversation) (string, map[string]string, bool) {
	if c.TaskID == nil {
		return "", nil, false
	}
	payload := map[string]string{
		"project_id":   c.ProjectID.String(),
		"agent_id":     c.AgentID.String(),
		"task_id":      c.TaskID.String(),
		"trigger_type": c.TriggerType,
	}
	switch c.TriggerType {
	case "task_assigned":
		payload["message"] = ""
		if c.TriggeredByMemberID != nil {
			payload["actor_member_id"] = c.TriggeredByMemberID.String()
		}
		return events.TopicAgentTaskAssigned, payload, true
	case "description_write":
		if c.TriggeredByMemberID == nil {
			return "", nil, false
		}
		payload["message"] = descriptionWriteMessage
		payload["actor_member_id"] = c.TriggeredByMemberID.String()
		return events.TopicAgentDescriptionWrite, payload, true
	}
	return "", nil, false
}

func (s *Service) publishTrigger(ctx context.Context, topic string, payload map[string]any) error {
	if s.publisher == nil {
		return nil
	}
	// Write flat fields so services/ai-agent can read them without JSON decoding.
	// The trigger_type is embedded in the payload; the stream entry type field
	// mirrors it for routing convenience.
	payload["type"] = topic
	return s.publisher.AppendFlat(ctx, events.StreamAgentTriggers, payload)
}

// effectiveParallelismLimit resolves agent's real dispatch limit: its
// configured ParallelismLimit, defaulted and capped the same way
// CreateAgent/UpdateAgent already do at write time (defends against a
// directly-constructed Agent, e.g. an older row predating this column, or a
// test fixture, whose zero value would otherwise read as "never dispatch"),
// then forced down to 1 if requiresSerialDispatch — see that function's doc
// comment for why this override can never be configured away.
func effectiveParallelismLimit(agent *agentdom.Agent) int {
	limit := agent.ParallelismLimit
	if limit <= 0 {
		limit = defaultParallelismLimit
	} else if limit > parallelismLimitCap {
		limit = parallelismLimitCap
	}
	if agentdom.RequiresSerialDispatch(agent) && limit > 1 {
		limit = 1
	}
	return limit
}

// clampAssignedCommentWindow keeps an assigned-comment window inside
// [0, agentdom.AssignedCommentWindowCap] — see
// agentdom.Agent.AssignedCommentWindowMinutes.
func clampAssignedCommentWindow(v int) int {
	if v < 0 {
		return 0
	}
	if v > agentdom.AssignedCommentWindowCap {
		return agentdom.AssignedCommentWindowCap
	}
	return v
}

// applyAssignedCommentPatch copies the assigned-comment settings of in onto
// a, leaving each untouched when its pointer is nil.
func applyAssignedCommentPatch(a *agentdom.Agent, in agentdom.UpdateAgentInput) {
	if in.AssignedCommentTrigger != nil {
		a.AssignedCommentTrigger = *in.AssignedCommentTrigger
	}
	if in.AssignedCommentWindowMinutes != nil {
		a.AssignedCommentWindowMinutes = clampAssignedCommentWindow(*in.AssignedCommentWindowMinutes)
	}
}

// triggerEnabledOrDefault resolves a create input's trigger switch: nil ("the
// request didn't mention it") means the default, enabled — see
// agentdom.Agent's trigger switches.
func triggerEnabledOrDefault(v *bool) bool {
	return v == nil || *v
}

// applyTriggerTogglePatch copies the trigger switches of in onto a, leaving
// each untouched when its pointer is nil.
func applyTriggerTogglePatch(a *agentdom.Agent, in agentdom.UpdateAgentInput) {
	if in.TriggerTaskAssigned != nil {
		a.TriggerTaskAssigned = *in.TriggerTaskAssigned
	}
	if in.TriggerCommentMention != nil {
		a.TriggerCommentMention = *in.TriggerCommentMention
	}
	if in.TriggerDescriptionWrite != nil {
		a.TriggerDescriptionWrite = *in.TriggerDescriptionWrite
	}
	if in.TriggerAutomationMessage != nil {
		a.TriggerAutomationMessage = *in.TriggerAutomationMessage
	}
	if in.TriggerChatMessage != nil {
		a.TriggerChatMessage = *in.TriggerChatMessage
	}
}

// validateOnBusy rejects any onBusy value other than "" (ask),
// agentdom.OnBusyQueue, or agentdom.OnBusyForce. Called at the top of every
// public entry point that accepts onBusy from the HTTP layer
// (StartChatSession, SendChatMessage, StartGlobalChatSession,
// SendGlobalChatMessage, SendConversationMessage,
// SendGlobalConversationMessage), before anything else runs: without this,
// an unrecognized value (a client typo, e.g. "Queue") would silently fall
// through checkParallelismCapacity/checkFolderCapacity's own onBusy
// switches and be treated the same as "" (ask) instead of being rejected
// outright.
func validateOnBusy(onBusy string) error {
	switch onBusy {
	case "", agentdom.OnBusyQueue, agentdom.OnBusyForce:
		return nil
	default:
		return agentdom.ErrOnBusyInvalid
	}
}

// checkParallelismCapacity decides whether a new turn for agentID may
// dispatch right now, given onBusy ("" | agentdom.OnBusyQueue |
// agentdom.OnBusyForce — see those constants' doc comments).
//
//   - OnBusyForce always returns (true, nil): skip the check entirely.
//   - Otherwise, dispatchNow is true when agentID currently has fewer than
//     its effective ParallelismLimit (see effectiveParallelismLimit)
//     conversations in status "running".
//   - When there's no free slot: OnBusyQueue returns (false, nil) — the
//     caller must hold the trigger in agent_pending_triggers instead of
//     publishing it. "" (ask, the default) instead returns a non-nil
//     *apierr.Error (CodeAgentParallelismLimitReached) carrying the
//     running/limit counts, so an interactive caller can surface it to a
//     human — with nothing created or mutated yet — instead of silently
//     picking a side.
func (s *Service) checkParallelismCapacity(ctx context.Context, agentID uuid.UUID, onBusy string) (dispatchNow bool, err error) {
	if onBusy == agentdom.OnBusyForce {
		return true, nil
	}
	agent, err := s.repo.FindAgentByID(ctx, agentID)
	if err != nil {
		return false, err
	}
	limit := effectiveParallelismLimit(agent)
	running, err := s.repo.CountRunningConversations(ctx, agentID)
	if err != nil {
		return false, err
	}
	if running < limit {
		return true, nil
	}
	if onBusy == agentdom.OnBusyQueue {
		return false, nil
	}
	return false, apierr.NewWithDetails(apierr.CodeAgentParallelismLimitReached,
		fmt.Sprintf("agent is already running %d/%d task(s)", running, limit),
		map[string]string{"running": strconv.Itoa(running), "limit": strconv.Itoa(limit)})
}

// checkFolderCapacity reports whether environmentID/folderID is free for a
// new conversation to start working in, independently of which agent it
// belongs to.
//
// This exists as its own constraint, separate from checkParallelismCapacity,
// because the per-agent limit alone doesn't protect a shared folder from
// every way it can actually be shared:
//   - Two different agents can have the same DefaultEnvironmentID (nothing
//     stops a project from pointing two agents at one persistent checkout).
//   - StartChatSession accepts an explicit environment_id/folder_id
//     override, so even one agent's own conversations can be aimed at a
//     folder that isn't its configured default — one this exact check has
//     never seen before and has no per-agent counter for.
//
// "Free" is not just an exact folderID match: the repository query behind
// CountRunningConversationsInFolder also counts a conversation running in
// any ANCESTOR or DESCENDANT of folderID within the same environment.
// environment_folders.path is an absolute filesystem path inside the
// environment's shared container — a parent folder and anything nested
// inside it are the same directory tree on disk, so a conversation running
// in the parent is already touching whatever a conversation about to start
// in the child would touch, and vice versa; treating them as unrelated
// slots would just let the exact-match version of this same problem back
// in one level up (or down) the tree. A conversation with no specific
// folder set (environment_folder_id NULL) is treated as spanning the whole
// environment — see folderOverlapPredicate on the repository side for the
// exact predicate.
//
// Both agent capacity and folder capacity must hold for a dispatch to
// proceed — see checkDispatchCapacity, which combines them. onBusy mirrors
// checkParallelismCapacity's contract exactly: OnBusyForce always returns
// (true, nil); OnBusyQueue returns (false, nil) instead of erroring so the
// caller holds the trigger in agent_pending_triggers rather than publishing
// it; "" (ask, the default) returns a non-nil *apierr.Error
// (CodeAgentEnvironmentFolderBusy) instead, with nothing created or
// mutated yet.
func (s *Service) checkFolderCapacity(ctx context.Context, environmentID uuid.UUID, folderID *uuid.UUID, onBusy string) (dispatchNow bool, err error) {
	if onBusy == agentdom.OnBusyForce {
		return true, nil
	}
	occupied, err := s.repo.CountRunningConversationsInFolder(ctx, environmentID, folderID)
	if err != nil {
		return false, err
	}
	if occupied == 0 {
		return true, nil
	}
	if onBusy == agentdom.OnBusyQueue {
		return false, nil
	}
	return false, apierr.NewWithDetails(apierr.CodeAgentEnvironmentFolderBusy,
		"another conversation is already running in this environment folder",
		map[string]string{"environment_id": environmentID.String()})
}

// checkDispatchCapacity is checkParallelismCapacity extended with the
// independent folder constraint checkFolderCapacity enforces — the single
// entry point every dispatch decision in this file should call instead of
// checkParallelismCapacity directly, so neither constraint can be
// accidentally skipped. envID nil (the default ephemeral per-conversation
// sandbox, or a global-chat conversation, which never has one at all) skips
// the folder check entirely — there's no shared folder to protect.
//
// The agent check runs first and short-circuits: if it already fails (or
// already produced the "ask" apierr.Error), that's returned as-is without
// ever touching the folder — same posture as checkFolderCapacity itself,
// just composed. This does mean a caller blocked by both constraints at
// once sees only the agent-limit message, never both; that's an acceptable
// simplification; either message correctly directs the human to the same
// on_busy=queue|force retry.
func (s *Service) checkDispatchCapacity(ctx context.Context, agentID uuid.UUID, envID, folderID *uuid.UUID, onBusy string) (dispatchNow bool, err error) {
	dispatchNow, err = s.checkParallelismCapacity(ctx, agentID, onBusy)
	if err != nil || !dispatchNow || envID == nil {
		return dispatchNow, err
	}
	return s.checkFolderCapacity(ctx, *envID, folderID, onBusy)
}

// flattenPayload narrows a publishTrigger-shaped payload to the flat string
// map agentdom.PendingTrigger.Payload stores — every value ever placed in
// one of these payloads is already a string (see publishChatTrigger et al.),
// so this never actually drops anything; the map[string]any typing exists
// only because AppendFlat's signature predates PendingTrigger.
func flattenPayload(payload map[string]any) map[string]string {
	out := make(map[string]string, len(payload))
	for k, v := range payload {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

// claimQueuedForDispatch atomically flips convID from "queued" to "running"
// immediately before its trigger is actually published to
// StreamAgentTriggers — the last step before a conversation's trigger is
// handed to agent-runner, for every path that hasn't already claimed it via
// some other CAS (SendChatMessage/SendGlobalChatMessage's own
// ClaimConversationStatus calls in their paused/terminal resume branches
// already do this, so they pass needsClaim=false to deliverTrigger instead
// of calling this twice).
//
// This exists to close three races, all only possible because a "queued"
// conversation's status doesn't become "running" until agent-runner itself
// picks the trigger off the stream — an inherently asynchronous, unbounded
// delay relative to the moment services/api decides to publish:
//
//  1. worker.AgentQueueConsumer reads StreamAgentConversationStatus with
//     at-least-once delivery (a Valkey Streams consumer group). If it
//     crashes after AdvanceQueue successfully dispatches a pending trigger
//     but before acking that message, the same terminal-status event is
//     redelivered and AdvanceQueue runs again. Without this claim,
//     CountRunningConversations would still read the just-dispatched
//     conversation as "queued" (agent-runner hasn't reached it yet) and
//     the redelivery would dispatch a second one for the same single freed
//     slot. With it, the first dispatch's claim has already flipped that
//     conversation to "running" by the time any redelivery re-measures
//     capacity, so the redelivered call correctly sees no room.
//  2. StopConversation can run concurrently with AdvanceQueue dequeuing the
//     very conversation being stopped (DeletePendingTriggerByConversationID
//     blocks on the same row AdvanceQueue's SELECT ... FOR UPDATE SKIP
//     LOCKED already holds). Without a conditional claim, AdvanceQueue would
//     unconditionally publish the trigger regardless of what StopConversation
//     just did to the row. With it, whichever of the two actually reaches
//     the conversation's status column first wins: if StopConversation's
//     write to "stopped" lands first, this claim fails (current status
//     isn't "queued" anymore) and the trigger is correctly never published.
//  3. Two concurrent dispatches for the SAME agent — a burst of
//     task_assigned triggers landing at once, or two API replicas each
//     independently running AdvanceQueue off two different terminal-status
//     events for that agent — can both read "running < limit" from
//     checkParallelismCapacity's plain count before either has actually
//     claimed a row, and both proceed. See
//     ClaimQueuedForDispatch's doc comment on the repository side for how
//     the atomic re-verification below closes this one; a plain
//     ClaimConversationStatus call here, keyed only on convID, has no way
//     to know about a sibling conversation racing it for the same agent.
//
// A false return means one of those three: something already moved convID
// out of "queued", or the agent's already back at capacity by the time this
// runs — either way the caller must not publish. atCapacity distinguishes
// the two "false" cases (see ClaimQueuedForDispatch's repository-side doc
// comment): a caller MUST treat atCapacity=true as "still queued, needs to
// be re-queued for a future retry," never as "gone for good" the way a lost
// StopConversation race is — conflating them strands the conversation
// "queued" forever with nothing left anywhere to ever advance it again.
func (s *Service) claimQueuedForDispatch(ctx context.Context, agentID, convID uuid.UUID) (claimed, atCapacity bool, err error) {
	agent, err := s.repo.FindAgentByID(ctx, agentID)
	if err != nil {
		return false, false, err
	}
	return s.repo.ClaimQueuedForDispatch(ctx, convID, agentID, effectiveParallelismLimit(agent))
}

// deliverTrigger publishes topic/payload immediately if dispatchNow (the
// verdict a prior checkParallelismCapacity call already reached), otherwise
// persists it as a PendingTrigger for AdvanceQueue to replay once a running
// slot frees up — see PendingTrigger's doc comment.
//
// needsClaim must be true for a conversation still sitting at its
// just-created "queued" status (every fresh-create path: StartChatSession,
// StartGlobalChatSession, dispatchOrEnqueue's non-interactive triggers, and
// SendChatMessage/SendGlobalChatMessage's own conv==nil branch) — see
// claimQueuedForDispatch's doc comment for why. false for a conversation
// that has already been atomically claimed by the caller's own
// ClaimConversationStatus call (SendChatMessage/SendGlobalChatMessage's
// paused/terminal resume branches, which claim straight to "running" or
// "queued" depending on dispatchNow before ever reaching here) — claiming
// again here would simply fail (current status is already "running", not
// "queued") and wrongly suppress a publish that was already correctly
// authorized.
// envID/folderID are recorded on the PendingTrigger when dispatchNow is
// false so DequeueOldestPendingTriggerForFolder can later find this trigger
// by its target folder, not just by agent_id — see checkFolderCapacity's
// doc comment for why a trigger can be blocked by folder occupancy even
// when its own agent has room. nil for a trigger with no environment (the
// default ephemeral sandbox, or global chat).
func (s *Service) deliverTrigger(ctx context.Context, agentID, convID uuid.UUID, dispatchNow, needsClaim bool, topic string, payload map[string]any, envID, folderID *uuid.UUID) error {
	if dispatchNow {
		if needsClaim {
			claimed, atCapacity, err := s.claimQueuedForDispatch(ctx, agentID, convID)
			if err != nil {
				return err
			}
			if atCapacity {
				// Still "queued" — the agent's free-slot count came up
				// short on the atomic re-check, i.e. this exact conversation
				// lost the race checkParallelismCapacity's earlier plain
				// count couldn't see coming. It has no agent_pending_triggers
				// row yet (this is the fresh-dispatch path — a row only
				// exists once we ourselves create one), so persisting one
				// now is the only thing that keeps AdvanceQueue able to find
				// and retry it later — see ClaimQueuedForDispatch's doc
				// comment on why silently dropping it here would strand the
				// conversation "queued" forever.
				return s.enqueuePendingTrigger(ctx, agentID, convID, topic, payload, envID, folderID)
			}
			if !claimed {
				// Something else (StopConversation, most likely) already
				// moved this conversation out of "queued" — never publish a
				// trigger for a conversation that's no longer waiting to
				// start.
				return nil
			}
		}
		if err := s.publishTrigger(ctx, topic, payload); err != nil {
			return s.revertFailedDispatch(ctx, agentID, convID, topic, payload, envID, folderID, err)
		}
		return nil
	}
	return s.enqueuePendingTrigger(ctx, agentID, convID, topic, payload, envID, folderID)
}

// enqueuePendingTrigger persists topic/payload as a PendingTrigger for
// AdvanceQueue/AdvanceFolderQueue to replay later — the shared tail of
// every place that decides a trigger can't be dispatched right now
// (deliverTrigger's own !dispatchNow and atCapacity branches, and
// revertFailedDispatch's best-effort recovery).
func (s *Service) enqueuePendingTrigger(ctx context.Context, agentID, convID uuid.UUID, topic string, payload map[string]any, envID, folderID *uuid.UUID) error {
	return s.repo.CreatePendingTrigger(ctx, &agentdom.PendingTrigger{
		ID:                  uuid.New(),
		AgentID:             agentID,
		ConversationID:      convID,
		Topic:               topic,
		Payload:             flattenPayload(payload),
		EnvironmentID:       envID,
		EnvironmentFolderID: folderID,
		CreatedAt:           time.Now(),
	})
}

// revertFailedDispatch best-effort undoes a claim that already moved convID
// to "running" when the publishTrigger call immediately following it
// failed. Without this, convID would be stranded "running" forever with
// its parallelism slot permanently leaked: nothing else ever revisits a
// conversation already sitting at "running" (see
// CountRunningConversations, which would keep counting it against
// ParallelismLimit indefinitely), and — for the AdvanceQueue/
// AdvanceFolderQueue callers specifically — its agent_pending_triggers row
// is already gone by this point (dequeued before the claim even ran), so
// there is nothing left anywhere durably recording that this trigger still
// needs to be sent.
//
// This can't help a hard process crash landing in this same window —
// nothing runs compensating code after that — but it does recover the far
// more likely failure mode in practice: publishTrigger's own Valkey call
// erroring out (a network blip, Valkey briefly unavailable) without the
// process itself dying, which a crash-only analysis would otherwise still
// leave as a silent, permanent slot leak.
//
// Reverts to "queued" and persists a fresh PendingTrigger unconditionally,
// regardless of which status convID was actually claimed FROM
// (queued/paused/finished/failed/stopped) — "queued" correctly describes
// "waiting to be dispatched" either way, and AdvanceQueue/AdvanceFolderQueue
// redeliver a PendingTrigger by re-resolving everything fresh (see
// dispatchPendingTrigger's own doc comment), so this doesn't need to
// distinguish where convID came from to retry it correctly.
func (s *Service) revertFailedDispatch(ctx context.Context, agentID, convID uuid.UUID, topic string, payload map[string]any, envID, folderID *uuid.UUID, publishErr error) error {
	reverted, revertErr := s.repo.ClaimConversationStatus(ctx, convID,
		string(agentdom.ConversationStatusRunning), string(agentdom.ConversationStatusQueued))
	if revertErr != nil {
		return fmt.Errorf("publishTrigger failed for conversation %s (%w) and reverting it to queued also failed: %v", convID, publishErr, revertErr)
	}
	if !reverted {
		// Something else (StopConversation, most plausibly) already moved
		// convID out of "running" between the failed publish and this
		// revert attempt — leave whatever it's now at alone rather than
		// overwrite it back to "queued".
		return publishErr
	}
	if createErr := s.enqueuePendingTrigger(ctx, agentID, convID, topic, payload, envID, folderID); createErr != nil {
		return fmt.Errorf("publishTrigger failed for conversation %s (%w) and re-queueing it also failed: %v", convID, publishErr, createErr)
	}
	return publishErr
}

// dispatchPendingTrigger resolves pending's conversation fresh, atomically
// claims it, and publishes its trigger — the common tail of AdvanceQueue and
// AdvanceFolderQueue, once each has separately confirmed pending is
// actually dispatchable (both its agent's ParallelismLimit and its target
// folder's occupancy, whichever axis that particular caller owns — see
// checkDispatchCapacity's doc comment on why the two are independent).
// Returns (true, nil) once genuinely dispatched, (false, nil) if the claim
// lost a race (see claimQueuedForDispatch) — the caller should treat that
// as "this item is gone for good, try something else," never as an error
// and never by putting it back.
//
// pending's own agent_pending_triggers row is already gone by the time this
// runs (DequeueOldestPendingTrigger[ForFolder] deletes it as part of the
// dequeue itself, before the caller even decides whether pending is
// dispatchable) — so a publish failure here has nothing left to fall back
// on except revertFailedDispatch's best-effort claim-and-recreate. See that
// method's doc comment for exactly what it does and doesn't cover.
// Returns (dispatched, atCapacity, err). atCapacity means the claim below
// found pending's own agent back at capacity on its atomic re-check —
// pending has already been re-persisted to agent_pending_triggers (its
// original row is gone, deleted at dequeue) with its original
// ID/CreatedAt/Payload preserved, same as requeueSkipped, so it keeps its
// FIFO position — but this call itself dispatched nothing. See
// ClaimQueuedForDispatch's doc comment for why this MUST be re-queued
// rather than treated the same as a lost StopConversation race: unlike
// that case, pending is still perfectly valid, just temporarily blocked.
// AdvanceQueue and AdvanceFolderQueue react to atCapacity differently — see
// their own call sites — since only AdvanceQueue can assume every other
// item behind pending in the SAME agent's queue is equally blocked.
func (s *Service) dispatchPendingTrigger(ctx context.Context, pending *agentdom.PendingTrigger) (dispatched, atCapacity bool, err error) {
	conv, err := s.repo.FindConversationByID(ctx, pending.ConversationID)
	if err != nil {
		return false, false, err
	}
	// Re-resolve the conversation's environment/folder fresh rather than
	// trust the environment_id/workdir snapshot captured in pending.Payload
	// back when it was first queued — mirrors resolveWorkdirForConversation's
	// own doc comment ("needed on every trigger a conversation publishes,
	// not just the first"): the environment or folder it named could have
	// been deleted, or its workdir path changed, in however long this sat
	// in the backlog. Done before claiming below, same reasoning
	// SendChatMessage's own doc comment gives for validating workdir
	// resolution before its own ClaimConversationStatus call — a claim that
	// then failed resolution would otherwise be stuck at "running" with
	// nothing ever published to move it along.
	// The allowlist may have been narrowed while this sat in the queue: fail
	// the conversation and drop the trigger.
	if conv.ProjectID != uuid.Nil {
		err := s.requireProjectAllowed(ctx, conv.ProjectID, pending.AgentID)
		if errors.Is(err, agentdom.ErrProjectNotAllowed) {
			claimed, claimErr := s.repo.ClaimConversationStatus(ctx, conv.ID,
				string(agentdom.ConversationStatusQueued), string(agentdom.ConversationStatusFailed))
			if claimErr != nil {
				return false, false, claimErr
			}
			if claimed {
				// Best-effort, mirrors stopConversation's identical publish:
				// tells worker.AutomationConsumer this conversation reached a
				// terminal status, so a trigger_ai_agent graph walk waiting on
				// it doesn't stay paused forever just because this one failed
				// via the narrowed allowlist instead of an explicit stop.
				_ = s.publisher.AppendFlat(ctx, events.StreamAgentConversationStatus, map[string]any{
					"conversation_id": conv.ID.String(),
					"status":          string(agentdom.ConversationStatusFailed),
				})
			}
			return false, false, nil
		}
		if err != nil {
			return false, false, err
		}
	}
	envID, workdir, err := s.resolveWorkdirForConversation(ctx, conv.ProjectID, conv)
	if err != nil {
		return false, false, err
	}
	claimed, atCapacity, err := s.claimQueuedForDispatch(ctx, pending.AgentID, pending.ConversationID)
	if err != nil {
		return false, false, err
	}
	if atCapacity {
		return false, true, s.repo.CreatePendingTrigger(ctx, pending)
	}
	if !claimed {
		return false, false, nil
	}
	payload := make(map[string]any, len(pending.Payload))
	for k, v := range pending.Payload {
		payload[k] = v
	}
	if envID != nil {
		payload["environment_id"] = envID.String()
		payload["workdir"] = workdir
	} else {
		delete(payload, "environment_id")
		delete(payload, "workdir")
	}
	if err := s.publishTrigger(ctx, pending.Topic, payload); err != nil {
		// See revertFailedDispatch's doc comment. false, not true: the
		// revert (when it succeeds) puts pending.ConversationID back to
		// "queued" and recreates its PendingTrigger row, so it was NOT
		// actually dispatched — the caller (AdvanceQueue/AdvanceFolderQueue)
		// must not count it, though in practice it stops on the non-nil
		// error before that distinction would even matter.
		return false, false, s.revertFailedDispatch(ctx, pending.AgentID, pending.ConversationID, pending.Topic, payload, envID, conv.EnvironmentFolderID, err)
	}
	return true, false, nil
}

// requeueSkipped re-persists every PendingTrigger AdvanceQueue/
// AdvanceFolderQueue dequeued but decided NOT to dispatch this call (the
// other axis's constraint — folder occupancy for AdvanceQueue, agent
// capacity for AdvanceFolderQueue — wasn't satisfied). Each is reinserted
// with its original ID/CreatedAt/Payload unchanged, so it lands back at
// exactly its original FIFO position rather than losing its place in line.
//
// Why dequeue-then-maybe-reinsert instead of a non-destructive peek: a
// dequeued-but-not-yet-reinserted item is temporarily invisible to the next
// DequeueOldestPendingTrigger[ForFolder] call within the SAME loop — which
// is exactly what lets that next call reach a *different* item behind it
// instead of re-dequeuing the same stuck one forever (an oldest-first
// query would otherwise always return the same head-of-queue item again
// immediately after a plain "skip and continue"). Called from a defer so
// every return path — including an error return — still puts skipped items
// back rather than losing them.
func (s *Service) requeueSkipped(ctx context.Context, skipped []*agentdom.PendingTrigger, errp *error) {
	for _, p := range skipped {
		if err := s.repo.CreatePendingTrigger(ctx, p); err != nil && *errp == nil {
			*errp = err
		}
	}
}

// AdvanceQueue dispatches up to maxDispatch of agentID's queued conversations
// (agent_pending_triggers, oldest first), never exceeding its free
// running-slot count, and reports how many it actually dispatched.
//
// maxDispatch is the caller's own bound on how many slots just became free,
// since running (CountRunningConversations) never reflects a conversation
// this call just dispatched — agent-runner flips it to "running"
// asynchronously, only once it actually reads the trigger off the stream —
// so re-deriving free capacity from a fresh count on every loop iteration
// would understate how many are already spoken for and over-dispatch. Two
// callers: worker.AgentQueueConsumer passes 1 for every conversation of
// agentID's that reaches a terminal status (exactly one slot freed per
// event); UpdateAgent/UpdateGlobalAgent pass the exact size of a
// ParallelismLimit increase (freeing that many slots at once, with no
// per-slot event to react to individually). Safe to call speculatively —
// returns (0, nil) if nothing is queued or there's no free slot at all.
//
// This only advances agentID's OWN queue, gated by its own ParallelismLimit
// — a dequeued item whose target folder is occupied by a conversation
// belonging to some OTHER agent is set aside (see requeueSkipped) rather
// than dispatched; AdvanceFolderQueue is what re-tries those once that
// folder actually frees up, from whichever agent's queue they're sitting in.
func (s *Service) AdvanceQueue(ctx context.Context, agentID uuid.UUID, maxDispatch int) (dispatched int, err error) {
	if maxDispatch <= 0 {
		return 0, nil
	}
	agent, err := s.repo.FindAgentByID(ctx, agentID)
	if err != nil {
		return 0, err
	}
	limit := effectiveParallelismLimit(agent)
	running, err := s.repo.CountRunningConversations(ctx, agentID)
	if err != nil {
		return 0, err
	}

	var skipped []*agentdom.PendingTrigger
	// Wrapped in a closure, not `defer s.requeueSkipped(ctx, skipped, &err)`
	// directly: a bare defer call evaluates its arguments immediately, which
	// would capture skipped's value right here (still empty) rather than
	// whatever the loop below eventually appends to it. The closure defers
	// reading skipped until the function actually returns.
	defer func() { s.requeueSkipped(ctx, skipped, &err) }()

	for dispatched < maxDispatch && running+dispatched < limit {
		pending, dequeueErr := s.repo.DequeueOldestPendingTrigger(ctx, agentID)
		if dequeueErr != nil {
			return dispatched, dequeueErr
		}
		if pending == nil {
			return dispatched, nil
		}

		if pending.EnvironmentID != nil {
			folderFree, capErr := s.checkFolderCapacity(ctx, *pending.EnvironmentID, pending.EnvironmentFolderID, agentdom.OnBusyQueue)
			if capErr != nil {
				return dispatched, capErr
			}
			if !folderFree {
				// Occupied by some other agent's conversation right now —
				// not this agent's queue to solve; AdvanceFolderQueue will
				// retry this exact item once that folder frees up.
				skipped = append(skipped, pending)
				continue
			}
		}

		ok, atCapacity, dispatchErr := s.dispatchPendingTrigger(ctx, pending)
		if dispatchErr != nil {
			return dispatched, dispatchErr
		}
		if atCapacity {
			// dispatchPendingTrigger already re-queued pending. Unlike the
			// folder-blocked case above, there's no point trying another
			// item from this SAME agent's own queue — every one of them
			// would hit the exact same agent-wide capacity, just re-verified
			// by a fresh atomic re-check instead of this loop's own
			// (evidently now stale) running/limit snapshot.
			return dispatched, nil
		}
		if !ok {
			continue
		}
		dispatched++
	}
	return dispatched, nil
}

// AdvanceFolderQueue dispatches at most one conversation waiting on
// environmentID/folderID once it becomes free — the folder-occupancy
// counterpart to AdvanceQueue's per-agent counter, called whenever a
// conversation attached to a static environment reaches a terminal status
// (alongside that conversation's own AdvanceQueue call — see
// worker.AgentQueueConsumer.handle), since whichever agent is queued
// waiting on the now-free folder might not be the same agent whose
// conversation just vacated it.
//
// Unlike AdvanceQueue there's no maxDispatch/limit parameter: a folder can
// only ever host one running conversation at a time (checkFolderCapacity's
// whole point), so at most one dispatch out of this call is ever
// meaningful regardless of how many terminal events arrive. Returns whether
// it actually dispatched something.
func (s *Service) AdvanceFolderQueue(ctx context.Context, environmentID uuid.UUID, folderID *uuid.UUID) (dispatchedOne bool, err error) {
	var skipped []*agentdom.PendingTrigger
	// Wrapped in a closure, not `defer s.requeueSkipped(ctx, skipped, &err)`
	// directly: a bare defer call evaluates its arguments immediately, which
	// would capture skipped's value right here (still empty) rather than
	// whatever the loop below eventually appends to it. The closure defers
	// reading skipped until the function actually returns.
	defer func() { s.requeueSkipped(ctx, skipped, &err) }()

	for {
		// DequeueOldestPendingTriggerForFolder matches by path overlap (see
		// folderOverlapPredicate on the repository side), so a candidate it
		// returns can legitimately name a *different* folder than
		// folderID — a parent, a child, or the same one. That means its own
		// occupancy can't be assumed free just because folderID itself is:
		// two unrelated siblings both nested under folderID neither overlap
		// each other nor need to wait on one another, so this re-checks
		// each candidate's own folder fresh instead of gating the whole
		// call on folderID's — a single upfront check here would wrongly
		// skip a genuinely dispatchable sibling whenever folderID's parent
		// scope also happens to overlap some unrelated still-running
		// conversation.
		pending, dequeueErr := s.repo.DequeueOldestPendingTriggerForFolder(ctx, environmentID, folderID)
		if dequeueErr != nil {
			return dispatchedOne, dequeueErr
		}
		if pending == nil {
			return dispatchedOne, nil
		}

		folderFree, capErr := s.checkFolderCapacity(ctx, environmentID, pending.EnvironmentFolderID, agentdom.OnBusyQueue)
		if capErr != nil {
			return dispatchedOne, capErr
		}
		if !folderFree {
			// Something else still overlaps THIS candidate's own folder
			// (not necessarily folderID) — leave it queued.
			skipped = append(skipped, pending)
			continue
		}

		agentOK, agentErr := s.checkParallelismCapacity(ctx, pending.AgentID, agentdom.OnBusyQueue)
		if agentErr != nil {
			return dispatchedOne, agentErr
		}
		if !agentOK {
			// Its folder is free, but the item's own agent isn't right
			// now — not this call's constraint to solve; that agent's own
			// AdvanceQueue call will retry this exact item once ITS slot
			// frees up.
			skipped = append(skipped, pending)
			continue
		}

		// atCapacity intentionally ignored here (unlike AdvanceQueue's own
		// call site): dispatchPendingTrigger already re-queued pending
		// either way, and "its own agent has no room" is exactly the same
		// "try the next item, could be a different agent" outcome as any
		// other reason ok came back false.
		ok, _, dispatchErr := s.dispatchPendingTrigger(ctx, pending)
		if dispatchErr != nil {
			return dispatchedOne, dispatchErr
		}
		if !ok {
			continue
		}
		return true, nil
	}
}

// dispatchOrEnqueue combines checkParallelismCapacity and deliverTrigger for
// every non-interactive trigger (task_assigned, comment_mention,
// description_write, automation_message) — there's no human synchronously
// waiting for a reply on any of these, so it's always fine to silently queue
// (agentdom.OnBusyQueue) rather than ask.
// envID/folderID are the conversation's already-resolved environment/folder
// (nil for the default ephemeral sandbox) — passed through to
// checkDispatchCapacity so a shared folder blocks dispatch the same way an
// agent-at-capacity does, and recorded on the PendingTrigger if this ends
// up queued (see deliverTrigger's doc comment).
//
// It also stores the trigger on the conversation (SaveConversationTrigger)
// so RetryConversation can replay it. Best-effort: a failure to store it
// only means this conversation can't be retried later, which must not stop
// it from running now.
func (s *Service) dispatchOrEnqueue(ctx context.Context, agentID, convID uuid.UUID, topic string, payload map[string]any, envID, folderID *uuid.UUID) error {
	_ = s.repo.SaveConversationTrigger(ctx, convID, topic, flattenPayload(payload))
	dispatchNow, err := s.checkDispatchCapacity(ctx, agentID, envID, folderID, agentdom.OnBusyQueue)
	if err != nil {
		return err
	}
	// needsClaim=true: every caller of dispatchOrEnqueue just created convID
	// fresh (still "queued"), never claimed by anything else yet.
	return s.deliverTrigger(ctx, agentID, convID, dispatchNow, true, topic, payload, envID, folderID)
}

// environmentID/workdir, when non-nil/non-empty, tell agent-runner which
// static environment (and folder within it) this conversation is attached
// to — see resolveChatEnvironment/resolveWorkdirForConversation's doc
// comments for how callers resolve them, and
// docs/ai-agent/environment-management.md's "Conversation attach path"
// section for how agent-runner's decode.go/coldStartEnvironment consume
// them.
// needsClaim: see deliverTrigger's doc comment — true from StartChatSession
// and SendChatMessage's own conv==nil branch (a freshly-created, never
// claimed conversation), false from SendChatMessage's paused/terminal
// resume branches (already atomically claimed by their own
// ClaimConversationStatus call before reaching here).
// folderID is environmentID's resolved folder — nil whenever environmentID
// is, and otherwise threaded through to deliverTrigger purely so a queued
// trigger records which folder it's waiting on (see that method's doc
// comment); it plays no role in the payload itself, which only ever named
// the resolved workdir path.
func (s *Service) publishChatTrigger(ctx context.Context, agentID, convID, sessionID, projectID, memberID uuid.UUID, message string, repoPluginIDs []string, environmentID, folderID *uuid.UUID, workdir string, contextItems []agentdom.ContextItemRef, dispatchNow, needsClaim bool) error {
	payload := map[string]any{
		"conversation_id": convID.String(),
		"project_id":      projectID.String(),
		"agent_id":        agentID.String(),
		"chat_session_id": sessionID.String(),
		"actor_member_id": memberID.String(),
		"trigger_type":    "chat_message",
		"message":         message,
		"repo_plugin_ids": strings.Join(repoPluginIDs, ","),
	}
	if environmentID != nil {
		payload["environment_id"] = environmentID.String()
		payload["workdir"] = workdir
	}
	if len(contextItems) > 0 {
		b, _ := json.Marshal(contextItems)
		payload["context_items"] = string(b)
	}
	return s.deliverTrigger(ctx, agentID, convID, dispatchNow, needsClaim, events.TopicAgentChatMessage, payload, environmentID, folderID)
}

// publishGlobalChatTrigger is publishChatTrigger's global-chat sibling — no
// project_id, actor identified by actor_account_id, and repo_plugin_ids
// omitted entirely (repo/PR tools are excluded from global-chat
// conversations; see the Global Conversations section's doc comment).
// needsClaim: see publishChatTrigger's identical doc comment.
func (s *Service) publishGlobalChatTrigger(ctx context.Context, agentID, convID, sessionID, actorAccountID uuid.UUID, message string, contextItems []agentdom.ContextItemRef, dispatchNow, needsClaim bool) error {
	payload := map[string]any{
		"conversation_id":  convID.String(),
		"agent_id":         agentID.String(),
		"chat_session_id":  sessionID.String(),
		"actor_account_id": actorAccountID.String(),
		"trigger_type":     "chat_message",
		"message":          message,
	}
	if len(contextItems) > 0 {
		b, _ := json.Marshal(contextItems)
		payload["context_items"] = string(b)
	}
	// envID/folderID both nil: global chat never attaches to a static
	// environment (a global-scope agent can't have DefaultEnvironmentID —
	// see Agent.DefaultEnvironmentID's doc comment — and StartGlobalChatSession
	// has no per-conversation override for it either).
	return s.deliverTrigger(ctx, agentID, convID, dispatchNow, needsClaim, events.TopicAgentChatMessage, payload, nil, nil)
}
