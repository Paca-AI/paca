package hooks

import "sort"

// MatchingHooks returns the enabled hooks configured for event, ordered by
// Position (stable for equal positions). An empty or "*" matcher matches
// every hook of the event; any other matcher must equal one of toolNames,
// so a non-empty matcher never matches a non-tool event unless the caller
// supplies tool names for it.
func MatchingHooks(all []Hook, event Event, toolNames []string) []Hook {
	ordered := append([]Hook(nil), all...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].Position < ordered[j].Position
	})
	matched := make([]Hook, 0, len(ordered))
	for _, hook := range ordered {
		if !hook.Enabled || hook.Event != event {
			continue
		}
		if !matcherMatches(hook.Matcher, toolNames) {
			continue
		}
		matched = append(matched, hook)
	}
	return matched
}

func matcherMatches(matcher string, toolNames []string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	for _, name := range toolNames {
		if matcher == name {
			return true
		}
	}
	return false
}
