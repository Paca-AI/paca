package iam

import (
	"slices"
	"strings"
)

// Grant is one role attachment's policy. ProjectID == "" means platform-wide;
// otherwise the policy only ever applies to resources inside that project.
type Grant struct {
	RoleID    string
	ProjectID string
	Policy    *Policy
	// ViaGroup marks a role held through the project's group.
	ViaGroup bool
}

// Request is one authorization question. Attrs holds the condition-key
// values (principal.*, resource.*, typed keys); an attribute may be
// multi-valued, and an absent key or empty list means "no such attribute".
type Request struct {
	Action   string
	Resource string
	Attrs    map[string][]string
	// Through is a resource the request reaches along the way, such as the
	// agent of a conversation. A role needs no Allow on it, but a Deny of the
	// role that covers it bars the role from the request.
	Through *Through
}

// Through is the resource a Request reaches along the way, with the values of
// its own condition keys.
type Through struct {
	Resource string
	Attrs    map[string][]string
}

// MatchedStatement identifies a statement that matched a request.
type MatchedStatement struct {
	RoleID string
	Sid    string
	Effect Effect
	Index  int
}

// Result is the outcome of Evaluate.
type Result struct {
	Allowed bool
	Matched []MatchedStatement
	// InvalidAttribute is set when an AttributeExpander reports that a
	// caller-supplied reference attribute (for example "task.status_id" or
	// "doc.folder_id") does not exist or does not belong to the project.
	// Allowed is always false when InvalidAttribute is non-empty.
	InvalidAttribute string
	InvalidValue     string
}

func inProject(projectID, resource string) bool {
	p := "project/" + projectID
	return resource == p || strings.HasPrefix(resource, p+"/")
}

// Evaluate applies default-deny evaluation, one role at a time: a role allows
// the request when one of its Allow statements matches and none of its Deny
// statements does, and the request is allowed when any attached role allows it.
// A Deny therefore limits only the role it is written in; it never takes away
// what another role gives.
func Evaluate(grants []Grant, req Request) Result {
	var res Result
	for _, g := range grants {
		if g.Policy == nil || (g.ProjectID != "" && !inProject(g.ProjectID, req.Resource)) {
			continue
		}
		allow, deny := false, req.Through != nil && deniesThrough(g.Policy, req)
		for i, st := range g.Policy.Statements {
			if !anyMatch(st.Actions, req.Action, MatchAction) || !anyMatch(st.Resources, req.Resource, MatchResource) {
				continue
			}
			holds, known := conditionsHold(st.Conditions, req.Attrs)
			// Unknown operator: fail closed — never grants, always denies.
			if !known {
				holds = st.Effect == EffectDeny
			}
			if !holds {
				continue
			}
			res.Matched = append(res.Matched, MatchedStatement{RoleID: g.RoleID, Sid: st.Sid, Effect: st.Effect, Index: i})
			switch st.Effect {
			case EffectDeny:
				deny = true
			case EffectAllow:
				allow = true
			}
		}
		res.Allowed = res.Allowed || (allow && !deny)
	}
	return res
}

// deniesThrough reports whether a Deny of policy covers req.Through. A Deny
// with a condition on an attribute of the requested resource's own kind is
// about that resource, not the one reached through it, where the attribute is
// absent and a negated condition would always hold.
func deniesThrough(policy *Policy, req Request) bool {
	own := ResourceKindOf(req.Resource) + "."
	for _, st := range policy.Statements {
		if st.Effect != EffectDeny || conditionsUse(st.Conditions, own) ||
			!anyMatch(st.Actions, req.Action, MatchAction) || !anyMatch(st.Resources, req.Through.Resource, MatchResource) {
			continue
		}
		// An unknown operator fails closed: the Deny applies.
		if holds, known := conditionsHold(st.Conditions, req.Through.Attrs); holds || !known {
			return true
		}
	}
	return false
}

func conditionsUse(c Conditions, prefix string) bool {
	for _, kv := range c {
		for key := range kv {
			if strings.HasPrefix(key, prefix) {
				return true
			}
		}
	}
	return false
}

func anyMatch(patterns []string, v string, m func(p, v string) bool) bool {
	for _, p := range patterns {
		if m(p, v) {
			return true
		}
	}
	return false
}

// knownOperator reports whether op is a supported condition operator.
// ConditionOperators (validate.go) is the single list of names; evalOp's
// switch is the implementation and a test ensures every listed name is handled.
func knownOperator(op string) bool {
	return slices.Contains(ConditionOperators, op)
}

// conditionsHold returns (holds, known). known is false when a statement uses
// an operator this evaluator does not implement. Every operator name is
// checked first (even with an empty key map) so the result never depends on
// map iteration order.
func conditionsHold(c Conditions, attrs map[string][]string) (bool, bool) {
	for op := range c {
		if !knownOperator(op) {
			return false, false
		}
	}
	for op, kv := range c {
		for key, want := range kv {
			if ok, _ := evalOp(op, attrs[key], want); !ok {
				return false, true
			}
		}
	}
	return true, true
}

// evalOp evaluates one operator against an attribute's values. An empty
// (or nil) got means the attribute is absent. Positive operators hold if ANY
// value satisfies; negated operators hold only if NO value is in want.
func evalOp(op string, got []string, want ValueList) (ok, known bool) {
	switch op {
	case "StringEquals", "In":
		return anyValue(got, func(v string) bool { return slices.Contains(want, v) }), true
	case "StringNotEquals", "NotIn":
		return !anyValue(got, func(v string) bool { return slices.Contains(want, v) }), true
	case "StringLike":
		return anyValue(got, func(v string) bool { return globAny(want, v) }), true
	case "StringNotLike":
		return !anyValue(got, func(v string) bool { return globAny(want, v) }), true
	case "Bool":
		return len(want) == 1 && anyValue(got, func(v string) bool { return v == want[0] }), true
	default:
		return false, false
	}
}

func globAny(patterns ValueList, v string) bool {
	for _, w := range patterns {
		if globMatch(w, v) {
			return true
		}
	}
	return false
}

func anyValue(vals []string, pred func(string) bool) bool {
	for _, v := range vals {
		if pred(v) {
			return true
		}
	}
	return false
}

// ReferencedConditionKeys returns every condition key the grants mention, so a
// caller can load exactly those attributes (lazily) before evaluating.
func ReferencedConditionKeys(grants []Grant) map[string]struct{} {
	keys := map[string]struct{}{}
	for _, g := range grants {
		if g.Policy == nil {
			continue
		}
		for _, st := range g.Policy.Statements {
			for _, kv := range st.Conditions {
				for k := range kv {
					keys[k] = struct{}{}
				}
			}
		}
	}
	return keys
}
