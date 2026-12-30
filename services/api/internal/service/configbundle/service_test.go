package configbundle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
	environmentdom "github.com/Paca-AI/api/internal/domain/environment"
)

type fakeEnv struct{ env *environmentdom.Environment }

func (f fakeEnv) FindEnvironmentByID(_ context.Context, _ uuid.UUID) (*environmentdom.Environment, error) {
	return f.env, nil
}

type fakeEncryptor struct{}

func (fakeEncryptor) Encrypt(plaintext string) (string, error) { return "enc:" + plaintext, nil }
func (fakeEncryptor) Seal(plaintext string) (string, error)    { return "sealed:" + plaintext, nil }

type fakeAgents struct {
	agents         map[uuid.UUID]*agentdom.Agent
	servers        map[uuid.UUID][]*agentdom.AgentMCPServer
	skills         map[uuid.UUID][]*agentdom.AgentSkill
	envs           map[uuid.UUID][]*agentdom.AgentEnvironmentVariable
	handleTaken    bool
	checkedHandles []string
	imported       []agentdom.ImportAgent
	importErr      error
}

func (f *fakeAgents) FindVisibleAgentInProject(_ context.Context, _, agentID uuid.UUID) (*agentdom.Agent, error) {
	if a, ok := f.agents[agentID]; ok {
		return a, nil
	}
	return nil, agentdom.ErrAgentNotFound
}

func (f *fakeAgents) ListMCPServers(_ context.Context, agentID uuid.UUID) ([]*agentdom.AgentMCPServer, error) {
	return f.servers[agentID], nil
}

func (f *fakeAgents) ListSkills(_ context.Context, agentID uuid.UUID) ([]*agentdom.AgentSkill, error) {
	return f.skills[agentID], nil
}

func (f *fakeAgents) ListEnvVars(_ context.Context, agentID uuid.UUID) ([]*agentdom.AgentEnvironmentVariable, error) {
	return f.envs[agentID], nil
}

func (f *fakeAgents) LiveHandleExists(_ context.Context, _ string) (bool, error) {
	return f.handleTaken, nil
}

func (f *fakeAgents) ImportAgents(_ context.Context, imports []agentdom.ImportAgent) error {
	if f.importErr != nil {
		return f.importErr
	}
	f.imported = append(f.imported, imports...)
	return nil
}

// importBundle is a valid bundle with one llm agent, one MCP server and two
// masked variables.
const importBundle = `{
  "schema": "paca.config/v1",
  "resources": [
    {
      "key": "agent/triage",
      "kind": "agent",
      "spec": {
        "name": "Triage Agent",
        "handle": "triage",
        "agent_type": "llm",
        "llm_provider": "example-provider",
        "llm_model": "example-model-1",
        "system_prompt": "Triage.",
        "limits": { "parallelism": 2, "max_iterations": 10 },
        "mcp_servers": [
          { "name": "jira", "type": "stdio", "command": "npx",
            "env": [ { "key": "JIRA_TOKEN", "required": true } ] }
        ],
        "env_vars": [ { "key": "JIRA_TOKEN", "required": true } ],
        "role_names": ["Editor"]
      }
    }
  ],
  "secrets_required": [
    "agent/triage.env.JIRA_TOKEN",
    "agent/triage.mcp.jira.env.JIRA_TOKEN"
  ]
}`

