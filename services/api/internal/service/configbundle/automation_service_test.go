package configbundle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
)

type fakeAutomationRepo struct {
	automations []*automationdom.Automation
	graphs      map[uuid.UUID]*automationdom.Graph
}

func (f *fakeAutomationRepo) ListAllAutomations(_ context.Context, _ uuid.UUID, _ *automationdom.Status) ([]*automationdom.Automation, error) {
	return f.automations, nil
}

func (f *fakeAutomationRepo) LoadGraph(_ context.Context, automationID uuid.UUID) (*automationdom.Graph, error) {
	graph := f.graphs[automationID]
	if graph == nil {
		return nil, automationdom.ErrNotFound
	}
	copied := &automationdom.Graph{Automation: graph.Automation, Nodes: graph.Nodes, Edges: graph.Edges}
	return copied, nil
}

type fakeAgentMembers struct {
	agents map[uuid.UUID]uuid.UUID
}

func (f fakeAgentMembers) VisibleAgentIDsForProjectMembers(_ context.Context, _ uuid.UUID, memberIDs []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	out := map[uuid.UUID]uuid.UUID{}
	for _, id := range memberIDs {
		if agentID, ok := f.agents[id]; ok {
			out[id] = agentID
		}
	}
	return out, nil
}

type fakeWriter struct {
	agents      []agentdom.ImportAgent
	automations []automationdom.ImportAutomation
}

func (f *fakeWriter) ImportBundle(_ context.Context, agents []agentdom.ImportAgent, automations []automationdom.ImportAutomation) error {
	f.agents = append(f.agents, agents...)
	f.automations = append(f.automations, automations...)
	return nil
}

func TestExportIncludesDependentAutomationAndReferences(t *testing.T) {
	agentID, memberID, projectID := uuid.New(), uuid.New(), uuid.New()
	agent := &agentdom.Agent{
		ID: agentID, Name: "Triage", Handle: "triage", AgentType: agentdom.AgentTypeLLM,
		LLMProvider: "p", LLMModel: "m", MaxIterations: 10, TimeoutMinutes: 5,
		ParallelismLimit: 1, MemberID: &memberID,
	}
	automationID := uuid.New()
	automation := &automationdom.Automation{ID: automationID, ProjectID: projectID, Name: "Notify-Triage", Description: "Runs the agent."}
	now := time.Now()
	nodes := []*automationdom.Node{
		{ID: uuid.New(), AutomationID: automationID, Kind: automationdom.KindAction, Type: string(automationdom.ActionTriggerAIAgent),
			Config: json.RawMessage(`{"member_id":"` + memberID.String() + `","message":"hello"}`), CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), AutomationID: automationID, Kind: automationdom.KindAction, Type: string(automationdom.ActionCallAPI),
			Config: json.RawMessage(`{"method":"POST","url":"https://example.test","headers":{"Authorization":"Bearer secret"},"body":"secret body"}`), CreatedAt: now, UpdatedAt: now},
	}
	repo := &fakeAutomationRepo{
		automations: []*automationdom.Automation{automation},
		graphs:      map[uuid.UUID]*automationdom.Graph{automationID: {Automation: automation, Nodes: nodes}},
	}
	f := &fakeAgents{agents: map[uuid.UUID]*agentdom.Agent{agentID: agent}}
	svc := New(f).WithAutomationRepository(repo)
	bundle, err := svc.ExportBundle(context.Background(), projectID, ExportOptions{AgentIDs: []uuid.UUID{agentID}})
	if err != nil {
		t.Fatalf("ExportBundle() = %v", err)
	}
	if len(bundle.Resources) != 2 {
		t.Fatalf("resources = %d, want 2", len(bundle.Resources))
	}
	raw, _ := json.Marshal(bundle)
	if strings.Contains(string(raw), memberID.String()) || strings.Contains(string(raw), "Bearer secret") || strings.Contains(string(raw), "secret body") {
		t.Fatalf("export leaked a source member id or secret: %s", raw)
	}
	automationResource := bundle.Resources[1]
	if automationResource.Kind != bundledom.KindAutomation || automationResource.Key != "automation/Notify-Triage" {
		t.Fatalf("automation resource = %+v", automationResource)
	}
	if len(automationResource.Spec.Nodes) != 2 {
		t.Fatalf("nodes = %+v", automationResource.Spec.Nodes)
	}
	if len(bundle.References) != 1 {
		t.Fatalf("references = %+v", bundle.References)
	}
	ref := bundle.References[0]
	if ref.From != "automation/Notify-Triage#node-1/member_id" || ref.To != "ref:agent/triage" {
		t.Fatalf("reference = %+v", ref)
	}
	triggerCfg := string(automationResource.Spec.Nodes[0].Config)
	if !strings.Contains(triggerCfg, `"member_id":null`) {
		t.Fatalf("trigger config = %s", triggerCfg)
	}
	callCfg := string(automationResource.Spec.Nodes[1].Config)
	if strings.Contains(callCfg, "headers") || strings.Contains(callCfg, "body") {
		t.Fatalf("call_api config kept headers/body: %s", callCfg)
	}
}

