// Package blocknote turns Markdown into the BlockNote blocks Paca stores. The
// other direction is github.com/Paca-AI/go-blocknote2md.
//
// The output follows BlockNote's own Markdown parser, which the MCP server
// uses, so text written from either looks the same in the web editor.
package blocknote

import (
	"crypto/rand"
	"fmt"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Parse converts Markdown to blocks, as decoded JSON values.
func Parse(markdown string) []any {
	source := []byte(strings.TrimPrefix(strings.ReplaceAll(markdown, "\r\n", "\n"), "\uFEFF"))
	md := goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.TaskList, extension.Linkify))
	doc := md.Parser().Parse(text.NewReader(source))
	c := converter{source: source}
	return c.blocks(doc)
}

type converter struct{ source []byte }

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func textProps(extra ...any) map[string]any {
	p := map[string]any{"backgroundColor": "default", "textColor": "default", "textAlignment": "left"}
	for i := 0; i+1 < len(extra); i += 2 {
		p[extra[i].(string)] = extra[i+1]
	}
	return p
}

func block(kind string, props map[string]any, content any, children []any) map[string]any {
	if children == nil {
		children = []any{}
	}
	b := map[string]any{"id": newID(), "type": kind, "props": props, "children": children}
	if content != nil {
		b["content"] = content
	}
	return b
}

// blocks converts the block-level children of parent.
func (c converter) blocks(parent ast.Node) []any {
	out := []any{}
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		out = append(out, c.block(n)...)
	}
	return out
}

func (c converter) block(n ast.Node) []any {
	switch t := n.(type) {
	case *ast.Paragraph, *ast.TextBlock:
		content, images := c.inline(n)
		var out []any
		if len(content) > 0 {
			out = append(out, block("paragraph", textProps(), content, nil))
		}
		return append(out, images...)
	case *ast.Heading:
		content, images := c.inline(n)
		h := block("heading", textProps("level", t.Level, "isToggleable", false), content, nil)
		return append([]any{h}, images...)
	case *ast.List:
		return c.list(t)
	case *ast.Blockquote:
		return []any{c.quote(t)}
	case *ast.FencedCodeBlock:
		return []any{c.code(string(t.Language(c.source)), t)}
	case *ast.CodeBlock:
		return []any{c.code("", t)}
	case *ast.ThematicBreak:
		return []any{block("divider", map[string]any{}, nil, nil)}
	case *ast.HTMLBlock:
		// HTML is kept as the text it is.
		raw := c.lines(t)
		if t.HasClosure() {
			raw += "\n" + strings.TrimRight(string(t.ClosureLine.Value(c.source)), "\n")
		}
		return []any{block("paragraph", textProps(), []any{run(strings.TrimSpace(raw), nil)}, nil)}
	case *east.Table:
		return []any{c.table(t)}
	}
	return c.blocks(n)
}