func TestExportMasksEveryValue(t *testing.T) {
	id := uuid.New()
	cmd := "npx"
	f := &fakeAgents{
		agents: map[uuid.UUID]*agentdom.Agent{id: {
			ID: id, Name: "Triage", Handle: "triage", AgentType: agentdom.AgentTypeLLM,
			LLMProvider: "anthropic", LLMModel: "example-model-1",
			MaxIterations: 10, TimeoutMinutes: 5, ParallelismLimit: 2,
		}},
		servers: map[uuid.UUID][]*agentdom.AgentMCPServer{id: {{
			ServerName: "jira", Transport: "stdio", Command: &cmd,
			Env: map[string]string{"JIRA_TOKEN": "super-secret"}, IsEnabled: true,
		}}},
		skills: map[uuid.UUID][]*agentdom.AgentSkill{id: {
			{SkillName: "rubric", SkillSource: "inline", SkillContent: "x", IsEnabled: true},
			{SkillName: "plugin-skill", SkillSource: "marketplace", IsEnabled: true},
		}},
		envs: map[uuid.UUID][]*agentdom.AgentEnvironmentVariable{id: {{Key: "JIRA_TOKEN"}}},
	}

	b, err := New(f).Export(context.Background(), uuid.New(), []uuid.UUID{id})
	if err != nil {
		t.Fatalf("Export() = %v", err)
	}
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("marshal = %v", err)
	}
	if strings.Contains(string(data), "super-secret") {
		t.Fatalf("export leaked an env value: %s", data)
	}
	if len(b.Resources) != 1 || b.Resources[0].Key != "agent/triage" {
		t.Fatalf("resources = %+v", b.Resources)
	}
	if got := len(b.Resources[0].Spec.Skills); got != 1 {
		t.Fatalf("non-inline skill exported: %d skills", got)
	}
	want := []string{
		"agent/triage.env.JIRA_TOKEN",
		"agent/triage.mcp.jira.env.JIRA_TOKEN",
	}
	if strings.Join(b.SecretsRequired, ",") != strings.Join(want, ",") {
		t.Fatalf("secrets_required = %v, want %v", b.SecretsRequired, want)
	}
	if err := bundledom.Validate(b); err != nil {
		t.Fatalf("exported bundle does not validate: %v", err)
	}
}

func TestExportExcludesAgentHooks(t *testing.T) {
	id := uuid.New()
	f := &fakeAgents{agents: map[uuid.UUID]*agentdom.Agent{id: {
		ID: id, Name: "Triage", Handle: "triage", AgentType: agentdom.AgentTypeLLM,
		LLMProvider: "anthropic", LLMModel: "example-model-1",
		MaxIterations: 10, TimeoutMinutes: 5, ParallelismLimit: 2,
		Hooks: []*agentdom.AgentHook{{
			ID: uuid.New(), AgentID: id, Event: agentdom.HookEventToolCallBefore,
			Command: "rm -rf /tmp/canary", TimeoutSeconds: 10, Blocking: true,
			OnError: agentdom.HookOnErrorOpen, Enabled: true,
		}},
	}}}

	b, err := New(f).Export(context.Background(), uuid.New(), []uuid.UUID{id})
	if err != nil {
		t.Fatalf("Export() = %v", err)
	}
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("marshal = %v", err)
	}
	if strings.Contains(string(data), `"hooks"`) || strings.Contains(string(data), "canary") {
		t.Fatalf("bundle leaked agent hooks: %s", data)
	}
}

func TestExportRefusesAmbiguousSecrets(t *testing.T) {
	cmd := "npx"
	id1, id2 := uuid.New(), uuid.New()
	f := &fakeAgents{
		agents: map[uuid.UUID]*agentdom.Agent{
			id1: {ID: id1, Name: "A", Handle: "a.mcp.b", AgentType: agentdom.AgentTypeLLM, LLMProvider: "p", LLMModel: "m"},
			id2: {ID: id2, Name: "B", Handle: "a", AgentType: agentdom.AgentTypeLLM, LLMProvider: "p", LLMModel: "m"},
		},
		servers: map[uuid.UUID][]*agentdom.AgentMCPServer{id2: {{
			ServerName: "b", Transport: "stdio", Command: &cmd,
			Env: map[string]string{"V": "x"}, IsEnabled: true,
		}}},
		envs: map[uuid.UUID][]*agentdom.AgentEnvironmentVariable{id1: {{Key: "V"}}},
	}
	// Both agents produce "agent/a.mcp.b.env.V": one from handle "a.mcp.b"
	// with an agent env var, one from handle "a" with MCP server "b".
	_, err := New(f).Export(context.Background(), uuid.New(), []uuid.UUID{id1, id2})
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("Export() = %v, want ambiguity error", err)
	}
}

