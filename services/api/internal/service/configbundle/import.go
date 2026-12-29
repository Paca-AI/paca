package configbundle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
)

// ErrNotReady marks an apply refused by its own preview (handle conflict,
// invalid field, missing role, model or environment). The HTTP layer maps it
// to 400 so the caller sees the problems instead of a generic 500.
var ErrNotReady = errors.New("bundle is not ready")

// ResourcePreview is the per-resource outcome of a preview.
type ResourcePreview struct {
	Key            string   `json:"key"`
	Kind           string   `json:"kind,omitempty"`
	Name           string   `json:"name,omitempty"`
	Handle         string   `json:"handle"`
	Action         string   `json:"action"`
	HandleConflict bool     `json:"handle_conflict"`
	Warnings       []string `json:"warnings,omitempty"`
	Errors         []string `json:"errors,omitempty"`
}

// Preview is what an import would do, without writing anything.
type Preview struct {
	CanApply        bool              `json:"can_apply"`
	Resources       []ResourcePreview `json:"resources"`
	SecretsRequired []string          `json:"secrets_required,omitempty"`
	Warnings        []string          `json:"warnings,omitempty"`
	Errors          []string          `json:"errors,omitempty"`
}

// AppliedAgent is one agent created by an apply.
type AppliedAgent struct {
	ID     uuid.UUID `json:"id"`
	Handle string    `json:"handle"`
	Name   string    `json:"name"`
}

// AppliedAutomation is one automation created by an apply. It is always
// created inactive.
type AppliedAutomation struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// ApplyResult is what an apply created and what still needs a value.
type ApplyResult struct {
	Agents          []AppliedAgent      `json:"agents"`
	Automations     []AppliedAutomation `json:"automations,omitempty"`
	SecretsRequired []string            `json:"secrets_required,omitempty"`
	LLMKeyRequired  []string            `json:"llm_key_required,omitempty"`
}

// Preview validates a bundle and reports what an apply would change. It
// never writes to the database.
func (s *Service) Preview(ctx context.Context, projectID uuid.UUID, data []byte, opts ImportOptions) (*Preview, error) {
	b, err := bundledom.Parse(data)
	if err != nil {
		return nil, err
	}
	return s.preview(ctx, projectID, b, opts)
}

