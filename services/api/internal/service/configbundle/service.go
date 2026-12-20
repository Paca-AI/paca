// Package configbundle implements export, preview and apply of
// paca.config/v1 configuration bundles for Agents and Automations.
//
// Export reads Agents and Automations and writes configuration only: env
// values, keys, tokens and webhook secrets never leave the instance. Preview
// and apply read an uploaded bundle, validate it, and map it onto the
// destination project (handle conflicts, roles, environment, model
// availability and Automation graph references). Apply writes the whole
// bundle in one database transaction; imported Automations are inactive.
package configbundle

import (
	"context"
	"time"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
	environmentdom "github.com/Paca-AI/api/internal/domain/environment"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
)

// AgentRepository is the part of the agent store a bundle needs. It is
// satisfied by *postgres.AgentRepository.
type AgentRepository interface {
	// FindVisibleAgentsInProject returns those of agentIDs visible in the
	// project, each with its MCP servers, skills and env vars.
	FindVisibleAgentsInProject(ctx context.Context, projectID uuid.UUID, agentIDs []uuid.UUID) (map[uuid.UUID]*agentdom.Agent, error)
	// LiveHandlesTaken returns those of handles that a live agent in the
	// workspace holds (handles are unique workspace-wide).
	LiveHandlesTaken(ctx context.Context, handles []string) (map[string]bool, error)
	// ImportAgents inserts every agent with its membership, roles, MCP
	// servers, skills and env vars in one transaction.
	ImportAgents(ctx context.Context, imports []agentdom.ImportAgent) error
}

// AutomationRepository is the part of the automation store a bundle needs.
// It is satisfied by *postgres.AutomationRepository.
type AutomationRepository interface {
	ListAllAutomations(ctx context.Context, projectID uuid.UUID, status *automationdom.Status) ([]*automationdom.Automation, error)
	LoadGraph(ctx context.Context, automationID uuid.UUID) (*automationdom.Graph, error)
}

// AgentMemberFinder resolves project-member IDs that belong to visible
// Agents, so exporting an Automation can include the Agents it references.
// Optional: without it, exporting an Automation does not auto-include Agents.
type AgentMemberFinder interface {
	VisibleAgentIDsForProjectMembers(ctx context.Context, projectID uuid.UUID, memberIDs []uuid.UUID) (map[uuid.UUID]uuid.UUID, error)
	ProjectMemberIDsInProject(ctx context.Context, projectID uuid.UUID, memberIDs []uuid.UUID) (map[uuid.UUID]bool, error)
}

// MemberFinder resolves the importing user to the project membership used for
// Automation.CreatedBy. Optional: without it, imported automations have no
// creator. It is satisfied by *postgres.ProjectRepository.
type MemberFinder interface {
	FindMember(ctx context.Context, projectID, accountID uuid.UUID) (*projectdom.ProjectMember, error)
}

// BundleWriter writes imported Agents and Automations in ONE transaction.
// Optional when a bundle only contains Agents; required when it contains an
// Automation. It is satisfied by *postgres.ConfigBundleRepository.
type BundleWriter interface {
	ImportBundle(ctx context.Context, agents []agentdom.ImportAgent, automations []automationdom.ImportAutomation) error
}

// EnvironmentFinder resolves a static environment by id. Optional: without
// it, a chosen environment is trusted to belong to the project.
type EnvironmentFinder interface {
	FindEnvironmentByID(ctx context.Context, id uuid.UUID) (*environmentdom.Environment, error)
}

// ModelChecker reports whether the destination knows an LLM model.
// Optional: without it, model availability is not checked.
type ModelChecker interface {
	HasModel(ctx context.Context, provider, model string) (bool, error)
}

// MembersCacheInvalidator clears the project member cache after an import so
// the new agents appear immediately. Optional.
type MembersCacheInvalidator interface {
	InvalidateMembersCache(ctx context.Context, projectID uuid.UUID) error
}

// SecretEncryptor encrypts at-rest secrets with the instance key. Required to
// persist imported env var names (their values are placeholders until the
// importer fills them in).
type SecretEncryptor interface {
	Encrypt(plaintext string) (string, error)
}

// Service implements bundle export, preview and apply.
type Service struct {
	agents       AgentRepository
	automations  AutomationRepository
	agentMembers AgentMemberFinder
	members      MemberFinder
	writer       BundleWriter
	envs         EnvironmentFinder
	models       ModelChecker
	membersCache MembersCacheInvalidator
	encryptor    SecretEncryptor
	now          func() time.Time
	newID        func() uuid.UUID
}

// New builds the service on the agent repository; the optional collaborators
// are added with the With* methods.
func New(agents AgentRepository) *Service {
	return &Service{agents: agents, now: time.Now, newID: uuid.New}
}

// WithAutomationRepository enables Automation export and dependent-Automation
// discovery.
func (s *Service) WithAutomationRepository(a AutomationRepository) *Service {
	s.automations = a
	return s
}

// WithAgentMemberFinder lets Automation export include referenced Agents.
func (s *Service) WithAgentMemberFinder(f AgentMemberFinder) *Service {
	s.agentMembers = f
	return s
}

// WithMemberFinder resolves the importing actor's project membership.
func (s *Service) WithMemberFinder(f MemberFinder) *Service {
	s.members = f
	return s
}

// WithBundleWriter lets apply write Agents and Automations atomically.
func (s *Service) WithBundleWriter(w BundleWriter) *Service {
	s.writer = w
	return s
}

// WithEnvironmentFinder validates a chosen default environment.
func (s *Service) WithEnvironmentFinder(e EnvironmentFinder) *Service {
	s.envs = e
	return s
}

// WithModelChecker checks that an llm_model exists at the destination.
func (s *Service) WithModelChecker(m ModelChecker) *Service {
	s.models = m
	return s
}

// WithMembersCacheInvalidator clears the member cache after an import.
func (s *Service) WithMembersCacheInvalidator(m MembersCacheInvalidator) *Service {
	s.membersCache = m
	return s
}

// WithEncryptor lets an import persist env var names with a placeholder
// value. Without it, a bundle carrying env vars is refused at apply.
func (s *Service) WithEncryptor(e SecretEncryptor) *Service {
	s.encryptor = e
	return s
}

// ImportOptions are the destination-side choices a preview or apply makes.
type ImportOptions struct {
	// HandleOverrides renames a bundle handle before the collision check:
	// bundle handle -> new handle.
	HandleOverrides map[string]string
	// RoleIDs are the project roles the imported agents receive. At least one
	// is required when the bundle contains Agents.
	RoleIDs []uuid.UUID
	// DefaultEnvironmentID is required for provider_cli agents and must be an
	// environment of the destination project.
	DefaultEnvironmentID *uuid.UUID
	// ActorID is the user performing the import.
	ActorID *uuid.UUID
}

// key returns the canonical bundle key of an Agent handle.
func key(handle string) string {
	return bundledom.CanonicalKey(bundledom.KindAgent, handle)
}
