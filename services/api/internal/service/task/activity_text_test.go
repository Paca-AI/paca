package tasksvc

import (
	"encoding/json"
	"testing"
)

func TestExtractTextFromBlocks_TableDoesNotBlankComment(t *testing.T) {
	raw := json.RawMessage(`[
		{"type":"paragraph","content":[{"type":"text","text":"please check"}]},
		{"type":"table","content":{"type":"tableContent","rows":[{"cells":[[{"type":"text","text":"cell"}]]}]}},
		{"type":"paragraph","content":[{"type":"text","text":"the totals"}]}
	]`)
	if got, want := extractTextFromBlocks(raw), "please check the totals"; got != want {
		t.Fatalf("extractTextFromBlocks() = %q, want %q", got, want)
	}
}
