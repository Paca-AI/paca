package adf

import (
	"mime"
	"path"
	"strings"
)

// blocks converts a run of sibling block nodes.
func (c *converter) blocks(nodes []node) []block {
	var out []block
	for i := 0; i < len(nodes); i++ {
		// Inline nodes do not belong here, but text must not be lost if a
		// document has them: wrap each run in a paragraph.
		if j := i; isInline(nodes[i].Type) {
			for j < len(nodes) && isInline(nodes[j].Type) {
				j++
			}
			out = append(out, textBlock("paragraph", c.inlines(nodes[i:j])))
			i = j - 1
			continue
		}
		out = append(out, c.block(nodes[i])...)
	}
	return out
}

// block converts one block node, which may become several blocks or none.
func (c *converter) block(n node) []block {
	switch n.Type {
	case "paragraph":
		return []block{c.aligned(n, textBlock("paragraph", c.inlines(n.Content)))}
	case "heading":
		b := textBlock("heading", c.inlines(n.Content))
		b.setProp("level", min(max(num(n.Attrs, "level", 1), 1), 6))
		return []block{c.aligned(n, b)}
	case "bulletList":
		return c.list(n, "bulletListItem")
	case "orderedList":
		return c.list(n, "numberedListItem")
	case "taskList":
		return c.taskList(n)
	case "decisionList":
		return c.decisionList(n)
	case "codeBlock":
		return []block{codeBlock(n)}
	case "blockquote":
		return c.quote(n, "", "")
	case "panel":
		return c.panel(n)
	case "expand", "nestedExpand":
		var title []inline
		if t := str(n.Attrs, "title"); t != "" {
			title = []inline{plain(t)}
		}
		b := textBlock("toggleListItem", title)
		b.Children = c.blocks(n.Content)
		return []block{b}
	case "rule":
		return []block{{Type: "divider"}}
	case "table":
		return c.table(n)
	case "mediaSingle":
		return c.mediaSingle(n)
	case "mediaGroup":
		return c.blocks(n.Content)
	case "media":
		return []block{c.media(n)}
	case "blockCard", "embedCard":
		return []block{textBlock("paragraph", c.card(n))}
	case "layoutSection":
		// Paca has no columns: they follow one another, left to right.
		c.report(IssueSimplified, n.Type, "")
		var out []block
		for _, column := range n.Content {
			out = append(out, c.blocks(column.Content)...)
		}
		return out
	case "extension":
		return c.macro(n)
	case "bodiedExtension":
		c.report(IssueSimplified, n.Type, macroName(n))
		return c.blocks(n.Content)
	case "bodiedSyncBlock":
		c.report(IssueSimplified, n.Type, "")
		return c.blocks(n.Content)
	default:
		// Node types newer than this package, and syncBlock, whose content
		// lives in another document.
		if len(n.Content) > 0 {
			c.report(IssueSimplified, n.Type, "")
			return c.blocks(n.Content)
		}
		return []block{textBlock("paragraph", c.placeholder(n.Type, n.Type))}
	}
}

// aligned copies a text alignment mark onto b.
func (c *converter) aligned(n node, b block) block {
	for _, m := range n.Marks {
		if m.Type != "alignment" {
			continue
		}
		switch str(m.Attrs, "align") {
		case "center":
			b.setProp("textAlignment", "center")
		case "end":
			b.setProp("textAlignment", "right")
		}
	}
	return b
}

func (c *converter) list(n node, itemType string) []block {
	out := make([]block, 0, len(n.Content))
	for _, item := range n.Content {
		out = append(out, c.item(itemType, item.Content))
	}
	if order := num(n.Attrs, "order", 1); itemType == "numberedListItem" && order != 1 && len(out) > 0 {
		out[0].setProp("start", order)
	}
	return out
}

// item builds a list item. A BlockNote item has one line of text, so the first
// paragraph becomes that line and everything after it is nested under it.
func (c *converter) item(itemType string, content []node) block {
	var line []inline
	if len(content) > 0 && content[0].Type == "paragraph" {
		line = c.inlines(content[0].Content)
		content = content[1:]
	}
	b := textBlock(itemType, line)
	b.Children = c.blocks(content)
	return b
}

func (c *converter) taskList(n node) []block {
	var out []block
	for _, item := range n.Content {
		if item.Type == "taskList" {
			// A nested list is a sibling of the item it belongs under.
			nested := c.taskList(item)
			if len(out) == 0 {
				out = nested
			} else {
				last := &out[len(out)-1]
				last.Children = append(last.Children, nested...)
			}
			continue
		}
		var b block
		if item.Type == "blockTaskItem" {
			b = c.item("checkListItem", item.Content)
		} else {
			b = textBlock("checkListItem", c.inlines(item.Content))
		}
		b.setProp("checked", str(item.Attrs, "state") == "DONE")
		out = append(out, b)
	}
	return out
}

func (c *converter) decisionList(n node) []block {
	c.report(IssueSimplified, n.Type, "")
	out := make([]block, 0, len(n.Content))
	for _, item := range n.Content {
		label := inline{Type: "text", Text: "Decision: ", Styles: map[string]any{"bold": true}}
		out = append(out, textBlock("bulletListItem", joinInline([]inline{label}, c.inlines(item.Content))))
	}
	return out
}

func codeBlock(n node) block {
	var code strings.Builder
	for _, t := range n.Content {
		code.WriteString(t.Text)
	}
	var content []inline
	if code.Len() > 0 {
		content = []inline{plain(code.String())}
	}
	b := textBlock("codeBlock", content)
	if lang := str(n.Attrs, "language"); lang != "" {
		b.setProp("language", strings.ToLower(lang))
	}
	return b
}