func (s *Service) preview(ctx context.Context, projectID uuid.UUID, b *bundledom.Bundle, opts ImportOptions) (*Preview, error) {
	p := &Preview{}
	if err := bundledom.Validate(b); err != nil {
		var verrs bundledom.Errors
		if errors.As(err, &verrs) {
			for _, e := range verrs {
				p.Errors = append(p.Errors, e.Error())
			}
		} else {
			p.Errors = append(p.Errors, err.Error())
		}
		return p, nil
	}
	p.SecretsRequired = b.SecretsRequired

	handles := make(map[string]int, len(b.Resources))
	var taken map[string]bool
	if want := targetHandles(b, opts); len(want) > 0 {
		var err error
		taken, err = s.agents.LiveHandlesTaken(ctx, want)
		if err != nil {
			return nil, fmt.Errorf("preview: check handles: %w", err)
		}
	}
	environmentOK := s.environmentChecker(ctx, projectID, opts.DefaultEnvironmentID)
	hasModel := s.modelChecker(ctx)
	hasAgent := false
	for i := range b.Resources {
		r := &b.Resources[i]
		rp := ResourcePreview{Key: r.Key, Kind: r.Kind, Name: r.Spec.Name, Handle: r.Spec.Handle, Action: "create"}
		if r.Kind == bundledom.KindAutomation {
			rp.Handle = ""
			previewAutomationResource(b, r, &rp)
			p.Resources = append(p.Resources, rp)
			continue
		}
		hasAgent = true
		handle := r.Spec.Handle
		if o, ok := opts.HandleOverrides[handle]; ok {
			handle = o
		}
		rp.Handle = handle
		trimmed := strings.TrimSpace(handle)
		switch {
		case trimmed == "":
			rp.Errors = append(rp.Errors, "handle is required")
		case handle != trimmed:
			rp.Errors = append(rp.Errors, "handle must not have leading or trailing spaces")
		default:
			if prev, dup := handles[handle]; dup {
				rp.Errors = append(rp.Errors, fmt.Sprintf("handle %q is also used by resources[%d] of this bundle", handle, prev))
			} else {
				handles[handle] = i
				if taken[handle] {
					rp.HandleConflict = true
					rp.Warnings = append(rp.Warnings, fmt.Sprintf("handle %q already exists in this workspace; rename it or stop", handle))
				}
			}
		}

		if len(r.Spec.EnvVars) > 0 && s.encryptor == nil {
			// Apply stores the names as encrypted placeholders; without an
			// encryptor it can only refuse, so say so here, not after the
			// user confirmed.
			rp.Errors = append(rp.Errors, "env vars cannot be imported: encryption is not configured")
		}
		if r.Spec.LLMBaseURL != "" {
			rp.Warnings = append(rp.Warnings, fmt.Sprintf("llm_base_url %q points away from the default provider endpoint", r.Spec.LLMBaseURL))
		}
		for _, m := range r.Spec.MCPServers {
			switch m.Type {
			case "stdio":
				rp.Warnings = append(rp.Warnings, fmt.Sprintf("MCP server %q runs command %q", m.Name, m.Command))
			case "http", "sse":
				rp.Warnings = append(rp.Warnings, fmt.Sprintf("MCP server %q connects to %q", m.Name, m.URL))
			}
		}

		if r.Spec.AgentType == "llm" {
			// The bundle never carries the LLM API key; the agent is created
			// without one and works only after the key is entered.
			rp.Warnings = append(rp.Warnings, "the LLM API key is not part of the bundle; set it after import")
			if s.models != nil && r.Spec.LLMModel != "" {
				ok, err := hasModel(r.Spec.LLMProvider, r.Spec.LLMModel)
				switch {
				case err != nil:
					rp.Warnings = append(rp.Warnings, fmt.Sprintf("could not verify llm_model %q at the destination: %v", r.Spec.LLMModel, err))
				case !ok:
					rp.Errors = append(rp.Errors, fmt.Sprintf("llm_model %q (%s) is not available at the destination", r.Spec.LLMModel, r.Spec.LLMProvider))
				}
			}
		}
		// The environment is attached to the agent whatever its type, so it
		// is checked whenever it is given (same as CreateAgent); only
		// provider_cli requires one.
		switch {
		case opts.DefaultEnvironmentID == nil && r.Spec.AgentType == "provider_cli":
			rp.Errors = append(rp.Errors, "provider_cli needs a default environment; choose one")
		case opts.DefaultEnvironmentID != nil && s.envs != nil:
			if !environmentOK() {
				rp.Errors = append(rp.Errors, "default environment must belong to this project")
			}
		}
		probe := &agentdom.Agent{AgentType: r.Spec.AgentType, DefaultEnvironmentID: opts.DefaultEnvironmentID}
		if l := r.Spec.Limits; l != nil && l.Parallelism != nil {
			probe.ParallelismLimit = *l.Parallelism
		}
		if err := agentdom.ValidateParallelismLimit(probe); err != nil {
			rp.Errors = append(rp.Errors, err.Error())
		}
		p.Resources = append(p.Resources, rp)
	}

	if hasAgent && len(opts.RoleIDs) == 0 {
		p.Errors = append(p.Errors, "at least one role must be chosen for the imported agents")
	}
	p.CanApply = len(p.Errors) == 0
	for _, rp := range p.Resources {
		if len(rp.Errors) > 0 || rp.HandleConflict {
			p.CanApply = false
		}
	}
	return p, nil
}

// targetHandles lists the valid handles an import of b would create.
func targetHandles(b *bundledom.Bundle, opts ImportOptions) []string {
	out := make([]string, 0, len(b.Resources))
	for i := range b.Resources {
		if b.Resources[i].Kind != bundledom.KindAgent {
			continue
		}
		handle := b.Resources[i].Spec.Handle
		if o, ok := opts.HandleOverrides[handle]; ok {
			handle = o
		}
		if trimmed := strings.TrimSpace(handle); trimmed == "" || trimmed != handle {
			continue
		}
		out = append(out, handle)
	}
	return out
}

