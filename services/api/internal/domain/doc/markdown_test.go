package docdom

import (
	"strings"
	"testing"
)

// A "|" in a table cell must be written as "\|": GFM ends the cell at a bare
// one, so the downloaded file has an extra column and importing it drops text.
func TestRenderMarkdown_EscapesPipesInTableCells(t *testing.T) {
	cell := func(inline string) string {
		return `[{"type":"table","content":{"type":"tableContent","rows":[{"cells":[{"type":"tableCell","content":[` + inline + `]},{"type":"tableCell","content":[{"type":"text","text":"next","styles":{}}]}]}]}}]`
	}
	for name, tc := range map[string]struct{ content, want string }{
		"text": {
			cell(`{"type":"text","text":"a|b","styles":{"bold":true}}`),
			`| **a\|b** | next |`,
		},
		"code keeps its single escape": {
			cell(`{"type":"text","text":"a|b","styles":{"code":true}}`),
			"| `a\\|b` | next |",
		},
		"code marked with a value other than true": {
			cell(`{"type":"text","text":"a|b","styles":{"code":"true"}}`),
			"| `a\\|b` | next |",
		},
		"code style switched off": {
			cell(`{"type":"text","text":"a|b","styles":{"code":false}}`),
			`| a\|b | next |`,
		},
		"link text": {
			cell(`{"type":"link","href":"https://example.com","content":[{"type":"text","text":"a|b","styles":{}}]}`),
			`| [a\|b](https://example.com) | next |`,
		},
		"task reference title": {
			cell(`{"type":"taskReference","props":{"title":"Fix a|b"}}`),
			`Fix a\|b`,
		},
		"member name": {
			cell(`{"type":"teamMention","props":{"name":"Ana | QA"}}`),
			`Ana \| QA`,
		},
		"a backslash before the pipe": {
			cell(`{"type":"text","text":"a\\|b","styles":{}}`),
			`| a\\\|b | next |`,
		},
		"string cell in a nested table": {
			`[{"type":"paragraph","content":[],"children":[{"type":"table","content":{"type":"tableContent","rows":[{"cells":["a|b","next"]}]}}]}]`,
			`| a\|b | next |`,
		},
		"text outside a table is left alone": {
			`[{"type":"paragraph","content":[{"type":"text","text":"a|b","styles":{}}]}]`,
			"\na|b\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := RenderMarkdown("Doc", []byte(tc.content), ""); !strings.Contains(got, tc.want) {
				t.Errorf("RenderMarkdown() = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

// A body that isn't an array of blocks still renders as the title alone.
func TestRenderMarkdown_BodyThatIsNotBlocks(t *testing.T) {
	for _, content := range []string{"", "null", `{"text":"x"}`, "not json"} {
		if got := RenderMarkdown("Doc", []byte(content), ""); got != "# Doc\n" {
			t.Errorf("RenderMarkdown(%q) = %q, want only the title", content, got)
		}
	}
}
