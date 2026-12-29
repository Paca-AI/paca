package configbundle

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
)

// previewAutomationResource adds warnings for Automation-specific risks that
// are not schema errors: outbound call_api actions and unresolved agent
// member references. Automations are always created inactive, so deeper node
// validation happens when the user activates them.
func previewAutomationResource(b *bundledom.Bundle, r *bundledom.Resource, rp *ResourcePreview) {
	referenced := make(map[string]bool)
	for _, ref := range b.References {
		loc, err := bundledom.ParseReferenceLocation(ref.From)
		if err == nil && loc.ResourceKey == r.Key {
			referenced[loc.NodeKey+"/"+strings.Join(loc.Path, "/")] = true
		}
	}
	for _, node := range r.Spec.Nodes {
		cfg, err := bundledom.DecodeJSONConfig(node.Config)
		if err == nil {
			hasUUID := false
			walkJSONStrings(cfg, func(value string) {
				if hasUUID {
					return
				}
				if _, parseErr := uuid.Parse(value); parseErr == nil {
					hasUUID = true
				}
			})
			if hasUUID {
				rp.Warnings = append(rp.Warnings, fmt.Sprintf(
					"automation node %q contains project-specific IDs that are not remapped; review it before activation",
					node.Key,
				))
			}
		}
		if node.Kind != string(automationdom.KindAction) {
			continue
		}
		actionType := automationdom.ActionType(node.Type)
		if actionType == automationdom.ActionCallAPI {
			rp.Warnings = append(rp.Warnings, fmt.Sprintf(
				"call_api action node %q makes outbound HTTP requests; review its destination and payload before activation",
				node.Key,
			))
			continue
		}
		if actionType != automationdom.ActionTriggerAIAgent || err != nil {
			continue
		}
		member := cfg["member_id"]
		if member != nil && fmt.Sprint(member) != "" {
			rp.Warnings = append(rp.Warnings, fmt.Sprintf(
				"trigger_ai_agent action node %q targets a project member that is not mapped by this bundle; update it before activation",
				node.Key,
			))
		} else if !referenced[node.Key+"/member_id"] {
			rp.Warnings = append(rp.Warnings, fmt.Sprintf(
				"trigger_ai_agent action node %q has no member_id; choose an agent before activation",
				node.Key,
			))
		}
	}
	rp.Warnings = append(rp.Warnings, "Automation will be created inactive; review node references before activation")
}

func (s *Service) buildAutomationImports(ctx context.Context, projectID uuid.UUID, b *bundledom.Bundle, agentMembers map[string]uuid.UUID, opts ImportOptions, now time.Time) ([]automationdom.ImportAutomation, []AppliedAutomation, error) {
	refsByResource := make(map[string][]bundledom.Reference)
	for _, ref := range b.References {
		loc, err := bundledom.ParseReferenceLocation(ref.From)
		if err != nil {
			return nil, nil, err
		}
		refsByResource[loc.ResourceKey] = append(refsByResource[loc.ResourceKey], ref)
	}
	var createdBy *uuid.UUID
	if opts.ActorID != nil && s.members != nil {
		if member, err := s.members.FindMember(ctx, projectID, *opts.ActorID); err == nil {
			createdBy = &member.ID
		}
	}
	var imports []automationdom.ImportAutomation
	var applied []AppliedAutomation
	for i := range b.Resources {
		r := &b.Resources[i]
		if r.Kind != bundledom.KindAutomation {
			continue
		}
		automationID := s.newID()
		automation := &automationdom.Automation{
			ID:          automationID,
			ProjectID:   projectID,
			Name:        r.Spec.Name,
			Description: r.Spec.Description,
			Status:      automationdom.StatusInactive,
			CreatedBy:   createdBy,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		nodeIDs := make(map[string]uuid.UUID, len(r.Spec.Nodes))
		nodes := make([]*automationdom.Node, 0, len(r.Spec.Nodes))
		for j := range r.Spec.Nodes {
			n := &r.Spec.Nodes[j]
			config, err := applyNodeReferences(r.Key, n, refsByResource[r.Key], agentMembers)
			if err != nil {
				return nil, nil, fmt.Errorf("apply automation %q node %q: %w", r.Spec.Name, n.Key, err)
			}
			if n.Type == string(automationdom.ActionCallAPI) {
				if config, err = automationdom.MapCallAPISecrets(config, s.sealImported); err != nil {
					return nil, nil, fmt.Errorf("apply automation %q node %q: %w", r.Spec.Name, n.Key, err)
				}
			}
			nodeID := s.newID()
			nodeIDs[n.Key] = nodeID
			nodes = append(nodes, &automationdom.Node{
				ID:           nodeID,
				AutomationID: automationID,
				Kind:         automationdom.Kind(n.Kind),
				Type:         n.Type,
				Config:       config,
				PosX:         n.PosX,
				PosY:         n.PosY,
				CreatedAt:    now,
				UpdatedAt:    now,
			})
		}
		edges := make([]*automationdom.Edge, 0, len(r.Spec.Edges))
		for j := range r.Spec.Edges {
			e := &r.Spec.Edges[j]
			from, fromOK := nodeIDs[e.From]
			to, toOK := nodeIDs[e.To]
			if !fromOK || !toOK {
				return nil, nil, fmt.Errorf("apply automation %q: edge references an unknown node", r.Spec.Name)
			}
			edge := &automationdom.Edge{
				ID:           s.newID(),
				AutomationID: automationID,
				SourceNodeID: from,
				TargetNodeID: to,
				CreatedAt:    now,
			}
			if e.SourceHandle != "" {
				handle := e.SourceHandle
				edge.SourceHandle = &handle
			}
			edges = append(edges, edge)
		}
		imports = append(imports, automationdom.ImportAutomation{
			Automation: automation,
			Nodes:      nodes,
			Edges:      edges,
		})
		applied = append(applied, AppliedAutomation{ID: automationID, Name: automation.Name})
	}
	return imports, applied, nil
}

// sealImported encrypts one call_api secret a bundle carries.
func (s *Service) sealImported(_, value string) (string, error) {
	if s.encryptor == nil {
		return "", fmt.Errorf("%w: call_api header values and body need encryption, which is not configured", ErrNotReady)
	}
	return s.encryptor.Seal(value)
}

func applyNodeReferences(resourceKey string, node *bundledom.AutomationNode, refs []bundledom.Reference, agentMembers map[string]uuid.UUID) (json.RawMessage, error) {
	var applicable []bundledom.ReferenceLocation
	for _, ref := range refs {
		loc, err := bundledom.ParseReferenceLocation(ref.From)
		if err != nil {
			return nil, err
		}
		if loc.NodeKey == node.Key {
			applicable = append(applicable, loc)
		}
	}
	if len(applicable) == 0 {
		if len(node.Config) == 0 {
			return json.RawMessage("{}"), nil
		}
		return node.Config, nil
	}
	config, err := bundledom.DecodeJSONConfig(node.Config)
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		loc, err := bundledom.ParseReferenceLocation(ref.From)
		if err != nil {
			return nil, err
		}
		if loc.NodeKey != node.Key {
			continue
		}
		targetKey, err := bundledom.ParseReferenceTarget(ref.To)
		if err != nil {
			return nil, err
		}
		memberID, ok := agentMembers[targetKey]
		if !ok {
			return nil, fmt.Errorf("reference target %q has no imported agent member", targetKey)
		}
		if err := bundledom.SetJSONPointer(config, loc.Path, memberID.String()); err != nil {
			return nil, err
		}
	}
	data, err := bundledom.EncodeJSONConfig(config)
	if err != nil {
		return nil, err
	}
	return data, nil
}