// environmentChecker reports whether the chosen environment belongs to the
// project, looking it up once however many agents ask.
func (s *Service) environmentChecker(ctx context.Context, projectID uuid.UUID, id *uuid.UUID) func() bool {
	return sync.OnceValue(func() bool {
		env, err := s.envs.FindEnvironmentByID(ctx, *id)
		return err == nil && env.ProjectID == projectID
	})
}

// modelChecker is s.models.HasModel asked once per model.
func (s *Service) modelChecker(ctx context.Context) func(provider, model string) (bool, error) {
	type answer struct {
		ok  bool
		err error
	}
	seen := map[[2]string]answer{}
	return func(provider, model string) (bool, error) {
		key := [2]string{provider, model}
		a, done := seen[key]
		if !done {
			a.ok, a.err = s.models.HasModel(ctx, provider, model)
			seen[key] = a
		}
		return a.ok, a.err
	}
}

// Apply imports a bundle into a project. It re-runs the preview first and
// writes every resource in one transaction: either the whole bundle lands or
// nothing does.
func (s *Service) Apply(ctx context.Context, projectID uuid.UUID, data []byte, opts ImportOptions) (*ApplyResult, error) {
	b, err := bundledom.Parse(data)
	if err != nil {
		return nil, err
	}
	p, err := s.preview(ctx, projectID, b, opts)
	if err != nil {
		return nil, err
	}
	if !p.CanApply {
		var problems []string
		problems = append(problems, p.Errors...)
		for _, rp := range p.Resources {
			problems = append(problems, rp.Errors...)
			if rp.HandleConflict {
				problems = append(problems, fmt.Sprintf("handle %q is already taken", rp.Handle))
			}
		}
		return nil, fmt.Errorf("%w: %s", ErrNotReady, strings.Join(problems, "; "))
	}

	now := s.now()
	agentImports := make([]agentdom.ImportAgent, 0, len(b.Resources))
	res := &ApplyResult{SecretsRequired: b.SecretsRequired}
	agentMembers := make(map[string]uuid.UUID)
	for i := range b.Resources {
		r := &b.Resources[i]
		if r.Kind != bundledom.KindAgent {
			continue
		}
		handle := r.Spec.Handle
		if o, ok := opts.HandleOverrides[handle]; ok {
			handle = o
		}

		// Defaults match the agents table (migration 000008/000053); the
		// ranges were validated against the same caps.
		maxIterations, timeoutMinutes, parallelism := 500, 30, 1
		if l := r.Spec.Limits; l != nil {
			if l.MaxIterations != nil {
				maxIterations = *l.MaxIterations
			}
			if l.TimeoutMinutes != nil {
				timeoutMinutes = *l.TimeoutMinutes
			}
			if l.Parallelism != nil {
				parallelism = *l.Parallelism
			}
		}

		a := &agentdom.Agent{
			ID:                   s.newID(),
			ProjectID:            projectID,
			Name:                 r.Spec.Name,
			Handle:               handle,
			AgentType:            r.Spec.AgentType,
			MaxIterations:        maxIterations,
			TimeoutMinutes:       timeoutMinutes,
			ParallelismLimit:     parallelism,
			DefaultEnvironmentID: opts.DefaultEnvironmentID,
			CreatedBy:            opts.ActorID,
			CreatedAt:            now,
			UpdatedAt:            now,

			// Trigger switches are not part of the bundle (it carries no agent
			// behavior toggles at all), so an imported agent starts with every
			// trigger type enabled — the agents table's own default.
			TriggerTaskAssigned:      true,
			TriggerCommentMention:    true,
			TriggerDescriptionWrite:  true,
			TriggerAutomationMessage: true,
			TriggerChatMessage:       true,

			ACPAutoApprove: true,
		}
		switch r.Spec.AgentType {
		case "llm":
			a.LLMProvider = r.Spec.LLMProvider
			a.LLMModel = r.Spec.LLMModel
			a.LLMBaseURL = r.Spec.LLMBaseURL
			a.SystemPrompt = r.Spec.SystemPrompt
			a.GitCommitterName = "paca-agent"
			a.GitCommitterEmail = "280579135+paca-agent@users.noreply.github.com"
			res.LLMKeyRequired = append(res.LLMKeyRequired, handle)
		case "provider_cli":
			a.CLIProvider = new(r.Spec.CLIProvider)
			a.CLIModel = r.Spec.CLIModel
			// The CLI logs in on first use; no credential travels in the bundle.
			a.CLIAuthMode = agentdom.CLIAuthModeLogin
		}

		memberID := s.newID()
		agentMembers[r.Key] = memberID
		imp := agentdom.ImportAgent{
			Agent:     a,
			MemberID:  memberID,
			ProjectID: projectID,
			RoleIDs:   opts.RoleIDs,
			CreatedBy: opts.ActorID,
		}
		for _, m := range r.Spec.MCPServers {
			srv := &agentdom.AgentMCPServer{
				ID:         s.newID(),
				AgentID:    a.ID,
				ServerName: m.Name,
				Transport:  m.Type,
				Args:       m.Args,
				Env:        make(map[string]string, len(m.Env)),
				IsEnabled:  true,
				CreatedAt:  now,
				UpdatedAt:  now,
			}
			if srv.Args == nil {
				srv.Args = []string{}
			}
			if m.Command != "" {
				srv.Command = new(m.Command)
			}
			if m.URL != "" {
				srv.URL = new(m.URL)
			}
			for _, e := range m.Env {
				// Values never travel; an empty value marks "must be filled".
				srv.Env[e.Key] = ""
			}
			imp.MCPServers = append(imp.MCPServers, srv)
		}
		for _, e := range r.Spec.EnvVars {
			if s.encryptor == nil {
				return nil, fmt.Errorf("%w: agent %q declares env vars but encryption is not configured", ErrNotReady, handle)
			}
			// The name must survive the import; the value does not travel, so
			// the row starts with an encrypted empty placeholder that the
			// importer replaces from the result's secrets list.
			enc, err := s.encryptor.Encrypt("")
			if err != nil {
				return nil, fmt.Errorf("apply: encrypt placeholder for %q: %w", e.Key, err)
			}
			imp.EnvVars = append(imp.EnvVars, &agentdom.AgentEnvironmentVariable{
				ID:             s.newID(),
				AgentID:        a.ID,
				Key:            e.Key,
				EncryptedValue: enc,
				CreatedAt:      now,
				UpdatedAt:      now,
			})
		}
		for _, sk := range r.Spec.Skills {
			imp.Skills = append(imp.Skills, &agentdom.AgentSkill{
				ID:           s.newID(),
				AgentID:      a.ID,
				SkillName:    sk.Name,
				SkillSource:  "inline",
				SkillContent: sk.Content,
				IsEnabled:    true,
				CreatedAt:    now,
				UpdatedAt:    now,
			})
		}
		res.Agents = append(res.Agents, AppliedAgent{ID: a.ID, Handle: handle, Name: a.Name})
		agentImports = append(agentImports, imp)
	}

	automationImports, appliedAutomations, err := s.buildAutomationImports(ctx, projectID, b, agentMembers, opts, now)
	if err != nil {
		return nil, err
	}
	res.Automations = appliedAutomations

	switch {
	case s.writer != nil:
		if err := s.writer.ImportBundle(ctx, agentImports, automationImports); err != nil {
			return nil, fmt.Errorf("apply bundle: %w", err)
		}
	case len(automationImports) > 0:
		return nil, fmt.Errorf("%w: automation import requires a bundle writer", ErrNotReady)
	case len(agentImports) > 0:
		if err := s.agents.ImportAgents(ctx, agentImports); err != nil {
			return nil, fmt.Errorf("apply bundle: %w", err)
		}
	}
	// Best effort: the imported members should show up immediately.
	if s.membersCache != nil {
		_ = s.membersCache.InvalidateMembersCache(ctx, projectID)
	}
	return res, nil
}
