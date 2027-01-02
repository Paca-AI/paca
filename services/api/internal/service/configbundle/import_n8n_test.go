package configbundle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
)

const n8nWorkflow = `{"name":"Nightly ping","nodes":[
	{"name":"Every night","type":"n8n-nodes-base.scheduleTrigger","typeVersion":1.2,"position":[0,0],
	 "parameters":{"rule":{"interval":[{"triggerAtHour":2,"triggerAtMinute":0}]}}},
	{"name":"Ping","type":"n8n-nodes-base.httpRequest","typeVersion":4.2,"position":[200,0],
	 "parameters":{"url":"https://example.com/ping","sendHeaders":true,"headerParameters":{"parameters":[
		{"name":"X-Source","value":"paca"},{"name":"Authorization","value":"Bearer canary-token"}]}}}],
	"connections":{"Every night":{"main":[[{"node":"Ping","type":"main","index":0}]]}},
	"settings":{"timezone":"UTC"}}`

func n8nService(existing ...string) (*Service, *fakeWriter) {
	repo := &fakeAutomationRepo{}
	for _, name := range existing {
		repo.automations = append(repo.automations, &automationdom.Automation{Name: name})
	}
	w := &fakeWriter{}
	return New(&fakeAgents{}).WithAutomationRepository(repo).WithBundleWriter(w).WithEncryptor(fakeEncryptor{}), w
}

func TestPreviewN8nShowsTheResultWithoutWriting(t *testing.T) {
	svc, w := n8nService()
	p, err := svc.PreviewN8n(context.Background(), uuid.New(), N8nImport{Workflow: []byte(n8nWorkflow)})
	if err != nil {
		t.Fatal(err)
	}
	if !p.CanApply || p.Name != "Nightly ping" || len(p.Nodes) != 2 || len(p.Edges) != 1 {
		t.Fatalf("preview = %+v", p)
	}
	if got := p.Nodes[1]; got.Name != "Ping" || got.SourceType != "n8n-nodes-base.httpRequest" || got.Type != "call_api" {
		t.Errorf("node = %+v", got)
	}
	if len(p.SecretsRequired) != 1 || p.SecretsRequired[0] != "Ping: header Authorization" {
		t.Errorf("secrets = %v", p.SecretsRequired)
	}
	if raw, _ := json.Marshal(p); strings.Contains(string(raw), "canary") {
		t.Errorf("preview has the secret: %s", raw)
	}
	if len(w.automations) > 0 {
		t.Error("preview wrote an automation")
	}
}

func TestApplyN8nCreatesOneInactiveAutomation(t *testing.T) {
	svc, w := n8nService("Nightly ping")
	projectID := uuid.New()
	res, err := svc.ApplyN8n(context.Background(), projectID, N8nImport{Workflow: []byte(n8nWorkflow), Name: " Ping at night "})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.automations) != 1 || len(w.agents) != 0 || len(res.Automations) != 1 {
		t.Fatalf("wrote %d automations and %d agents, result %+v", len(w.automations), len(w.agents), res)
	}
	got := w.automations[0]
	if got.Automation.Name != "Ping at night" || got.Automation.Status != automationdom.StatusInactive || got.Automation.ProjectID != projectID {
		t.Errorf("automation = %+v", got.Automation)
	}
	if len(got.Edges) != 1 || got.Edges[0].SourceNodeID != got.Nodes[0].ID || got.Edges[0].TargetNodeID != got.Nodes[1].ID {
		t.Errorf("edges = %+v", got.Edges)
	}
	config := string(got.Nodes[1].Config)
	if strings.Contains(config, "canary") || !strings.Contains(config, `"Authorization":""`) {
		t.Errorf("config = %s", config)
	}
	if strings.Contains(config, `"paca"`) {
		t.Errorf("header value is not encrypted: %s", config)
	}
}

func TestN8nImportRefusals(t *testing.T) {
	apply := func(workflow, name string) (*N8nPreview, error) {
		t.Helper()
		svc, w := n8nService("nightly PING")
		in := N8nImport{Workflow: []byte(workflow), Name: name}
		p, err := svc.PreviewN8n(context.Background(), uuid.New(), in)
		if err != nil {
			t.Fatal(err)
		}
		_, err = svc.ApplyN8n(context.Background(), uuid.New(), in)
		if len(w.automations) > 0 {
			t.Error("a refused import wrote an automation")
		}
		return p, err
	}

	p, err := apply(n8nWorkflow, "")
	if !p.NameConflict || p.CanApply || !errors.Is(err, ErrNotReady) {
		t.Errorf("taken name: preview %+v, error %v", p, err)
	}
	p, err = apply(strings.Replace(n8nWorkflow, "base.httpRequest", "base.slack", 1), "New")
	if len(p.Unsupported) != 1 || p.Unsupported[0].Node != "Ping" || p.CanApply || !errors.Is(err, ErrNotReady) {
		t.Errorf("unsupported node: preview %+v, error %v", p, err)
	}
	p, err = apply(strings.Replace(n8nWorkflow, `"connections":{`, `"connections":{"Ping":{"main":[[{"node":"Ping","type":"main","index":0}]]},`, 1), "New")
	if len(p.Errors) == 0 || p.CanApply || !errors.Is(err, ErrNotReady) {
		t.Errorf("loop: preview %+v, error %v", p, err)
	}

	svc, _ := n8nService()
	var invalid *bundledom.Error
	if _, err := svc.PreviewN8n(context.Background(), uuid.New(), N8nImport{Workflow: []byte(`{"schema":"paca.config/v1"}`)}); !errors.As(err, &invalid) {
		t.Errorf("other file: error %v", err)
	}
}

func TestN8nImportNames(t *testing.T) {
	svc, _ := n8nService()
	for from, want := range map[string]string{"": defaultN8nName, strings.Repeat("é", 300): strings.Repeat("é", 255), "a/b #1%": "a/b #1%"} {
		p, err := svc.PreviewN8n(context.Background(), uuid.New(), N8nImport{Workflow: []byte(strings.Replace(n8nWorkflow, "Nightly ping", from, 1))})
		if err != nil {
			t.Fatal(err)
		}
		if p.Name != want || !p.CanApply {
			t.Errorf("name %.20q = %.20q, errors %v", from, p.Name, p.Errors)
		}
	}
}
