package configbundle

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
)

var automationNodeKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

const (
	maxAutomationNameChars         = 255
	maxAutomationNodeTypeChars     = 100
	maxAutomationSourceHandleChars = 100
)

// validateAutomationSpec validates the portable graph of one Automation. It
// checks structure, node keys, edge endpoints/handles and cycles; deeper
// node-config validation belongs to the Automation service when the imported
// Automation is activated.
func validateAutomationSpec(r *Resource, path string) Errors {
	var errs Errors
	sp := path + ".spec"
	switch {
	case strings.TrimSpace(r.Spec.Name) == "":
		errs = append(errs, errf(sp+".name", "required"))
	case r.Spec.Name != strings.TrimSpace(r.Spec.Name):
		errs = append(errs, errf(sp+".name", "must not have leading or trailing spaces"))
	case utf8.RuneCountInString(r.Spec.Name) > maxAutomationNameChars:
		errs = append(errs, errf(sp+".name", "must be at most %d characters", maxAutomationNameChars))
	}

	nodes := make(map[string]*AutomationNode, len(r.Spec.Nodes))
	for i := range r.Spec.Nodes {
		n := &r.Spec.Nodes[i]
		np := fmt.Sprintf("%s.nodes[%d]", sp, i)
		if !automationNodeKeyPattern.MatchString(n.Key) {
			errs = append(errs, errf(np+".key", "%q must match [A-Za-z0-9_-]+", n.Key))
		} else if _, dup := nodes[n.Key]; dup {
			errs = append(errs, errf(np+".key", "duplicate key %q", n.Key))
		} else {
			nodes[n.Key] = n
		}
		switch {
		case !automationdom.ValidKinds[automationdom.Kind(n.Kind)]:
			errs = append(errs, errf(np+".kind", "unsupported kind %q, want trigger, condition or action", n.Kind))
		case strings.TrimSpace(n.Type) == "":
			errs = append(errs, errf(np+".type", "required"))
		case utf8.RuneCountInString(n.Type) > maxAutomationNodeTypeChars:
			errs = append(errs, errf(np+".type", "must be at most %d characters", maxAutomationNodeTypeChars))
		case !validAutomationNodeType(n.Kind, n.Type):
			errs = append(errs, errf(np+".type", "unsupported type %q for kind %q", n.Type, n.Kind))
		}
		if len(n.Config) > 0 {
			cfg, err := DecodeJSONConfig(n.Config)
			if err != nil {
				errs = append(errs, errf(np+".config", "%v", err))
			} else if err := checkSensitiveJSON(cfg, np+".config"); err != nil {
				errs = append(errs, err.(*Error))
			}
		}
	}

	seenEdges := make(map[string]int, len(r.Spec.Edges))
	for i, e := range r.Spec.Edges {
		ep := fmt.Sprintf("%s.edges[%d]", sp, i)
		if e.From == "" {
			errs = append(errs, errf(ep+".from", "required"))
		} else if _, ok := nodes[e.From]; !ok {
			errs = append(errs, errf(ep+".from", "unknown node key %q", e.From))
		}
		if e.To == "" {
			errs = append(errs, errf(ep+".to", "required"))
		} else if _, ok := nodes[e.To]; !ok {
			errs = append(errs, errf(ep+".to", "unknown node key %q", e.To))
		}
		if e.From != "" && e.From == e.To {
			errs = append(errs, errf(ep, "an edge cannot link a node to itself"))
		}
		if utf8.RuneCountInString(e.SourceHandle) > maxAutomationSourceHandleChars {
			errs = append(errs, errf(ep+".source_handle", "must be at most %d characters", maxAutomationSourceHandleChars))
		}
		edgeKey := e.From + "\x00" + e.SourceHandle + "\x00" + e.To
		if prev, dup := seenEdges[edgeKey]; dup {
			errs = append(errs, errf(ep, "duplicate edge, also at edges[%d]", prev))
		} else {
			seenEdges[edgeKey] = i
		}
		if source := nodes[e.From]; source != nil {
			errs = append(errs, validateAutomationEdgeSource(source, e, ep)...)
		}
		if target := nodes[e.To]; target != nil && target.Kind == string(automationdom.KindTrigger) {
			errs = append(errs, errf(ep+".to", "a trigger node cannot have an incoming edge"))
		}
	}
	if len(errs) == 0 && automationGraphHasCycle(nodes, r.Spec.Edges) {
		errs = append(errs, errf(sp+".edges", "automation graph contains a cycle"))
	}
	return errs
}