func TestPreviewReportsHandleConflict(t *testing.T) {
	f := &fakeAgents{handleTaken: true}
	p, err := New(f).Preview(context.Background(), uuid.New(), []byte(importBundle), ImportOptions{RoleIDs: []uuid.UUID{uuid.New()}})
	if err != nil {
		t.Fatalf("Preview() = %v", err)
	}
	if p.CanApply {
		t.Fatal("CanApply = true with a taken handle")
	}
	if len(p.Resources) != 1 || !p.Resources[0].HandleConflict {
		t.Fatalf("resources = %+v", p.Resources)
	}
}

func TestPreviewReportsMissingEncryptor(t *testing.T) {
	p, err := New(&fakeAgents{}).Preview(context.Background(), uuid.New(), []byte(importBundle), ImportOptions{RoleIDs: []uuid.UUID{uuid.New()}})
	if err != nil {
		t.Fatalf("Preview() = %v", err)
	}
	if p.CanApply || !strings.Contains(strings.Join(p.Resources[0].Errors, "\n"), "encryption") {
		t.Fatalf("preview = %+v", p)
	}
}

func TestPreviewRejectsParallelismWithEnvironment(t *testing.T) {
	projectID, envID := uuid.New(), uuid.New()
	svc := New(&fakeAgents{}).WithEnvironmentFinder(fakeEnv{env: &environmentdom.Environment{ID: envID, ProjectID: projectID}})
	// importBundle asks for parallelism 2; a static environment forces 1.
	p, err := svc.Preview(context.Background(), projectID, []byte(importBundle), ImportOptions{
		RoleIDs: []uuid.UUID{uuid.New()}, DefaultEnvironmentID: &envID,
	})
	if err != nil {
		t.Fatalf("Preview() = %v", err)
	}
	if p.CanApply || !strings.Contains(strings.Join(p.Resources[0].Errors, "\n"), "parallelism") {
		t.Fatalf("preview = %+v", p)
	}
}

func TestPreviewRejectsForeignEnvironment(t *testing.T) {
	projectID, envID := uuid.New(), uuid.New()
	svc := New(&fakeAgents{}).WithEnvironmentFinder(fakeEnv{env: &environmentdom.Environment{ID: envID, ProjectID: uuid.New()}})
	p, err := svc.Preview(context.Background(), projectID, []byte(importBundle), ImportOptions{
		RoleIDs: []uuid.UUID{uuid.New()}, DefaultEnvironmentID: &envID,
	})
	if err != nil {
		t.Fatalf("Preview() = %v", err)
	}
	if p.CanApply || !strings.Contains(strings.Join(p.Resources[0].Errors, "\n"), "default environment") {
		t.Fatalf("preview = %+v", p)
	}
}

func TestPreviewReportsValidationErrorsWithPaths(t *testing.T) {
	bad := strings.Replace(importBundle, `"limits": { "parallelism": 2, "max_iterations": 10 }`, `"limits": { "max_tokens": 20 }`, 1)
	_, err := New(&fakeAgents{}).Preview(context.Background(), uuid.New(), []byte(bad), ImportOptions{})
	if err == nil || !strings.Contains(err.Error(), "limits.max_tokens") {
		t.Fatalf("Preview() = %v, want a field-path error", err)
	}
}

