package configbundle

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
	"github.com/Paca-AI/api/internal/domain/n8nimport"
)

// defaultN8nName names an Automation whose workflow has no name.
const defaultN8nName = "Imported n8n workflow"

// maxN8nNameChars is how long the name of an Automation may be. A workflow's
// own name is cut to it; n8n allows longer ones.
const maxN8nNameChars = 255

// N8nImport is one exported n8n workflow and the choices made for it.
type N8nImport struct {
	Workflow []byte
	// Name replaces the name of the workflow when it is not empty.
	Name string
	// ActorID is the user performing the import.
	ActorID *uuid.UUID
}

// N8nNode is one n8n node and the Paca node it becomes. Kind and Type are empty
// when it has no equivalent.
type N8nNode struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	SourceType string `json:"source_type"`
	Kind       string `json:"kind,omitempty"`
	Type       string `json:"type,omitempty"`
}

// N8nPreview is what importing a workflow would create, without writing
// anything. It never holds a value of the workflow's parameters, because one
// may be a secret.
type N8nPreview struct {
	CanApply        bool                       `json:"can_apply"`
	Name            string                     `json:"name"`
	NameConflict    bool                       `json:"name_conflict"`
	Nodes           []N8nNode                  `json:"nodes"`
	Edges           []bundledom.AutomationEdge `json:"edges"`
	Warnings        []n8nimport.Issue          `json:"warnings,omitempty"`
	Unsupported     []n8nimport.Issue          `json:"unsupported,omitempty"`
	SecretsRequired []string                   `json:"secrets_required,omitempty"`
	Errors          []string                   `json:"errors,omitempty"`
}

// PreviewN8n converts an n8n workflow and reports the result. It never writes
// to the database.
func (s *Service) PreviewN8n(ctx context.Context, projectID uuid.UUID, in N8nImport) (*N8nPreview, error) {
	p, _, err := s.convertN8n(ctx, projectID, in)
	return p, err
}

// ApplyN8n re-runs the preview and creates one inactive Automation, in one
// transaction. It refuses a workflow that does not convert completely.
func (s *Service) ApplyN8n(ctx context.Context, projectID uuid.UUID, in N8nImport) (*ApplyResult, error) {
	p, b, err := s.convertN8n(ctx, projectID, in)
	if err != nil {
		return nil, err
	}
	switch {
	case p.NameConflict:
		return nil, fmt.Errorf("%w: an automation named %q already exists", ErrNotReady, p.Name)
	case len(p.Unsupported) > 0:
		return nil, fmt.Errorf("%w: %d parts of the workflow are not supported; preview it for details", ErrNotReady, len(p.Unsupported))
	case !p.CanApply:
		return nil, fmt.Errorf("%w: %s", ErrNotReady, strings.Join(p.Errors, "; "))
	}
	if s.writer == nil {
		return nil, fmt.Errorf("%w: automation import is not configured", ErrNotReady)
	}
	imports, applied, err := s.buildAutomationImports(ctx, projectID, b, nil, ImportOptions{ActorID: in.ActorID}, s.now())
	if err != nil {
		return nil, err
	}
	if err := s.writer.ImportBundle(ctx, nil, imports); err != nil {
		return nil, fmt.Errorf("apply n8n workflow: %w", err)
	}
	return &ApplyResult{Automations: applied, SecretsRequired: p.SecretsRequired}, nil
}

func (s *Service) convertN8n(ctx context.Context, projectID uuid.UUID, in N8nImport) (*N8nPreview, *bundledom.Bundle, error) {
	converted, err := n8nimport.Convert(in.Workflow)
	if err != nil {
		return nil, nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = converted.Name
		if runes := []rune(name); len(runes) > maxN8nNameChars {
			name = strings.TrimSpace(string(runes[:maxN8nNameChars]))
		}
	}
	if name == "" {
		name = defaultN8nName
	}
	p := &N8nPreview{
		Name:            name,
		Nodes:           make([]N8nNode, len(converted.Nodes)),
		Edges:           converted.Edges,
		Warnings:        converted.Warnings,
		Unsupported:     converted.Unsupported,
		SecretsRequired: converted.SecretsRequired,
	}
	if p.NameConflict, err = s.automationNameTaken(ctx, projectID, name); err != nil {
		return nil, nil, fmt.Errorf("preview n8n workflow: %w", err)
	}
	resource := bundledom.Resource{Key: bundledom.CanonicalKey(bundledom.KindAutomation, name), Kind: bundledom.KindAutomation}
	resource.Spec.Name = name
	resource.Spec.Edges = converted.Edges
	for i, n := range converted.Nodes {
		p.Nodes[i] = N8nNode{Key: n.Key, Name: n.Name, SourceType: n.SourceType, Kind: n.Kind, Type: n.Type}
		resource.Spec.Nodes = append(resource.Spec.Nodes, n.AutomationNode)
	}
	b := &bundledom.Bundle{Schema: bundledom.SchemaV1, Resources: []bundledom.Resource{resource}}
	if len(p.Unsupported) == 0 {
		var invalid bundledom.Errors
		if errors.As(bundledom.Validate(b), &invalid) {
			for _, e := range invalid {
				p.Errors = append(p.Errors, strings.TrimPrefix(e.Error(), "resources[0].spec."))
			}
		}
	}
	p.CanApply = !p.NameConflict && len(p.Unsupported) == 0 && len(p.Errors) == 0
	return p, b, nil
}

// automationNameTaken reports whether the project has an Automation with this
// name. Names need not be unique, but an import must not look like it replaced
// an existing Automation.
func (s *Service) automationNameTaken(ctx context.Context, projectID uuid.UUID, name string) (bool, error) {
	if s.automations == nil {
		return false, nil
	}
	existing, err := s.automations.ListAllAutomations(ctx, projectID, nil)
	if err != nil {
		return false, err
	}
	for _, a := range existing {
		if strings.EqualFold(strings.TrimSpace(a.Name), name) {
			return true, nil
		}
	}
	return false, nil
}