func validAutomationNodeType(kind, nodeType string) bool {
	switch automationdom.Kind(kind) {
	case automationdom.KindTrigger:
		return automationdom.ValidBuiltinTriggerTypes[automationdom.TriggerType(nodeType)] || isPluginNodeType(nodeType)
	case automationdom.KindCondition:
		return nodeType == automationdom.ConditionNodeType ||
			nodeType == automationdom.JevConditionNodeType ||
			isPluginNodeType(nodeType)
	case automationdom.KindAction:
		return automationdom.ValidBuiltinActionTypes[automationdom.ActionType(nodeType)] || isPluginNodeType(nodeType)
	default:
		return false
	}
}

func isPluginNodeType(nodeType string) bool {
	return strings.Contains(nodeType, ".") && !strings.HasPrefix(nodeType, ".") && !strings.HasSuffix(nodeType, ".")
}

func validateAutomationEdgeSource(source *AutomationNode, e AutomationEdge, path string) Errors {
	kind := automationdom.Kind(source.Kind)
	if kind != automationdom.KindCondition {
		if e.SourceHandle != "" {
			return Errors{errf(path+".source_handle", "only a condition node can have a source_handle")}
		}
		return nil
	}
	if e.SourceHandle == "" {
		return Errors{errf(path+".source_handle", "required when the source is a condition node")}
	}
	if e.SourceHandle == automationdom.ElseHandle {
		return nil
	}
	if !conditionHandleExists(source, e.SourceHandle) {
		return Errors{errf(path+".source_handle", "undeclared branch handle %q", e.SourceHandle)}
	}
	return nil
}

func conditionHandleExists(source *AutomationNode, handle string) bool {
	switch source.Type {
	case automationdom.ConditionNodeType:
		var cfg automationdom.ConditionConfig
		if err := json.Unmarshal(source.Config, &cfg); err != nil {
			return false
		}
		for _, branch := range cfg.Branches {
			if branch.Handle == handle {
				return true
			}
		}
		return false
	case automationdom.JevConditionNodeType:
		var cfg automationdom.JevConditionConfig
		if err := json.Unmarshal(source.Config, &cfg); err != nil {
			return false
		}
		return cfg.HasHandle(handle)
	default:
		return handle == automationdom.PluginConditionTrueHandle || handle == automationdom.ElseHandle
	}
}

func automationGraphHasCycle(nodes map[string]*AutomationNode, edges []AutomationEdge) bool {
	adjacency := make(map[string][]string, len(nodes))
	indegree := make(map[string]int, len(nodes))
	for key := range nodes {
		indegree[key] = 0
	}
	for _, e := range edges {
		if _, ok := nodes[e.From]; !ok {
			continue
		}
		if _, ok := nodes[e.To]; !ok {
			continue
		}
		adjacency[e.From] = append(adjacency[e.From], e.To)
		indegree[e.To]++
	}
	queue := make([]string, 0, len(nodes))
	for key, degree := range indegree {
		if degree == 0 {
			queue = append(queue, key)
		}
	}
	visited := 0
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		visited++
		for _, next := range adjacency[node] {
			indegree[next]--
			if indegree[next] == 0 {
				queue = append(queue, next)
			}
		}
	}
	return visited < len(nodes)
}
