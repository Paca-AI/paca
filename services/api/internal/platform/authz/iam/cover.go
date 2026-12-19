package iam

import (
	"slices"
)

// covers reports whether grants allow everything policy allows. Every (action,
// resource) pattern pair of its Allow statements needs one role among grants
// that:
//
//   - has an unconditional Allow covering the pair: every action and resource
//     the pair matches, the statement matches too. A project-scoped grant covers
//     only resources inside its project;
//   - has no Deny, conditional or not, that overlaps the pair at all. A Deny in
//     some other role does not matter (see Evaluate).
//
// Deny statements of policy only narrow it, so they are ignored. A grant with
// no parsable policy covers nothing, and a nil policy is never covered.
func covers(grants []Grant, policy *Policy) bool {
	if policy == nil {
		return false
	}
	for _, st := range policy.Statements {
		if st.Effect != EffectAllow {
			continue
		}
		for _, action := range st.Actions {
			for _, resource := range st.Resources {
				if !slices.ContainsFunc(grants, func(g Grant) bool { return roleCovers(g, action, resource) }) {
					return false
				}
			}
		}
	}
	return true
}

// roleCovers is covers for one pair and one role.
func roleCovers(g Grant, action, resource string) bool {
	if g.Policy == nil || (g.ProjectID != "" && !inProject(g.ProjectID, resource)) {
		return false
	}
	allowed := false
	for _, s := range g.Policy.Statements {
		switch s.Effect {
		case EffectAllow:
			allowed = allowed || (len(s.Conditions) == 0 &&
				anyMatch(s.Actions, action, MatchAction) && anyMatch(s.Resources, resource, patternCovers))
		case EffectDeny:
			if anyOverlap(s.Actions, action, actionsOverlap) && anyOverlap(s.Resources, resource, resourcesOverlap) {
				return false
			}
		}
	}
	return allowed
}

// patternCovers reports whether every resource matching pattern b also matches
// pattern a. A mid-path "*" stands for one segment, a trailing "*" for zero or
// more remaining segments.
func patternCovers(a, b string) bool {
	as, bs := splitPath(a), splitPath(b)
	open := as[len(as)-1] == "*"
	if open {
		as = as[:len(as)-1]
	}
	if len(bs) < len(as) || (!open && len(bs) != len(as)) {
		return false
	}
	for i, seg := range as {
		// b's trailing "*" may match nothing, so it cannot fill a segment a
		// requires.
		if open && i == len(bs)-1 && bs[i] == "*" {
			return false
		}
		if seg != "*" && seg != bs[i] {
			return false
		}
	}
	return true
}

func anyOverlap(patterns []string, v string, overlap func(a, b string) bool) bool {
	for _, p := range patterns {
		if overlap(p, v) {
			return true
		}
	}
	return false
}

// actionsOverlap reports whether two action patterns can match a common
// action. Patterns are "*", "domain:*" or an exact action, so they overlap
// exactly when one matches the other.
func actionsOverlap(a, b string) bool {
	return MatchAction(a, b) || MatchAction(b, a)
}

// resourcesOverlap reports whether two resource patterns can match a common
// resource. A mid-path "*" stands for one segment, a trailing "*" for zero or
// more remaining segments.
func resourcesOverlap(a, b string) bool {
	as, bs := splitPath(a), splitPath(b)
	n := min(len(as), len(bs))
	for i := 0; i < n; i++ {
		if (as[i] == "*" && i == len(as)-1) || (bs[i] == "*" && i == len(bs)-1) {
			return true
		}
		if as[i] != "*" && bs[i] != "*" && as[i] != bs[i] {
			return false
		}
	}
	if len(as) == len(bs) {
		return true
	}
	// One pattern ran out: the longer one overlaps only if what is left of it
	// can match nothing, i.e. it is a single trailing "*".
	rest := as[n:]
	if len(bs) > len(as) {
		rest = bs[n:]
	}
	return len(rest) == 1 && rest[0] == "*"
}