func TestExportAutomationPullsReferencedAgent(t *testing.T) {
	agentID, memberID, projectID := uuid.New(), uuid.New(), uuid.New()
	agent := &agentdom.Agent{
		ID: agentID, Name: "Triage", Handle: "triage", AgentType: agentdom.AgentTypeLLM,
		LLMProvider: "p", LLMModel: "m", MaxIterations: 10, TimeoutMinutes: 5,
		ParallelismLimit: 1, MemberID: &memberID,
	}
	automationID := uuid.New()
	automation := &automationdom.Automation{ID: automationID, ProjectID: projectID, Name: "Notify-Triage"}
	graph := &automationdom.Graph{Automation: automation, Nodes: []*automationdom.Node{{
		ID: uuid.New(), AutomationID: automationID, Kind: automationdom.KindAction, Type: string(automationdom.ActionTriggerAIAgent),
		Config: json.RawMessage(`{"member_id":"` + memberID.String() + `","message":"hi"}`),
	}}}
	repo := &fakeAutomationRepo{
		automations: []*automationdom.Automation{automation},
		graphs:      map[uuid.UUID]*automationdom.Graph{automationID: graph},
	}
	f := &fakeAgents{agents: map[uuid.UUID]*agentdom.Agent{agentID: agent}}
	svc := New(f).
		WithAutomationRepository(repo).
		WithAgentMemberFinder(fakeAgentMembers{agents: map[uuid.UUID]uuid.UUID{memberID: agentID}})
	bundle, err := svc.ExportBundle(context.Background(), projectID, ExportOptions{AutomationIDs: []uuid.UUID{automationID}})
	if err != nil {
		t.Fatalf("ExportBundle() = %v", err)
	}
	if len(bundle.Resources) != 2 || bundle.Resources[0].Kind != bundledom.KindAgent || bundle.Resources[1].Kind != bundledom.KindAutomation {
		t.Fatalf("resources = %+v", bundle.Resources)
	}
}

func TestPreviewAutomationWarningsAndNoRolesRequired(t *testing.T) {
	doc := `{
	  "schema": "paca.config/v1",
	  "resources": [{
	    "key": "automation/Notify-Triage",
	    "kind": "automation",
	    "spec": {
	      "name": "Notify-Triage",
	      "nodes": [
	        {"key": "node-1", "kind": "action", "type": "call_api", "config": {"method": "POST", "url": "https://example.test"}},
	        {"key": "node-2", "kind": "action", "type": "trigger_ai_agent", "config": {"member_id": "` + uuid.NewString() + `"}}
	      ]
	    }
	  }]
	}`
	p, err := New(&fakeAgents{}).Preview(context.Background(), uuid.New(), []byte(doc), ImportOptions{})
	if err != nil {
		t.Fatalf("Preview() = %v", err)
	}
	if !p.CanApply {
		t.Fatalf("preview = %+v", p)
	}
	if len(p.Resources) != 1 || p.Resources[0].Kind != bundledom.KindAutomation || p.Resources[0].Name != "Notify-Triage" {
		t.Fatalf("resources = %+v", p.Resources)
	}
	warnings := strings.Join(p.Resources[0].Warnings, "\n")
	if !strings.Contains(warnings, "call_api") || !strings.Contains(warnings, "trigger_ai_agent") {
		t.Fatalf("warnings = %q", warnings)
	}
}

