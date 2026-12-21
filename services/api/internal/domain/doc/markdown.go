package docdom

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Paca-AI/go-blocknote2md"
)

// maxFileNameBytes bounds one file name segment (file systems cap names near 255).
const maxFileNameBytes = 100

var unsafeFileNameChars = regexp.MustCompile(`[\x00-\x1f\x7f/\\:*?"<>|]+`)

// SafeFileSegment turns a title into one safe file name segment: no separators
// or control characters, never "." / "..", never empty, bounded in length. It
// keeps a hostile title from escaping a directory when a file is extracted.
func SafeFileSegment(name string) string {
	s := strings.TrimSpace(unsafeFileNameChars.ReplaceAllString(name, " "))
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, ". ")
	if len(s) > maxFileNameBytes {
		s = s[:maxFileNameBytes]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		// The cut can land just after a dot, so trim dots again as well.
		s = strings.Trim(s, ". ")
	}
	if s == "" {
		return "untitled"
	}
	return s
}

// MarkdownFileName is the name a document downloads as: its title and ".md".
func MarkdownFileName(title string) string { return SafeFileSegment(title) + ".md" }

// bodyMarkdown converts a document body with BlockNote's own Markdown algorithm
// (github.com/Paca-AI/go-blocknote2md). A body that isn't a block array renders
// as empty, so one odd document never fails an export.
func bodyMarkdown(content []byte, origin string) string {
	var blocks []any
	if err := json.Unmarshal(content, &blocks); err != nil {
		return ""
	}
	escapeTablePipes(blocks)
	return blocknote2md.ConvertBlocks(blocks, blocknote2md.WithOrigin(origin))
}

// escapeTablePipes escapes "|" in the cells of every table, in place. BlockNote's
// algorithm leaves it bare outside code, which ends the cell early: the file
// gets an extra column, and importing it back drops text. The MCP server
// escapes them too (escapeTablePipes in converters.ts).
func escapeTablePipes(blocks []any) {
	for _, b := range blocks {
		block, _ := b.(map[string]any)
		children, _ := block["children"].([]any)
		escapeTablePipes(children)
		if block["type"] != "table" {
			continue
		}
		table, _ := block["content"].(map[string]any)
		rows, _ := table["rows"].([]any)
		for _, r := range rows {
			row, _ := r.(map[string]any)
			cells, _ := row["cells"].([]any)
			escapeInlinePipes(cells)
		}
	}
}

// pipe matches a "|" with the backslashes before it. They are doubled, or the
// last one would escape the added backslash instead of the pipe.
var pipe = regexp.MustCompile(`(\\*)\|`)

// escapeInlinePipes escapes "|" in a cell's inline content: text, link text, and
// the name or title a mention shows. Code is skipped; the converter escapes it.
func escapeInlinePipes(v any) any {
	switch v := v.(type) {
	case string:
		return pipe.ReplaceAllString(v, `$1$1\|`)
	case []any:
		for i := range v {
			v[i] = escapeInlinePipes(v[i])
		}
	case map[string]any:
		styles, _ := v["styles"].(map[string]any)
		switch styles["code"] {
		case nil, false, "", 0.0:
		default: // the converter takes any other value as code
			return v
		}
		for _, key := range []string{"text", "content"} {
			if inner, ok := v[key]; ok {
				v[key] = escapeInlinePipes(inner)
			}
		}
		props, _ := v["props"].(map[string]any)
		for _, key := range []string{"name", "title"} {
			if shown, ok := props[key]; ok {
				props[key] = escapeInlinePipes(shown)
			}
		}
	}
	return v
}

// RenderMarkdown renders a document as the Markdown file it downloads as: its
// title as the level-1 heading the file starts with, then its body. Importing
// such a file takes that heading back as the title. origin is the app's public
// URL, which relative links in the body resolve against.
func RenderMarkdown(title string, content []byte, origin string) string {
	heading, _ := json.Marshal([]any{map[string]any{
		"type":    "heading",
		"props":   map[string]any{"level": 1},
		"content": []any{map[string]any{"type": "text", "text": title, "styles": map[string]any{}}},
	}})
	out := bodyMarkdown(heading, origin)
	if md := bodyMarkdown(content, origin); md != "" {
		out += "\n" + md
	}
	return out
}
