package docsvc

import (
	"encoding/json"
	"testing"
)

func TestCommentText_TableDoesNotBlankComment(t *testing.T) {
	raw := json.RawMessage(`[
		{"type":"paragraph","content":[{"type":"teamMention","props":{"id":"u1","name":"Agent"}},{"type":"text","text":" review this"}]},
		{"type":"table","content":{"type":"tableContent","rows":[{"cells":[[{"type":"text","text":"cell"}]]}]}},
		{"type":"paragraph","content":[{"type":"text","text":"thanks"}]}
	]`)
	if got, want := commentText(raw), "@Agent review this\nthanks"; got != want {
		t.Fatalf("commentText() = %q, want %q", got, want)
	}
}