func TestExportDisambiguatesDuplicateAutomationNames(t *testing.T) {
	projectID := uuid.New()
	a1 := &automationdom.Automation{ID: uuid.New(), ProjectID: projectID, Name: "Same"}
	a2 := &automationdom.Automation{ID: uuid.New(), ProjectID: projectID, Name: "Same"}
	repo := &fakeAutomationRepo{
		automations: []*automationdom.Automation{a1, a2},
		graphs: map[uuid.UUID]*automationdom.Graph{
			a1.ID: {Automation: a1},
			a2.ID: {Automation: a2},
		},
	}
	svc := New(&fakeAgents{}).WithAutomationRepository(repo).WithAgentMemberFinder(fakeAgentMembers{})
	bundle, err := svc.ExportBundle(context.Background(), projectID, ExportOptions{AutomationIDs: []uuid.UUID{a1.ID, a2.ID}})
	if err != nil {
		t.Fatalf("ExportBundle() = %v", err)
	}
	if len(bundle.Resources) != 2 || bundle.Resources[0].Key == bundle.Resources[1].Key {
		t.Fatalf("resources = %+v", bundle.Resources)
	}
	if bundle.Resources[0].Key != "automation/Same" || bundle.Resources[1].Key != "automation/Same-2" {
		t.Fatalf("keys = %q, %q", bundle.Resources[0].Key, bundle.Resources[1].Key)
	}
}

func TestExportRejectsUnresolvedAgentTarget(t *testing.T) {
	projectID, humanMember := uuid.New(), uuid.New()
	automation := &automationdom.Automation{ID: uuid.New(), ProjectID: projectID, Name: "Human-Target"}
	graph := &automationdom.Graph{Automation: automation, Nodes: []*automationdom.Node{{
		ID: uuid.New(), AutomationID: automation.ID, Kind: automationdom.KindAction, Type: string(automationdom.ActionTriggerAIAgent),
		Config: json.RawMessage(`{"member_id":"` + humanMember.String() + `","message":"hi"}`),
	}}}
	repo := &fakeAutomationRepo{
		automations: []*automationdom.Automation{automation},
		graphs:      map[uuid.UUID]*automationdom.Graph{automation.ID: graph},
	}
	svc := New(&fakeAgents{}).WithAutomationRepository(repo).WithAgentMemberFinder(fakeAgentMembers{})
	_, err := svc.ExportBundle(context.Background(), projectID, ExportOptions{AutomationIDs: []uuid.UUID{automation.ID}})
	if !errors.Is(err, ErrAgentMemberUnresolved) {
		t.Fatalf("ExportBundle() = %v, want ErrAgentMemberUnresolved", err)
	}
}

func TestExportKeepsHumanMemberTargetsWithPreviewWarning(t *testing.T) {
	projectID, humanMember := uuid.New(), uuid.New()
	automation := &automationdom.Automation{ID: uuid.New(), ProjectID: projectID, Name: "Notify-Human"}
	graph := &automationdom.Graph{Automation: automation, Nodes: []*automationdom.Node{{
		ID: uuid.New(), AutomationID: automation.ID, Kind: automationdom.KindAction, Type: string(automationdom.ActionNotify),
		Config: json.RawMessage(`{"notify":{"member_ids":["` + humanMember.String() + `"],"message":"hi"}}`),
	}}}
	repo := &fakeAutomationRepo{
		automations: []*automationdom.Automation{automation},
		graphs:      map[uuid.UUID]*automationdom.Graph{automation.ID: graph},
	}
	svc := New(&fakeAgents{}).WithAutomationRepository(repo).WithAgentMemberFinder(fakeAgentMembers{})
	bundle, err := svc.ExportBundle(context.Background(), projectID, ExportOptions{AutomationIDs: []uuid.UUID{automation.ID}})
	if err != nil {
		t.Fatalf("ExportBundle() = %v", err)
	}
	data, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	p, err := svc.Preview(context.Background(), projectID, data, ImportOptions{})
	if err != nil {
		t.Fatalf("Preview() = %v", err)
	}
	if !strings.Contains(strings.Join(p.Resources[0].Warnings, "\n"), "project-specific IDs") {
		t.Fatalf("warnings = %+v", p.Resources[0].Warnings)
	}
}