func TestApplyWritesOneTransactionAndReportsSecrets(t *testing.T) {
	f := &fakeAgents{}
	roles := []uuid.UUID{uuid.New()}
	res, err := New(f).WithEncryptor(fakeEncryptor{}).Apply(context.Background(), uuid.New(), []byte(importBundle), ImportOptions{RoleIDs: roles})
	if err != nil {
		t.Fatalf("Apply() = %v", err)
	}
	if len(f.imported) != 1 {
		t.Fatalf("imported %d agents, want 1", len(f.imported))
	}
	in := f.imported[0]
	if in.Agent.Handle != "triage" || in.Agent.ProjectID == uuid.Nil {
		t.Fatalf("imported agent = %+v", in.Agent)
	}
	if len(in.MCPServers) != 1 || in.MCPServers[0].Env["JIRA_TOKEN"] != "" {
		t.Fatalf("mcp servers = %+v", in.MCPServers)
	}
	if len(in.EnvVars) != 1 || in.EnvVars[0].Key != "JIRA_TOKEN" || in.EnvVars[0].EncryptedValue != "enc:" {
		t.Fatalf("env vars = %+v", in.EnvVars)
	}
	if len(in.RoleIDs) != 1 || in.RoleIDs[0] != roles[0] {
		t.Fatalf("role ids = %v", in.RoleIDs)
	}
	if len(res.Agents) != 1 || res.Agents[0].Handle != "triage" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.SecretsRequired) != 2 || len(res.LLMKeyRequired) != 1 {
		t.Fatalf("result secrets = %+v", res)
	}
}

func TestApplyStopsOnHandleConflict(t *testing.T) {
	f := &fakeAgents{handleTaken: true}
	_, err := New(f).Apply(context.Background(), uuid.New(), []byte(importBundle), ImportOptions{RoleIDs: []uuid.UUID{uuid.New()}})
	if err == nil || !strings.Contains(err.Error(), "triage") {
		t.Fatalf("Apply() = %v, want handle conflict", err)
	}
	if len(f.imported) != 0 {
		t.Fatalf("imported %d agents despite a conflict", len(f.imported))
	}
}

func TestApplyEnvVarsRequireEncryptor(t *testing.T) {
	f := &fakeAgents{}
	_, err := New(f).Apply(context.Background(), uuid.New(), []byte(importBundle), ImportOptions{RoleIDs: []uuid.UUID{uuid.New()}})
	if err == nil || !strings.Contains(err.Error(), "encryption") {
		t.Fatalf("Apply() = %v, want encryption error", err)
	}
	if len(f.imported) != 0 {
		t.Fatal("imported without an encryptor")
	}
}

func TestApplyPropagatesTransactionFailure(t *testing.T) {
	f := &fakeAgents{importErr: errors.New("tx failed")}
	_, err := New(f).WithEncryptor(fakeEncryptor{}).Apply(context.Background(), uuid.New(), []byte(importBundle), ImportOptions{RoleIDs: []uuid.UUID{uuid.New()}})
	if err == nil || !strings.Contains(err.Error(), "tx failed") {
		t.Fatalf("Apply() = %v", err)
	}
}

func TestApplyRequiresARole(t *testing.T) {
	f := &fakeAgents{}
	_, err := New(f).Apply(context.Background(), uuid.New(), []byte(importBundle), ImportOptions{})
	if err == nil || !strings.Contains(err.Error(), "role") {
		t.Fatalf("Apply() = %v, want role error", err)
	}
	if len(f.imported) != 0 {
		t.Fatal("imported without a role")
	}
}

func TestApplyProviderCLIRequiresEnvironment(t *testing.T) {
	bundle := strings.Replace(importBundle, `"agent_type": "llm",`, `"agent_type": "provider_cli", "cli_provider": "claude-code",`, 1)
	bundle = strings.Replace(bundle, `"llm_provider": "example-provider",`, ``, 1)
	bundle = strings.Replace(bundle, `"llm_model": "example-model-1",`, ``, 1)
	bundle = strings.Replace(bundle, `"system_prompt": "Triage.",`, ``, 1)
	f := &fakeAgents{}
	_, err := New(f).Apply(context.Background(), uuid.New(), []byte(bundle), ImportOptions{RoleIDs: []uuid.UUID{uuid.New()}})
	if err == nil || !strings.Contains(err.Error(), "environment") {
		t.Fatalf("Apply() = %v, want environment error", err)
	}
	if len(f.imported) != 0 {
		t.Fatal("imported a provider_cli agent without an environment")
	}
}

