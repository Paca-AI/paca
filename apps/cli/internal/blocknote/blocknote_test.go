package blocknote

import (
	"encoding/json"
	"os"
	"testing"

	blocknote2md "github.com/Paca-AI/go-blocknote2md"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stripIDs(v any) any {
	switch t := v.(type) {
	case []any:
		for i := range t {
			t[i] = stripIDs(t[i])
		}
	case map[string]any:
		delete(t, "id")
		for k := range t {
			t[k] = stripIDs(t[k])
		}
	}
	return v
}

// normalized is v as decoded JSON, without block ids.
func normalized(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	var out any
	require.NoError(t, json.Unmarshal(raw, &out))
	return stripIDs(out)
}

// The expected blocks are what BlockNote's own Markdown parser returns, taken
// from apps/mcp's markdownToBlocknote.
func TestParseMatchesBlockNote(t *testing.T) {
	raw, err := os.ReadFile("testdata/blocknote.json")
	require.NoError(t, err)
	var cases map[string]struct {
		Markdown string `json:"markdown"`
		Blocks   []any  `json:"blocks"`
	}
	require.NoError(t, json.Unmarshal(raw, &cases))
	require.NotEmpty(t, cases)
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, normalized(t, c.Blocks), normalized(t, Parse(c.Markdown)))
		})
	}
}

func TestParseKeepsImagesInsideText(t *testing.T) {
	blocks := Parse("text ![i](https://example.com/b.png) more")
	require.Len(t, blocks, 2)
	assert.Equal(t, "paragraph", blocks[0].(map[string]any)["type"])
	assert.Equal(t, "https://example.com/b.png", blocks[1].(map[string]any)["props"].(map[string]any)["url"])
}

func TestParseLineBreaks(t *testing.T) {
	blocks := Parse("line one\nline two  \nline three")
	require.Len(t, blocks, 1)
	assert.Equal(t, "line one line two\nline three", plain(blocks[0].(map[string]any)["content"].([]any)))
}

func TestParseEmpty(t *testing.T) {
	assert.Empty(t, Parse(""))
	assert.Empty(t, Parse(" \n\n "))
}

// What is written must read back as the same Markdown.
func TestRoundTrip(t *testing.T) {
	const md = "# Title\n\nSome **bold** text with `code`.\n\n* one\n* two\n\n1. first\n\n```go\nx := 1\n```\n"
	again := blocknote2md.ConvertBlocks(Parse(md))
	assert.Equal(t, blocknote2md.ConvertBlocks(Parse(md)), blocknote2md.ConvertBlocks(Parse(again)))
}

func TestLinkMentions(t *testing.T) {
	members := []Member{
		{ID: "m1", UserID: "u1", Type: "human", Username: "alice", FullName: "Alice A"},
		{ID: "m2", AgentID: "11111111-1111-1111-1111-111111111111", Type: "agent", Username: "bot", FullName: "Build Bot"},
	}
	blocks := Parse("Ask @alice. Then @Build Bot (id: 11111111-1111-1111-1111-111111111111) runs; mail a@alice, `@alice`, @nobody.")
	LinkMentions(blocks, members)

	var mentions []string
	for _, it := range blocks[0].(map[string]any)["content"].([]any) {
		if m := it.(map[string]any); m["type"] == "teamMention" {
			mentions = append(mentions, m["props"].(map[string]any)["id"].(string))
		}
	}
	assert.Equal(t, []string{"u1", "11111111-1111-1111-1111-111111111111"}, mentions)
}
