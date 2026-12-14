package automationdom

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConditionTreeRoundTrip(t *testing.T) {
	for _, raw := range []string{
		`null`,
		`{"field":"title","operator":"is_empty"}`,
		`{"op":"or","children":[{"op":"not","children":[{"field":"custom_field","field_key":"cost","operator":"equals","value":0}]},{"field":"tags","operator":"contains","value":"urgent","target":{"kind":"children"},"match_mode":"all"}]}`,
	} {
		var tree *ConditionTree
		require.NoError(t, json.Unmarshal([]byte(raw), &tree))
		encoded, err := json.Marshal(tree)
		require.NoError(t, err)
		require.JSONEq(t, raw, string(encoded))
	}
}

func TestConditionTreeShortCircuit(t *testing.T) {
	first := ConditionTree{ConditionLeaf: leaf(FieldTitle, OpEquals, "ready")}
	second := ConditionTree{ConditionLeaf: leaf(FieldChildCount, OpEquals, 1)}
	lookupErr := errors.New("children unavailable")
	for _, tc := range []struct {
		op                          string
		firstMatch, want, wantError bool
	}{
		{"and", false, false, false},
		{"or", true, true, false},
		{"and", true, false, true},
		{"or", false, false, true},
	} {
		tree := ConditionTree{Op: tc.op, Children: []ConditionTree{first, {Op: "not", Children: []ConditionTree{second}}}}
		matched, err := tree.Evaluate(func(l *ConditionLeaf) (bool, error) {
			if l.Field == FieldTitle {
				return tc.firstMatch, nil
			}
			return false, lookupErr
		})
		if tc.wantError {
			require.ErrorIs(t, err, lookupErr)
		} else {
			require.NoError(t, err)
		}
		require.Equal(t, tc.want, matched)
	}
}

func TestConditionTreeOrEvaluatesUntilMatch(t *testing.T) {
	var tree ConditionTree
	require.NoError(t, json.Unmarshal([]byte(`{"op":"or","children":[
        {"field":"title","operator":"equals","value":"a"},
        {"field":"title","operator":"equals","value":"b"},
        {"field":"title","operator":"equals","value":"c"}
    ]}`), &tree))
	var visited []any
	matched, err := tree.Evaluate(func(l *ConditionLeaf) (bool, error) {
		visited = append(visited, l.Value)
		return l.Value == "b", nil
	})
	require.NoError(t, err)
	require.True(t, matched)
	require.Equal(t, []any{"a", "b"}, visited)
}

func TestConditionTreeNilRootMatches(t *testing.T) {
	var tree *ConditionTree
	matched, err := tree.Evaluate(nil)
	require.NoError(t, err)
	require.True(t, matched)
}
