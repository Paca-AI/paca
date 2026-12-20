package configbundle

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
)

// ExportOptions selects the project resources that travel in one bundle.
// At least one AgentID or AutomationID is required.
type ExportOptions struct {
	AgentIDs      []uuid.UUID
	AutomationIDs []uuid.UUID
	// SkipAutomations is set by the HTTP layer when the caller lacks
	// workflows:read: the bundle then contains Agents only and dependent
	// Automations are not included.
	SkipAutomations bool
}

// ErrAgentMemberUnresolved marks an Automation action that still targets a
// project member who is not an exported Agent and cannot be remapped.
var ErrAgentMemberUnresolved = errors.New("automation agent target cannot be exported")

// Export builds a bundle from the given agents of a project. Every agent must
// be visible in the project.
func (s *Service) Export(ctx context.Context, projectID uuid.UUID, agentIDs []uuid.UUID) (*bundledom.Bundle, error) {
	return s.ExportBundle(ctx, projectID, ExportOptions{AgentIDs: agentIDs})
}

// ExportBundle builds a paca.config/v1 bundle from the selected Agents and
// Automations. Automations that reference a selected Agent travel with it,
// and Agents referenced by a selected Automation are pulled in so the bundle
// is self-contained. Secrets never travel.
func (s *Service) ExportBundle(ctx context.Context, projectID uuid.UUID, opts ExportOptions) (*bundledom.Bundle, error) {
	agentIDs := uniqueUUIDs(opts.AgentIDs)
	automationIDs := uniqueUUIDs(opts.AutomationIDs)
	if len(agentIDs) == 0 && len(automationIDs) == 0 {
		return nil, fmt.Errorf("export: select at least one agent or automation")
	}
	if opts.SkipAutomations && len(automationIDs) > 0 {
		return nil, fmt.Errorf("export: automation export is not allowed for this caller")
	}
	if len(agentIDs) > bundledom.MaxResources || len(automationIDs) > bundledom.MaxResources {
		return nil, fmt.Errorf("export: over the limit of %d resources", bundledom.MaxResources)
	}

	agents, err := s.loadVisibleAgents(ctx, projectID, agentIDs)
	if err != nil {
		return nil, err
	}
	for _, id := range agentIDs {
		if _, ok := agents[id]; !ok {
			return nil, fmt.Errorf("export agent %s: %w", id, agentdom.ErrAgentNotFound)
		}
	}
	agentOrder := append([]uuid.UUID{}, agentIDs...)

	graphs, err := s.collectExportGraphs(ctx, projectID, automationIDs, agents, !opts.SkipAutomations)
	if err != nil {
		return nil, err
	}
	autoAgentIDs, err := s.collectReferencedAgents(ctx, projectID, graphs, agents)
	if err != nil {
		return nil, err
	}
	if len(autoAgentIDs) > 0 {
		extra, err := s.loadVisibleAgents(ctx, projectID, autoAgentIDs)
		if err != nil {
			return nil, err
		}
		for _, id := range autoAgentIDs {
			if _, ok := extra[id]; !ok {
				continue
			}
			agents[id] = extra[id]
			agentOrder = append(agentOrder, id)
		}
	}

	b := &bundledom.Bundle{
		Schema: bundledom.SchemaV1,
		Source: &bundledom.Source{ExportedAt: s.now().UTC().Format(time.RFC3339)},
	}
	targets := map[string]map[bundledom.SecretTarget]struct{}{}
	keys := map[string]uuid.UUID{}
	memberKeys := map[uuid.UUID]string{}

	for _, id := range agentOrder {
		a := agents[id]
		resource, err := serializeAgentResource(a, targets)
		if err != nil {
			return nil, err
		}
		if prev, dup := keys[resource.Key]; dup {
			return nil, fmt.Errorf("export: agents %s and %s map to the same key %q", prev, id, resource.Key)
		}
		keys[resource.Key] = id
		if a.MemberID != nil {
			memberKeys[*a.MemberID] = resource.Key
		}
		b.Resources = append(b.Resources, resource)
	}

	for _, graph := range graphs {
		baseKey := bundledom.CanonicalKey(bundledom.KindAutomation, graph.Automation.Name)
		resourceKey := baseKey
		for n := 2; ; n++ {
			if _, exists := keys[resourceKey]; !exists {
				break
			}
			resourceKey = fmt.Sprintf("%s-%d", baseKey, n)
		}
		resource, refs, err := serializeAutomationResource(graph, memberKeys, resourceKey)
		if err != nil {
			return nil, fmt.Errorf("export automation %s: %w", graph.Automation.ID, err)
		}
		keys[resourceKey] = graph.Automation.ID
		b.Resources = append(b.Resources, resource)
		b.References = append(b.References, refs...)
	}
	if len(b.Resources) > bundledom.MaxResources {
		return nil, fmt.Errorf("export: %d resources, over the limit of %d", len(b.Resources), bundledom.MaxResources)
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
	sort.Slice(b.References, func(i, j int) bool {
		if b.References[i].From == b.References[j].From {
			return b.References[i].To < b.References[j].To
		}
		return b.References[i].From < b.References[j].From
	})

	if err := bundledom.Validate(b); err != nil {
		return nil, fmt.Errorf("export produced an invalid bundle: %w", err)
	}
	return b, nil
}

func (s *Service) loadVisibleAgents(ctx context.Context, projectID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]*agentdom.Agent, error) {
	if len(ids) == 0 {
		return map[uuid.UUID]*agentdom.Agent{}, nil
	}
	agents, err := s.agents.FindVisibleAgentsInProject(ctx, projectID, ids)
	if err != nil {
		return nil, fmt.Errorf("export: load agents: %w", err)
	}
	return agents, nil
}

func serializeAgentResource(a *agentdom.Agent, targets map[string]map[bundledom.SecretTarget]struct{}) (bundledom.Resource, error) {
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
		return bundledom.Resource{}, fmt.Errorf("agent %q: type %q cannot be exported", a.Handle, a.AgentType)
	}
	spec.Limits = &bundledom.Limits{
		Parallelism:    new(a.ParallelismLimit),
		MaxIterations:  new(a.MaxIterations),
		TimeoutMinutes: new(a.TimeoutMinutes),
	}
	for _, srv := range a.MCPServers {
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
	for _, sk := range a.Skills {
		if sk.SkillSource != "inline" || !sk.IsEnabled {
			continue
		}
		spec.Skills = append(spec.Skills, bundledom.Skill{Name: sk.SkillName, Content: sk.SkillContent})
	}
	sort.Slice(spec.Skills, func(i, j int) bool { return spec.Skills[i].Name < spec.Skills[j].Name })
	for _, v := range a.EnvVars {
		spec.EnvVars = append(spec.EnvVars, bundledom.EnvVar{Key: v.Key, Required: true})
		addTarget(targets, bundledom.SecretTarget{Key: key(a.Handle), Var: v.Key})
	}
	return bundledom.Resource{
		Key:  key(a.Handle),
		Kind: bundledom.KindAgent,
		Spec: bundledom.ResourceSpec{AgentSpec: spec},
	}, nil
}

func uniqueUUIDs(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]struct{}, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func addTarget(targets map[string]map[bundledom.SecretTarget]struct{}, t bundledom.SecretTarget) {
	set, ok := targets[t.String()]
	if !ok {
		set = map[bundledom.SecretTarget]struct{}{}
		targets[t.String()] = set
	}
	set[t] = struct{}{}
}
