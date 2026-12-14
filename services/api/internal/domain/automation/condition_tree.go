package automationdom

import (
	"encoding/json"
	"fmt"
)

const (
	maxConditionDepth  = 8
	maxConditionLeaves = 50
)

// ConditionTree is either a comparison (embedded to keep the original wire
// format) or a group. Only the branch root may be nil, a legacy catch-all.
type ConditionTree struct {
	*ConditionLeaf
	Op       string          `json:"op,omitempty"`
	Children []ConditionTree `json:"children,omitempty"`
}

// UnmarshalJSON bounds the tree before any leaf can trigger a task lookup.
// The root counts as level one. Each branch gets its own leaf budget.
func (t *ConditionTree) UnmarshalJSON(data []byte) error {
	remaining := maxConditionLeaves
	return t.decode(data, 1, &remaining)
}

func (t *ConditionTree) decode(data []byte, depth int, remaining *int) error {
	if depth > maxConditionDepth {
		return fmt.Errorf("condition tree exceeds %d levels", maxConditionDepth)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	op, children := fields["op"], fields["children"]
	if op == nil && children == nil {
		if fields["field"] == nil {
			return fmt.Errorf("condition requires a field or a group")
		}
		if *remaining == 0 {
			return fmt.Errorf("condition tree exceeds %d leaves", maxConditionLeaves)
		}
		*remaining--
		*t = ConditionTree{ConditionLeaf: &ConditionLeaf{}}
		return json.Unmarshal(data, t.ConditionLeaf)
	}
	if op == nil || children == nil || len(fields) != 2 {
		return fmt.Errorf("condition group requires only op and children")
	}
	*t = ConditionTree{}
	if err := json.Unmarshal(op, &t.Op); err != nil {
		return err
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(children, &raw); err != nil {
		return err
	}
	switch t.Op {
	case "and", "or":
		if len(raw) < 2 {
			return fmt.Errorf("condition %q requires at least two children", t.Op)
		}
	case "not":
		if len(raw) != 1 {
			return fmt.Errorf("condition \"not\" requires exactly one child")
		}
	default:
		return fmt.Errorf("unknown condition group operator %q", t.Op)
	}
	if len(raw) > *remaining {
		return fmt.Errorf("condition tree exceeds %d leaves", maxConditionLeaves)
	}
	t.Children = make([]ConditionTree, len(raw))
	for i, child := range raw {
		if err := t.Children[i].decode(child, depth+1, remaining); err != nil {
			return fmt.Errorf("children[%d]: %w", i, err)
		}
	}
	return nil
}

// Evaluate visits leaves in order. A skipped comparison must not resolve its
// target, and an error resolving a target is never a match (even under NOT).
func (t *ConditionTree) Evaluate(evaluateLeaf func(*ConditionLeaf) (bool, error)) (bool, error) {
	if t == nil {
		return true, nil
	}
	if t.ConditionLeaf != nil {
		return evaluateLeaf(t.ConditionLeaf)
	}
	for i := range t.Children {
		matched, err := t.Children[i].Evaluate(evaluateLeaf)
		if err != nil {
			return false, err
		}
		switch t.Op {
		case "not":
			return !matched, nil
		case "and":
			if !matched {
				return false, nil
			}
		case "or":
			if matched {
				return true, nil
			}
		}
	}
	return t.Op == "and", nil
}
