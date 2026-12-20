package configbundle

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
)

func (s *Service) collectExportGraphs(ctx context.Context, projectID uuid.UUID, explicitIDs []uuid.UUID, agents map[uuid.UUID]*agentdom.Agent, includeDependent bool) ([]*automationdom.Graph, error) {
	if s.automations == nil {
		if len(explicitIDs) > 0 {
			return nil, fmt.Errorf("export: automation export is not configured")
		}
		return nil, nil
	}
	memberSet := map[uuid.UUID]struct{}{}
	for _, a := range agents {
		if a.MemberID != nil {
			memberSet[*a.MemberID] = struct{}{}
		}
	}
	if len(explicitIDs) == 0 && (!includeDependent || len(memberSet) == 0) {
		return nil, nil
	}
	all, err := s.automations.ListAllAutomations(ctx, projectID, nil)
	if err != nil {
		return nil, fmt.Errorf("export: list automations: %w", err)
	}
	byID := make(map[uuid.UUID]*automationdom.Automation, len(all))
	for _, a := range all {
		byID[a.ID] = a
	}
	selected := map[uuid.UUID]bool{}
	var graphs []*automationdom.Graph
	load := func(a *automationdom.Automation) error {
		g, err := s.automations.LoadGraph(ctx, a.ID)
		if err != nil {
			return fmt.Errorf("export automation %s: %w", a.ID, err)
		}
		g.Automation = a
		graphs = append(graphs, g)
		selected[a.ID] = true
		return nil
	}
	for _, id := range explicitIDs {
		a, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("export automation %s: %w", id, automationdom.ErrNotFound)
		}
		if err := load(a); err != nil {
			return nil, err
		}
	}
	if includeDependent && len(memberSet) > 0 {
		for _, a := range all {
			if selected[a.ID] {
				continue
			}
			g, err := s.automations.LoadGraph(ctx, a.ID)
			if err != nil {
				return nil, fmt.Errorf("export automation %s: %w", a.ID, err)
			}
			if graphReferencesMembers(g, memberSet) {
				g.Automation = a
				graphs = append(graphs, g)
				selected[a.ID] = true
			}
		}
	}
	sort.SliceStable(graphs, func(i, j int) bool {
		ei, ej := -1, -1
		for idx, id := range explicitIDs {
			if graphs[i].Automation.ID == id {
				ei = idx
			}
			if graphs[j].Automation.ID == id {
				ej = idx
			}
		}
		if ei >= 0 || ej >= 0 {
			if ei < 0 {
				return false
			}
			if ej < 0 {
				return true
			}
			return ei < ej
		}
		if graphs[i].Automation.Name != graphs[j].Automation.Name {
			return graphs[i].Automation.Name < graphs[j].Automation.Name
		}
		return graphs[i].Automation.ID.String() < graphs[j].Automation.ID.String()
	})
	return graphs, nil
}

func (s *Service) collectReferencedAgents(ctx context.Context, projectID uuid.UUID, graphs []*automationdom.Graph, agents map[uuid.UUID]*agentdom.Agent) ([]uuid.UUID, error) {
	if s.agentMembers == nil || len(graphs) == 0 {
		return nil, nil
	}
	memberSet := collectGraphMemberIDs(graphs)
	if len(memberSet) == 0 {
		return nil, nil
	}
	memberIDs := make([]uuid.UUID, 0, len(memberSet))
	for id := range memberSet {
		memberIDs = append(memberIDs, id)
	}
	found, err := s.agentMembers.VisibleAgentIDsForProjectMembers(ctx, projectID, memberIDs)
	if err != nil {
		return nil, fmt.Errorf("export: resolve agent members: %w", err)
	}
	var extra []uuid.UUID
	for _, agentID := range found {
		if _, already := agents[agentID]; !already {
			extra = append(extra, agentID)
		}
	}
	sort.Slice(extra, func(i, j int) bool { return extra[i].String() < extra[j].String() })
	return extra, nil
}

