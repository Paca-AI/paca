package mention_test

import (
	"encoding/json"
	"testing"

	"github.com/Paca-AI/api/internal/pkg/mention"
)

func mentionIDs(mentions []mention.Mention) []string {
	ids := make([]string, 0, len(mentions))
	for _, m := range mentions {
		ids = append(ids, m.ID)
	}
	return ids
}

func TestExtractMentionsFromBlocks_TopLevel(t *testing.T) {
	raw := `[{"type":"paragraph","content":[
		{"type":"text","text":"hi "},
		{"type":"teamMention","props":{"id":"u1","name":"Alice"}},
		{"type":"taskReference","props":{"id":"t1","title":"Fix login"}},
		{"type":"docReference","props":{"id":"d1","title":"Spec"}}
	]}]`
	got := mention.ExtractMentionsFromBlocks(json.RawMessage(raw))
	if len(got) != 3 {
		t.Fatalf("expected 3 mentions, got %+v", got)
	}
	if got[0].Type != mention.MentionTypeTeam || got[0].Name != "Alice" {
		t.Errorf("unexpected team mention %+v", got[0])
	}
	if got[1].Type != mention.MentionTypeTask || got[1].Name != "Fix login" {
		t.Errorf("unexpected task reference %+v", got[1])
	}
	if got[2].Type != mention.MentionTypeDoc || got[2].Name != "Spec" {
		t.Errorf("unexpected doc reference %+v", got[2])
	}
}

func TestExtractMentionsFromBlocks_NestedChildren(t *testing.T) {
	raw := `[{"type":"bulletListItem","content":[{"type":"text","text":"parent"}],"children":[
		{"type":"bulletListItem","content":[{"type":"teamMention","props":{"id":"u1","name":"Alice"}}],"children":[
			{"type":"bulletListItem","content":[{"type":"teamMention","props":{"id":"u2","name":"Bob"}}]}
		]}
	]}]`
	got := mentionIDs(mention.ExtractMentionsFromBlocks(json.RawMessage(raw)))
	if len(got) != 2 || got[0] != "u1" || got[1] != "u2" {
		t.Fatalf("expected mentions in nested children [u1 u2], got %v", got)
	}
}

func TestExtractMentionsFromBlocks_TableDoesNotDropOtherMentions(t *testing.T) {
	raw := `[
		{"type":"paragraph","content":[{"type":"teamMention","props":{"id":"u1","name":"Alice"}}]},
		{"type":"table","content":{"type":"tableContent","rows":[{"cells":[[{"type":"text","text":"cell"}]]}]}},
		{"type":"paragraph","content":[{"type":"teamMention","props":{"id":"u2","name":"Bob"}}]}
	]`
	got := mentionIDs(mention.ExtractMentionsFromBlocks(json.RawMessage(raw)))
	if len(got) != 2 || got[0] != "u1" || got[1] != "u2" {
		t.Fatalf("expected mentions around a table [u1 u2], got %v", got)
	}
}

func TestExtractMentionsFromBlocks_TableCells(t *testing.T) {
	raw := `[
		{"type":"table","content":{"type":"tableContent","rows":[
			{"cells":[
				[{"type":"teamMention","props":{"id":"u1","name":"Alice"}}],
				{"type":"tableCell","content":[{"type":"text","text":"see "},{"type":"taskReference","props":{"id":"t1","title":"Fix login"}}]}
			]},
			{"cells":[{"type":"tableCell","content":[{"type":"teamMention","props":{"id":"u2","name":"Bob"}}]}]}
		]}},
		{"type":"paragraph","content":[{"type":"teamMention","props":{"id":"u3","name":"Carol"}}]}
	]`
	got := mentionIDs(mention.ExtractMentionsFromBlocks(json.RawMessage(raw)))
	if len(got) != 4 || got[0] != "u1" || got[1] != "t1" || got[2] != "u2" || got[3] != "u3" {
		t.Fatalf("expected mentions in table cells and after the table [u1 t1 u2 u3], got %v", got)
	}
}

func TestExtractMentionsFromBlocks_InvalidJSON(t *testing.T) {
	if got := mention.ExtractMentionsFromBlocks(json.RawMessage(`{"text":"legacy"}`)); got != nil {
		t.Fatalf("expected nil for non-array content, got %+v", got)
	}
}

func TestExtractTeamMentionsFromBlocks_OnlyTeamMentions(t *testing.T) {
	raw := `[{"type":"paragraph","content":[
		{"type":"taskReference","props":{"id":"t1","title":"Fix login"}}
	],"children":[
		{"type":"paragraph","content":[{"type":"teamMention","props":{"id":"u1","name":"Alice"}}]}
	]}]`
	got := mention.ExtractTeamMentionsFromBlocks(json.RawMessage(raw))
	if len(got) != 1 || got[0].ID != "u1" || got[0].Type != mention.MentionTypeTeam {
		t.Fatalf("expected only the nested team mention, got %+v", got)
	}
}