func TestPreviewWarnsForUnreferencedNullAgentMember(t *testing.T) {
	doc := `{
	  "schema": "paca.config/v1",
	  "resources": [{
	    "key": "automation/Notify",
	    "kind": "automation",
	    "spec": {"name": "Notify", "nodes": [
	      {"key": "node-1", "kind": "action", "type": "trigger_ai_agent", "config": {"member_id": null, "message": "hi"}}
	    ]}
	  }]
	}`
	p, err := New(&fakeAgents{}).Preview(context.Background(), uuid.New(), []byte(doc), ImportOptions{})
	if err != nil {
		t.Fatalf("Preview() = %v", err)
	}
	if !strings.Contains(strings.Join(p.Resources[0].Warnings, "\n"), "no member_id") {
		t.Fatalf("warnings = %+v", p.Resources[0].Warnings)
	}
}

func TestApplyAutomationOnlyDoesNotRequireRoles(t *testing.T) {
	bundle := `{
	  "schema": "paca.config/v1",
	  "resources": [{
	    "key": "automation/Wait-Only",
	    "kind": "automation",
	    "spec": {"name": "Wait-Only", "nodes": [{"key": "node-1", "kind": "action", "type": "wait", "config": {"wait_minutes": 1}}]}
	  }]
	}`
	writer := &fakeWriter{}
	res, err := New(&fakeAgents{}).WithBundleWriter(writer).Apply(context.Background(), uuid.New(), []byte(bundle), ImportOptions{})
	if err != nil {
		t.Fatalf("Apply() = %v", err)
	}
	if len(res.Agents) != 0 || len(res.Automations) != 1 {
		t.Fatalf("result = %+v", res)
	}
	if len(writer.agents) != 0 || len(writer.automations) != 1 {
		t.Fatalf("writer agents=%d automations=%d", len(writer.agents), len(writer.automations))
	}
}

func TestApplyAutomationResolvesReferencesAndCreatesInactive(t *testing.T) {
	bundle := `{
	  "schema": "paca.config/v1",
	  "resources": [
	    {"key":"agent/triage","kind":"agent","spec":{"name":"Triage","handle":"triage","agent_type":"llm","llm_provider":"p","llm_model":"m"}},
	    {"key":"automation/Notify-Triage","kind":"automation","spec":{"name":"Notify-Triage","description":"Runs triage.","nodes":[
	      {"key":"node-1","kind":"action","type":"trigger_ai_agent","config":{"member_id":null,"message":"hello"}},
	      {"key":"node-2","kind":"action","type":"wait","config":{"wait_minutes":5}}
	    ],"edges":[{"from":"node-1","to":"node-2"}]}}
	  ],
	  "references": [{"from":"automation/Notify-Triage#node-1/member_id","to":"ref:agent/triage"}]
	}`
	writer := &fakeWriter{}
	svc := New(&fakeAgents{}).WithBundleWriter(writer).WithEncryptor(fakeEncryptor{})
	res, err := svc.Apply(context.Background(), uuid.New(), []byte(bundle), ImportOptions{RoleIDs: []uuid.UUID{uuid.New()}})
	if err != nil {
		t.Fatalf("Apply() = %v", err)
	}
	if len(res.Agents) != 1 || len(res.Automations) != 1 {
		t.Fatalf("result = %+v", res)
	}
	if len(writer.agents) != 1 || len(writer.automations) != 1 {
		t.Fatalf("writer agents=%d automations=%d", len(writer.agents), len(writer.automations))
	}
	imported := writer.automations[0]
	if imported.Automation.Status != automationdom.StatusInactive {
		t.Fatalf("status = %q, want inactive", imported.Automation.Status)
	}
	if len(imported.Nodes) != 2 || len(imported.Edges) != 1 {
		t.Fatalf("graph = %d nodes, %d edges", len(imported.Nodes), len(imported.Edges))
	}
	if imported.Edges[0].SourceNodeID != imported.Nodes[0].ID || imported.Edges[0].TargetNodeID != imported.Nodes[1].ID {
		t.Fatalf("edge endpoints = %+v, nodes = %+v", imported.Edges[0], imported.Nodes)
	}
	var cfg map[string]any
	if err := json.Unmarshal(imported.Nodes[0].Config, &cfg); err != nil {
		t.Fatalf("node config = %v", err)
	}
	if cfg["member_id"] != writer.agents[0].MemberID.String() {
		t.Fatalf("member_id = %v, want %s", cfg["member_id"], writer.agents[0].MemberID)
	}
}