func (s *Service) ensureAutomationMembersResolved(ctx context.Context, projectID uuid.UUID, graphs []*automationdom.Graph, memberKeys map[uuid.UUID]string) error {
	if s.agentMembers == nil || len(graphs) == 0 {
		return nil
	}
	memberSet := collectGraphMemberIDs(graphs)
	if len(memberSet) == 0 {
		return nil
	}
	memberIDs := make([]uuid.UUID, 0, len(memberSet))
	for id := range memberSet {
		memberIDs = append(memberIDs, id)
	}
	projectMembers, err := s.agentMembers.ProjectMemberIDsInProject(ctx, projectID, memberIDs)
	if err != nil {
		return fmt.Errorf("export: check automation members: %w", err)
	}
	var unresolved []string
	for id := range projectMembers {
		if _, ok := memberKeys[id]; !ok {
			unresolved = append(unresolved, id.String())
		}
	}
	if len(unresolved) > 0 {
		sort.Strings(unresolved)
		return fmt.Errorf("export: automation references project member(s) %s that cannot be remapped; only exported Agents can carry member references", strings.Join(unresolved, ", "))
	}
	return nil
}

func collectGraphMemberIDs(graphs []*automationdom.Graph) map[uuid.UUID]struct{} {
	out := map[uuid.UUID]struct{}{}
	for _, g := range graphs {
		for _, n := range g.Nodes {
			cfg, err := bundledom.DecodeJSONConfig(n.Config)
			if err != nil {
				continue
			}
			walkJSONStrings(cfg, func(s string) {
				if id, err := uuid.Parse(s); err == nil {
					out[id] = struct{}{}
				}
			})
		}
	}
	return out
}

func graphReferencesMembers(graph *automationdom.Graph, members map[uuid.UUID]struct{}) bool {
	for _, n := range graph.Nodes {
		cfg, err := bundledom.DecodeJSONConfig(n.Config)
		if err != nil {
			continue
		}
		found := false
		walkJSONStrings(cfg, func(s string) {
			if found {
				return
			}
			if id, err := uuid.Parse(s); err == nil {
				if _, ok := members[id]; ok {
					found = true
				}
			}
		})
		if found {
			return true
		}
	}
	return false
}

func walkJSONStrings(value any, visit func(string)) {
	switch x := value.(type) {
	case string:
		visit(x)
	case map[string]any:
		for _, v := range x {
			walkJSONStrings(v, visit)
		}
	case []any:
		for _, v := range x {
			walkJSONStrings(v, visit)
		}
	}
}

func serializeAutomationResource(graph *automationdom.Graph, memberKeys map[uuid.UUID]string, resourceKey string) (bundledom.Resource, []bundledom.Reference, error) {
	if graph.Automation == nil {
		return bundledom.Resource{}, nil, fmt.Errorf("missing automation metadata")
	}
	a := graph.Automation
	nodes := graph.Nodes
	nodeKeys := make(map[uuid.UUID]string, len(nodes))
	specNodes := make([]bundledom.AutomationNode, 0, len(nodes))
	var refs []bundledom.Reference
	for i, n := range nodes {
		nodeKey := fmt.Sprintf("node-%d", i+1)
		nodeKeys[n.ID] = nodeKey
		cfg, err := bundledom.DecodeJSONConfig(n.Config)
		if err != nil {
			return bundledom.Resource{}, nil, fmt.Errorf("node %s: %w", n.ID, err)
		}
		sanitizeAutomationConfig(n, cfg)
		replaceMemberReferences(cfg, nil, resourceKey, nodeKey, memberKeys, &refs)
		encoded, err := bundledom.EncodeJSONConfig(cfg)
		if err != nil {
			return bundledom.Resource{}, nil, fmt.Errorf("node %s config: %w", n.ID, err)
		}
		specNodes = append(specNodes, bundledom.AutomationNode{
			Key: nodeKey, Kind: string(n.Kind), Type: n.Type, Config: encoded, PosX: n.PosX, PosY: n.PosY,
		})
	}
	edges := append([]*automationdom.Edge{}, graph.Edges...)
	sort.Slice(edges, func(i, j int) bool {
		fi, ti := nodeKeys[edges[i].SourceNodeID], nodeKeys[edges[i].TargetNodeID]
		fj, tj := nodeKeys[edges[j].SourceNodeID], nodeKeys[edges[j].TargetNodeID]
		if fi != fj {
			return fi < fj
		}
		hi, hj := edgeHandle(edges[i]), edgeHandle(edges[j])
		if hi != hj {
			return hi < hj
		}
		return ti < tj
	})
	specEdges := make([]bundledom.AutomationEdge, 0, len(edges))
	for _, e := range edges {
		from, fromOK := nodeKeys[e.SourceNodeID]
		to, toOK := nodeKeys[e.TargetNodeID]
		if !fromOK || !toOK {
			return bundledom.Resource{}, nil, fmt.Errorf("edge %s references a node outside the automation", e.ID)
		}
		specEdges = append(specEdges, bundledom.AutomationEdge{
			From: from, To: to, SourceHandle: edgeHandle(e),
		})
	}
	return bundledom.Resource{
		Key:  resourceKey,
		Kind: bundledom.KindAutomation,
		Spec: bundledom.ResourceSpec{
			AgentSpec:   bundledom.AgentSpec{Name: a.Name},
			Description: a.Description,
			Nodes:       specNodes,
			Edges:       specEdges,
		},
	}, refs, nil
}