func (c converter) lines(n ast.Node) string {
	var b strings.Builder
	lines := n.Lines()
	for i := range lines.Len() {
		seg := lines.At(i)
		b.Write(seg.Value(c.source))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (c converter) code(language string, n ast.Node) map[string]any {
	if language == "" {
		language = "text"
	}
	content := []any{}
	if body := c.lines(n); body != "" {
		content = append(content, run(body, nil))
	}
	return block("codeBlock", map[string]any{"language": language}, content, nil)
}

func (c converter) list(list *ast.List) []any {
	var out []any
	for item := list.FirstChild(); item != nil; item = item.NextSibling() {
		content := []any{}
		var images, children []any
		kind := "bulletListItem"
		if list.IsOrdered() {
			kind = "numberedListItem"
		}
		props := textProps()
		if list.IsOrdered() && item == list.FirstChild() && list.Start != 1 {
			props["start"] = list.Start
		}
		rest := item.FirstChild()
		switch rest.(type) {
		case *ast.Paragraph, *ast.TextBlock:
			if box, ok := rest.FirstChild().(*east.TaskCheckBox); ok {
				kind = "checkListItem"
				props["checked"] = box.IsChecked
			}
			content, images = c.inline(rest)
			rest = rest.NextSibling()
		}
		children = append(children, images...)
		for ; rest != nil; rest = rest.NextSibling() {
			children = append(children, c.block(rest)...)
		}
		out = append(out, block(kind, props, content, children))
	}
	return out
}

// quote keeps the paragraphs as the quote's text and nests anything else.
func (c converter) quote(q *ast.Blockquote) map[string]any {
	content := []any{}
	var children []any
	for n := q.FirstChild(); n != nil; n = n.NextSibling() {
		switch n.(type) {
		case *ast.Paragraph, *ast.TextBlock:
			if len(children) == 0 {
				runs, images := c.inline(n)
				if len(content) > 0 && len(runs) > 0 {
					content = append(content, run("\n", nil))
				}
				content = merge(append(content, runs...))
				children = append(children, images...)
				continue
			}
		}
		children = append(children, c.block(n)...)
	}
	return block("quote", map[string]any{"backgroundColor": "default", "textColor": "default"}, content, children)
}

func (c converter) table(t *east.Table) map[string]any {
	var rows []any
	columns := 0
	for row := t.FirstChild(); row != nil; row = row.NextSibling() {
		var cells []any
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			content, _ := c.inline(cell)
			cells = append(cells, map[string]any{
				"type": "tableCell", "content": content,
				"props": textProps("colspan", 1, "rowspan", 1),
			})
		}
		columns = max(columns, len(cells))
		rows = append(rows, map[string]any{"cells": cells})
	}
	content := map[string]any{
		"type": "tableContent", "columnWidths": make([]any, columns), "headerRows": 1, "rows": rows,
	}
	return block("table", map[string]any{"textColor": "default"}, content, nil)
}

func run(s string, styles map[string]any) map[string]any {
	copied := map[string]any{}
	for k, v := range styles {
		copied[k] = v
	}
	return map[string]any{"type": "text", "text": s, "styles": copied}
}

func with(styles map[string]any, name string) map[string]any {
	out := map[string]any{name: true}
	for k, v := range styles {
		out[k] = v
	}
	return out
}

// inline converts a block's text. Images cannot sit inside text in BlockNote,
// so they are returned as blocks of their own.
func (c converter) inline(n ast.Node) (content, images []any) {
	content = []any{}
	c.walk(n, map[string]any{}, &content, &images)
	return trim(merge(content)), images
}

func (c converter) walk(parent ast.Node, styles map[string]any, out, images *[]any) {
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		switch t := n.(type) {
		case *ast.Text:
			s := string(t.Value(c.source))
			if !t.IsRaw() {
				s = unescape(s)
			}
			switch {
			case t.HardLineBreak():
				s = strings.TrimRight(s, " ") + "\n"
			case t.SoftLineBreak():
				s += " "
			}
			*out = append(*out, run(s, styles))
		case *ast.String:
			*out = append(*out, run(string(t.Value), styles))
		case *ast.CodeSpan:
			var b strings.Builder
			for child := t.FirstChild(); child != nil; child = child.NextSibling() {
				if seg, ok := child.(*ast.Text); ok {
					b.Write(seg.Value(c.source))
				}
			}
			*out = append(*out, run(strings.ReplaceAll(b.String(), "\n", " "), with(styles, "code")))
		case *ast.Emphasis:
			name := "italic"
			if t.Level == 2 {
				name = "bold"
			}
			c.walk(t, with(styles, name), out, images)
		case *east.Strikethrough:
			c.walk(t, with(styles, "strike"), out, images)
		case *ast.Link:
			inner := []any{}
			c.walk(t, styles, &inner, images)
			*out = append(*out, link(unescape(string(t.Destination)), merge(inner)))
		case *ast.AutoLink:
			label := string(t.Label(c.source))
			href := string(t.URL(c.source))
			if t.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(href, "mailto:") {
				href = "mailto:" + href
			}
			*out = append(*out, link(href, []any{run(label, styles)}))
		case *ast.Image:
			alt := []any{}
			c.walk(t, map[string]any{}, &alt, images)
			*images = append(*images, block("image", map[string]any{
				"textAlignment": "left", "backgroundColor": "default", "name": plain(alt),
				"url": unescape(string(t.Destination)), "caption": "", "showPreview": true,
			}, nil, nil))
		case *ast.RawHTML:
			var b strings.Builder
			for i := range t.Segments.Len() {
				seg := t.Segments.At(i)
				b.Write(seg.Value(c.source))
			}
			*out = append(*out, run(b.String(), styles))
		case *east.TaskCheckBox:
		default:
			c.walk(n, styles, out, images)
		}
	}
}

func link(href string, content []any) map[string]any {
	return map[string]any{"type": "link", "href": href, "content": content}
}

func unescape(s string) string {
	b := util.UnescapePunctuations([]byte(s))
	b = util.ResolveNumericReferences(b)
	return string(util.ResolveEntityNames(b))
}

func plain(runs []any) string {
	var b strings.Builder
	for _, r := range runs {
		m, _ := r.(map[string]any)
		s, _ := m["text"].(string)
		b.WriteString(s)
	}
	return b.String()
}

// merge joins neighbouring runs of the same style.
func merge(runs []any) []any {
	out := []any{}
	for _, r := range runs {
		cur, _ := r.(map[string]any)
		if cur["type"] == "text" && cur["text"] == "" {
			continue
		}
		if len(out) > 0 {
			prev, _ := out[len(out)-1].(map[string]any)
			if prev["type"] == "text" && cur["type"] == "text" && sameStyles(prev["styles"], cur["styles"]) {
				prev["text"] = prev["text"].(string) + cur["text"].(string)
				continue
			}
		}
		out = append(out, cur)
	}
	return out
}

func sameStyles(a, b any) bool {
	x, _ := a.(map[string]any)
	y, _ := b.(map[string]any)
	if len(x) != len(y) {
		return false
	}
	for k := range x {
		if _, ok := y[k]; !ok {
			return false
		}
	}
	return true
}

// trim drops the blank space at both ends of a block's text.
func trim(runs []any) []any {
	edge := func(i int, cut func(string) string) bool {
		m, _ := runs[i].(map[string]any)
		if m["type"] != "text" {
			return false
		}
		if styles, _ := m["styles"].(map[string]any); styles["code"] == true {
			return false
		}
		s := cut(m["text"].(string))
		m["text"] = s
		return s == ""
	}
	for len(runs) > 0 && edge(0, func(s string) string { return strings.TrimLeft(s, " \t\n") }) {
		runs = runs[1:]
	}
	for len(runs) > 0 && edge(len(runs)-1, func(s string) string { return strings.TrimRight(s, " \t\n") }) {
		runs = runs[:len(runs)-1]
	}
	return runs
}