// quote converts a node holding several blocks into quote blocks, each of
// which has a single line of text: every paragraph starts a new quote and any
// other block is nested under the one before it. label is the text of the
// quote that has to be added when the node does not start with a paragraph.
func (c *converter) quote(n node, color, label string) []block {
	var out []block
	add := func(content []inline) {
		q := textBlock("quote", content)
		if color != "" {
			q.setProp("backgroundColor", color)
		}
		out = append(out, q)
	}
	for _, child := range n.Content {
		if child.Type == "paragraph" {
			add(c.inlines(child.Content))
			continue
		}
		if len(out) == 0 {
			var content []inline
			if label != "" {
				content = []inline{plain(label)}
			}
			add(content)
		}
		last := &out[len(out)-1]
		last.Children = append(last.Children, c.block(child)...)
	}
	return out
}

// panelStyle is how each panel type shows as a quote.
var panelStyle = map[string]struct{ color, icon string }{
	"info":    {"blue", "ℹ️"},
	"note":    {"purple", "📝"},
	"tip":     {"green", "💡"},
	"success": {"green", "✅"},
	"warning": {"yellow", "⚠️"},
	"error":   {"red", "❌"},
}

func (c *converter) panel(n node) []block {
	style, ok := panelStyle[str(n.Attrs, "panelType")]
	if !ok { // custom
		style.color = nearestColor(str(n.Attrs, "panelColor"))
		style.icon = str(n.Attrs, "panelIconText")
	}
	if style.color == "" {
		style.color = "gray"
	}
	return c.quote(n, style.color, style.icon)
}

func (c *converter) mediaSingle(n node) []block {
	var out []block
	for _, child := range n.Content {
		if child.Type != "caption" {
			out = append(out, c.block(child)...)
			continue
		}
		caption := c.inlines(child.Content)
		if len(out) > 0 && isFileBlock(out[len(out)-1].Type) {
			out[len(out)-1].setProp("caption", inlineText(caption))
		} else if len(caption) > 0 {
			out = append(out, textBlock("paragraph", caption))
		}
	}
	for i := range out {
		if t := out[i].Type; t != "image" && t != "video" {
			continue
		}
		switch str(n.Attrs, "layout") {
		case "center":
			out[i].setProp("textAlignment", "center")
		case "align-end", "wrap-right":
			out[i].setProp("textAlignment", "right")
		}
		if w := num(n.Attrs, "width", 0); w > 0 && str(n.Attrs, "widthType") == "pixel" {
			out[i].setProp("previewWidth", w)
		}
	}
	for _, m := range n.Marks {
		if m.Type == "link" {
			c.report(IssueSimplified, "media", "link on an image")
		}
	}
	return out
}

func isFileBlock(blockType string) bool {
	switch blockType {
	case "image", "video", "audio", "file":
		return true
	}
	return false
}

// media converts an attachment or an external image.
func (c *converter) media(n node) block {
	name := str(n.Attrs, "alt")
	if str(n.Attrs, "type") == "external" {
		href, ok := c.href(str(n.Attrs, "url"))
		if !ok {
			return textBlock("paragraph", c.placeholder(n.Type, firstNonEmpty(name, "image")))
		}
		b := block{Type: "image"}
		b.setProp("url", href)
		b.setProp("name", name)
		return b
	}
	file, ok := c.file(n)
	if !ok {
		c.report(IssueUnresolved, n.Type, name)
		return textBlock("paragraph", c.missing(firstNonEmpty(name, "attachment")))
	}
	b := block{Type: fileBlockType(file)}
	b.setProp("url", file.URL)
	b.setProp("name", firstNonEmpty(file.Name, name))
	return b
}

func (c *converter) file(n node) (File, bool) {
	if c.opts.Media == nil {
		return File{}, false
	}
	return c.opts.Media(MediaRef{
		ID:         str(n.Attrs, "id"),
		Collection: str(n.Attrs, "collection"),
		Name:       str(n.Attrs, "alt"),
	})
}

func fileBlockType(f File) string {
	contentType := f.ContentType
	if contentType == "" {
		contentType = mime.TypeByExtension(strings.ToLower(path.Ext(f.Name)))
	}
	switch major, _, _ := strings.Cut(contentType, "/"); major {
	case "image", "video", "audio":
		return major
	}
	return "file"
}

// macro converts an app or macro node without a body.
func (c *converter) macro(n node) []block {
	if str(n.Attrs, "extensionKey") == "toc" {
		// Generated from the headings, which are all there: a placeholder
		// would only be noise at the top of most pages.
		c.report(IssueUnsupported, n.Type, macroName(n))
		return nil
	}
	return []block{textBlock("paragraph", c.placeholder(n.Type, macroName(n)))}
}

// macroName is the name a reader knows a macro by, else its key.
func macroName(n node) string {
	params, _ := n.Attrs["parameters"].(map[string]any)
	meta, _ := params["macroMetadata"].(map[string]any)
	return firstNonEmpty(str(meta, "title"), str(n.Attrs, "text"), str(n.Attrs, "extensionKey"), n.Type)
}

// placeholder reports content that cannot be carried over and returns the text
// that marks its place.
func (c *converter) placeholder(nodeType, name string) []inline {
	c.report(IssueUnsupported, nodeType, name)
	return c.missing(name)
}

// missing is the text left where something could not be imported. It links to
// the original when its address is known.
func (c *converter) missing(name string) []inline {
	text := plain("[Not imported: " + name + "]")
	if c.base == nil {
		return []inline{text}
	}
	return []inline{{Type: "link", Href: c.base.String(), Content: []inline{text}}}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