func edgeHandle(e *automationdom.Edge) string {
	if e.SourceHandle == nil {
		return ""
	}
	return *e.SourceHandle
}

func sanitizeAutomationConfig(node *automationdom.Node, cfg map[string]any) {
	if node.Kind == automationdom.KindAction && node.Type == string(automationdom.ActionCallAPI) {
		delete(cfg, "headers")
		delete(cfg, "body")
	}
	sanitizeSensitiveMap(cfg)
}

func sanitizeSensitiveMap(value any) {
	switch x := value.(type) {
	case map[string]any:
		for k, v := range x {
			if bundledom.IsSensitiveName(k) {
				delete(x, k)
				continue
			}
			sanitizeSensitiveMap(v)
		}
	case []any:
		for _, v := range x {
			sanitizeSensitiveMap(v)
		}
	}
}

func replaceMemberReferences(value any, path []string, resourceKey, nodeKey string, memberKeys map[uuid.UUID]string, refs *[]bundledom.Reference) {
	switch x := value.(type) {
	case string:
		id, err := uuid.Parse(x)
		if err != nil {
			return
		}
		target, ok := memberKeys[id]
		if !ok {
			return
		}
		loc := bundledom.ReferenceLocation{ResourceKey: resourceKey, NodeKey: nodeKey, Path: append([]string{}, path...)}
		*refs = append(*refs, bundledom.Reference{
			From: loc.String(),
			To:   bundledom.FormatReferenceTarget(target),
		})
	case map[string]any:
		for k, v := range x {
			child := append(append([]string{}, path...), k)
			nextPath := child
			if id, ok := v.(string); ok {
				if target, found := memberIDKey(id, memberKeys); found {
					loc := bundledom.ReferenceLocation{ResourceKey: resourceKey, NodeKey: nodeKey, Path: nextPath}
					*refs = append(*refs, bundledom.Reference{From: loc.String(), To: bundledom.FormatReferenceTarget(target)})
					x[k] = nil
					continue
				}
			}
			replaceMemberReferences(v, nextPath, resourceKey, nodeKey, memberKeys, refs)
		}
	case []any:
		for i, v := range x {
			child := append(append([]string{}, path...), fmt.Sprintf("%d", i))
			if id, ok := v.(string); ok {
				if target, found := memberIDKey(id, memberKeys); found {
					loc := bundledom.ReferenceLocation{ResourceKey: resourceKey, NodeKey: nodeKey, Path: child}
					*refs = append(*refs, bundledom.Reference{From: loc.String(), To: bundledom.FormatReferenceTarget(target)})
					x[i] = nil
					continue
				}
			}
			replaceMemberReferences(v, child, resourceKey, nodeKey, memberKeys, refs)
		}
	}
}

func memberIDKey(s string, memberKeys map[uuid.UUID]string) (string, bool) {
	id, err := uuid.Parse(s)
	if err != nil {
		return "", false
	}
	target, ok := memberKeys[id]
	return target, ok
}