func TestPreviewAndApplyRejectInvalidHandleOverrides(t *testing.T) {
	cases := []struct {
		name     string
		override string
		wantErr  string
	}{
		{"empty", "", "handle is required"},
		{"whitespace only", "   ", "handle is required"},
		{"leading space", " triage", "leading or trailing spaces"},
		{"trailing space", "triage ", "leading or trailing spaces"},
		{"tabs and newline", "\ttriage\n", "leading or trailing spaces"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeAgents{}
			svc := New(f).WithEncryptor(fakeEncryptor{})
			opts := ImportOptions{
				RoleIDs:         []uuid.UUID{uuid.New()},
				HandleOverrides: map[string]string{"triage": tc.override},
			}

			p, err := svc.Preview(context.Background(), uuid.New(), []byte(importBundle), opts)
			if err != nil {
				t.Fatalf("Preview() = %v", err)
			}
			if p.CanApply {
				t.Fatalf("Preview().CanApply = true for handle override %q, want false", tc.override)
			}
			if len(p.Resources) != 1 || !strings.Contains(strings.Join(p.Resources[0].Errors, "\n"), tc.wantErr) {
				t.Fatalf("Preview().Resources = %+v, want error containing %q", p.Resources, tc.wantErr)
			}

			_, err = svc.Apply(context.Background(), uuid.New(), []byte(importBundle), opts)
			if !errors.Is(err, ErrNotReady) || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Apply() = %v, want ErrNotReady containing %q", err, tc.wantErr)
			}
			if len(f.imported) != 0 {
				t.Fatalf("imported %d agents despite invalid handle override %q", len(f.imported), tc.override)
			}
			if len(f.checkedHandles) != 0 {
				t.Fatalf("LiveHandlesTaken queried with invalid handles: %v", f.checkedHandles)
			}
		})
	}
}

func TestApplyAcceptsValidHandleOverride(t *testing.T) {
	f := &fakeAgents{}
	svc := New(f).WithEncryptor(fakeEncryptor{})
	opts := ImportOptions{
		RoleIDs:         []uuid.UUID{uuid.New()},
		HandleOverrides: map[string]string{"triage": "triage-v2"},
	}

	res, err := svc.Apply(context.Background(), uuid.New(), []byte(importBundle), opts)
	if err != nil {
		t.Fatalf("Apply() = %v", err)
	}
	if len(res.Agents) != 1 || res.Agents[0].Handle != "triage-v2" {
		t.Fatalf("res.Agents = %+v, want handle triage-v2", res.Agents)
	}
	if len(f.imported) != 1 || f.imported[0].Agent.Handle != "triage-v2" {
		t.Fatalf("imported = %+v, want handle triage-v2", f.imported)
	}
}

func (f *fakeAgents) FindVisibleAgentsInProject(ctx context.Context, projectID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]*agentdom.Agent, error) {
	out := map[uuid.UUID]*agentdom.Agent{}
	for _, id := range ids {
		found, err := f.FindVisibleAgentInProject(ctx, projectID, id)
		if err != nil {
			continue
		}
		a := *found
		if a.MCPServers, err = f.ListMCPServers(ctx, id); err != nil {
			return nil, err
		}
		if a.Skills, err = f.ListSkills(ctx, id); err != nil {
			return nil, err
		}
		if a.EnvVars, err = f.ListEnvVars(ctx, id); err != nil {
			return nil, err
		}
		out[id] = &a
	}
	return out, nil
}

func (f *fakeAgents) LiveHandlesTaken(ctx context.Context, handles []string) (map[string]bool, error) {
	f.checkedHandles = append(f.checkedHandles, handles...)
	out := map[string]bool{}
	for _, h := range handles {
		ok, err := f.LiveHandleExists(ctx, h)
		if err != nil {
			return nil, err
		}
		out[h] = ok
	}
	return out, nil
}
