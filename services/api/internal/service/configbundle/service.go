// Package configbundle implements export, preview and apply of
// paca.config/v1 configuration bundles for Agents.
//
// Export reads an Agent (and what belongs to it) and writes configuration only:
// env values and keys never leave the instance. Preview and apply read an
// uploaded bundle, validate it, and map it onto the destination project
// (handle conflicts, roles, environment, model availability). Apply writes the
// whole bundle in one database transaction.
package configbundle

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
	environmentdom "github.com/Paca-AI/api/internal/domain/environment"
)

// AgentRepository is the part of the agent store a bundle needs. It is
// satisfied by *postgres.AgentRepository.
type AgentRepository interface {
	FindVisibleAgentInProject(ctx context.Context, projectID, agentID uuid.UUID) (*agentdom.Agent, error)
	ListMCPServers(ctx context.Context, agentID uuid.UUID) ([]*agentdom.AgentMCPServer, error)
	ListSkills(ctx context.Context, agentID uuid.UUID) ([]*agentdom.AgentSkill, error)
	ListEnvVars(ctx context.Context, agentID uuid.UUID) ([]*agentdom.AgentEnvironmentVariable, error)
	// LiveHandleExists reports whether any live agent in the workspace holds
	// handle (handles are unique workspace-wide).
	LiveHandleExists(ctx context.Context, handle string) (bool, error)
	// ImportAgents inserts every agent with its membership, roles, MCP
	// servers, skills and env vars in one transaction.
	ImportAgents(ctx context.Context, imports []agentdom.ImportAgent) error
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
	agents    AgentRepository
	envs      EnvironmentFinder
	models    ModelChecker
	members   MembersCacheInvalidator
	encryptor SecretEncryptor
	now       func() time.Time
	newID     func() uuid.UUID
}

// New builds the service on the agent repository; the optional collaborators
// are added with the With* methods.
func New(agents AgentRepository) *Service {
	return &Service{agents: agents, now: time.Now, newID: uuid.New}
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
	s.members = m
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
	// is required, same as creating an agent by hand.
	RoleIDs []uuid.UUID
	// DefaultEnvironmentID is required for provider_cli agents and must be an
	// environment of the destination project.
	DefaultEnvironmentID *uuid.UUID
	// ActorID is the user performing the import.
	ActorID *uuid.UUID
}

// Export builds a bundle from the given agents of a project. Every agent must
// be visible in the project.
func (s *Service) Export(ctx context.Context, projectID uuid.UUID, agentIDs []uuid.UUID) (*bundledom.Bundle, error) {
	if len(agentIDs) == 0 {
		return nil, fmt.Errorf("export: at least one agent id is required")
	}
	if len(agentIDs) > bundledom.MaxResources {
		return nil, fmt.Errorf("export: %d agents, over the limit of %d", len(agentIDs), bundledom.MaxResources)
	}

	b := &bundledom.Bundle{
		Schema: bundledom.SchemaV1,
		Source: &bundledom.Source{ExportedAt: s.now().UTC().Format(time.RFC3339)},
	}
	// Every masked variable, by the string that names it. More than one
	// source under one string makes the bundle ambiguous.
	targets := map[string]map[bundledom.SecretTarget]struct{}{}
	keys := map[string]uuid.UUID{}

	for _, id := range agentIDs {
		a, err := s.agents.FindVisibleAgentInProject(ctx, projectID, id)
		if err != nil {
			return nil, fmt.Errorf("export agent %s: %w", id, err)
		}
		spec := bundledom.AgentSpec{Name: a.Name, Handle: a.Handle}
		switch a.AgentType {
		case agentdom.AgentTypeLLM:
			spec.AgentType = "llm"
			spec.LLMProvider = a.LLMProvider
			spec.LLMModel = a.LLMModel
			spec.LLMBaseURL = a.LLMBaseURL
			spec.SystemPrompt = a.SystemPrompt
		case agentdom.AgentTypeProviderCLI:
			spec.AgentType = "provider_cli"
			if a.CLIProvider != nil {
				spec.CLIProvider = *a.CLIProvider
			}
			spec.CLIModel = a.CLIModel
		default:
			return nil, fmt.Errorf("export agent %q: agent type %q cannot be exported", a.Handle, a.AgentType)
		}
		lim := &bundledom.Limits{
			Parallelism:    new(a.ParallelismLimit),
			MaxIterations:  new(a.MaxIterations),
			TimeoutMinutes: new(a.TimeoutMinutes),
		}
		spec.Limits = lim

		servers, err := s.agents.ListMCPServers(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("export agent %q mcp servers: %w", a.Handle, err)
		}
		for _, srv := range servers {
			if !srv.IsEnabled {
				continue
			}
			m := bundledom.MCPServer{Name: srv.ServerName, Type: srv.Transport, Args: srv.Args}
			if srv.Command != nil {
				m.Command = *srv.Command
			}
			if srv.URL != nil {
				m.URL = *srv.URL
			}
			for k := range srv.Env {
				m.Env = append(m.Env, bundledom.EnvVar{Key: k, Required: true})
				addTarget(targets, bundledom.SecretTarget{Key: key(a.Handle), Server: srv.ServerName, Var: k})
			}
			sort.Slice(m.Env, func(i, j int) bool { return m.Env[i].Key < m.Env[j].Key })
			spec.MCPServers = append(spec.MCPServers, m)
		}

		skills, err := s.agents.ListSkills(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("export agent %q skills: %w", a.Handle, err)
		}
		for _, sk := range skills {
			// Only inline skills travel; plugin-provided ones belong to the
			// destination's plugins.
			if sk.SkillSource != "inline" || !sk.IsEnabled {
				continue
			}
			spec.Skills = append(spec.Skills, bundledom.Skill{Name: sk.SkillName, Content: sk.SkillContent})
		}
		sort.Slice(spec.Skills, func(i, j int) bool { return spec.Skills[i].Name < spec.Skills[j].Name })

		envs, err := s.agents.ListEnvVars(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("export agent %q env vars: %w", a.Handle, err)
		}
		for _, v := range envs {
			spec.EnvVars = append(spec.EnvVars, bundledom.EnvVar{Key: v.Key, Required: true})
			addTarget(targets, bundledom.SecretTarget{Key: key(a.Handle), Var: v.Key})
		}

		k := key(a.Handle)
		if prev, dup := keys[k]; dup {
			return nil, fmt.Errorf("export: agents %s and %s map to the same key %q", prev, id, k)
		}
		keys[k] = id
		b.Resources = append(b.Resources, bundledom.Resource{Key: k, Kind: bundledom.KindAgent, Spec: spec})
	}

	var ambiguous []string
	for str, set := range targets {
		if len(set) > 1 {
			ambiguous = append(ambiguous, str)
		}
	}
	if len(ambiguous) > 0 {
		sort.Strings(ambiguous)
		return nil, fmt.Errorf("export: ambiguous secret references, refusing to export: %v", ambiguous)
	}
	for str := range targets {
		b.SecretsRequired = append(b.SecretsRequired, str)
	}
	sort.Strings(b.SecretsRequired)

	if err := bundledom.Validate(b); err != nil {
		return nil, fmt.Errorf("export produced an invalid bundle: %w", err)
	}
	return b, nil
}

func key(handle string) string {
	return bundledom.CanonicalKey(bundledom.KindAgent, handle)
}

func addTarget(targets map[string]map[bundledom.SecretTarget]struct{}, t bundledom.SecretTarget) {
	set, ok := targets[t.String()]
	if !ok {
		set = map[bundledom.SecretTarget]struct{}{}
		targets[t.String()] = set
	}
	set[t] = struct{}{}
}
