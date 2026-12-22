package adf

import (
	"encoding/json"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// inline is one BlockNote inline content item: styled text, a link holding
// styled text, or a custom item (a mention or a reference) with props.
type inline struct {
	Type    string
	Text    string
	Styles  map[string]any
	Href    string
	Content []inline
	Props   map[string]any
}

// MarshalJSON writes only the keys the item's type has.
func (i inline) MarshalJSON() ([]byte, error) {
	switch i.Type {
	case "text":
		styles := i.Styles
		if styles == nil {
			styles = map[string]any{}
		}
		return json.Marshal(map[string]any{"type": i.Type, "text": i.Text, "styles": styles})
	case "link":
		return json.Marshal(map[string]any{"type": i.Type, "href": i.Href, "content": i.Content})
	default:
		return json.Marshal(map[string]any{"type": i.Type, "props": i.Props})
	}
}

func plain(text string) inline { return inline{Type: "text", Text: text} }

// isInline reports whether an ADF node type is inline content.
func isInline(nodeType string) bool {
	switch nodeType {
	case "text", "hardBreak", "mention", "emoji", "date", "status", "placeholder",
		"inlineCard", "inlineExtension", "mediaInline":
		return true
	}
	return false
}

// inlines converts the inline content of a block.
func (c *converter) inlines(nodes []node) []inline {
	var out []inline
	for _, n := range nodes {
		out = joinInline(out, c.inline(n))
	}
	return out
}

// joinInline appends items to out, merging text runs with the same styles and
// links with the same target, which ADF splits wherever any mark changes. A
// line break joins the run before it, as it does when the editor saves.
func joinInline(out, items []inline) []inline {
	for _, item := range items {
		if item.Type == "text" && item.Text == "" {
			continue
		}
		if len(out) > 0 {
			last := &out[len(out)-1]
			switch {
			case item.Text == "\n" && last.Type == "link":
				// Where the editor puts a line break that follows a link.
				last.Content = joinInline(last.Content, []inline{item})
				continue
			case item.Type == "text" && last.Type == "text" &&
				(item.Text == "\n" || maps.Equal(item.Styles, last.Styles)):
				last.Text += item.Text
				continue
			case item.Type == "link" && last.Type == "link" && item.Href == last.Href:
				last.Content = joinInline(last.Content, item.Content)
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

func (c *converter) inline(n node) []inline {
	switch n.Type {
	case "text":
		return c.text(n)
	case "hardBreak":
		return []inline{plain("\n")}
	case "mention":
		return []inline{c.mention(n)}
	case "emoji":
		return []inline{plain(firstNonEmpty(str(n.Attrs, "text"), str(n.Attrs, "shortName")))}
	case "date":
		return []inline{plain(dateText(n.Attrs["timestamp"]))}
	case "status":
		return []inline{status(n)}
	case "placeholder":
		// Instructions a template shows only while editing.
		return nil
	case "inlineCard":
		return c.card(n)
	case "mediaInline":
		return c.mediaInline(n)
	case "inlineExtension":
		if text := str(n.Attrs, "text"); text != "" {
			c.report(IssueSimplified, n.Type, macroName(n))
			return []inline{plain(text)}
		}
		return c.placeholder(n.Type, macroName(n))
	default:
		// A block where only inline content fits, or a node type newer than
		// this package: keep whatever text it holds.
		if len(n.Content) > 0 {
			c.report(IssueSimplified, n.Type, "")
			return c.inlines(n.Content)
		}
		return c.placeholder(n.Type, n.Type)
	}
}

// text converts a text node and its marks.
func (c *converter) text(n node) []inline {
	styles := map[string]any{}
	href := ""
	for _, m := range n.Marks {
		switch m.Type {
		case "strong":
			styles["bold"] = true
		case "em":
			styles["italic"] = true
		case "underline":
			styles["underline"] = true
		case "strike":
			styles["strike"] = true
		case "code":
			styles["code"] = true
		case "textColor":
			if color := nearestColor(str(m.Attrs, "color")); color != "" {
				styles["textColor"] = color
			}
		case "backgroundColor":
			if color := nearestColor(str(m.Attrs, "color")); color != "" {
				styles["backgroundColor"] = color
			}
		case "subsup":
			c.report(IssueSimplified, m.Type, str(m.Attrs, "type"))
		case "link":
			target := str(m.Attrs, "href")
			var ok bool
			if href, ok = c.href(target); !ok {
				c.report(IssueUnsupported, m.Type, target)
			}
		}
	}
	// The editor's code style excludes every other one.
	if styles["code"] == true {
		styles = map[string]any{"code": true}
	}
	text := inline{Type: "text", Text: n.Text, Styles: styles}
	if href == "" || n.Text == "" {
		return []inline{text}
	}
	if ref, ok := c.reference(href); ok {
		if n.Text == href {
			return []inline{referenceInline(ref)}
		}
		if ref.URL != "" {
			href = ref.URL
		}
	}
	return []inline{{Type: "link", Href: href, Content: []inline{text}}}
}

// href returns the absolute form of a link target, or false for one that
// should not be stored as a link: a relative target with nothing to resolve it
// against, or a scheme such as javascript: that runs code when followed.
func (c *converter) href(target string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(target))
	if err != nil || target == "" {
		return "", false
	}
	if c.base != nil {
		u = c.base.ResolveReference(u)
	}
	switch u.Scheme {
	case "http", "https":
		return u.String(), u.Host != ""
	case "mailto", "tel":
		return u.String(), true
	}
	return "", false
}

func (c *converter) reference(href string) (Reference, bool) {
	if c.opts.Link == nil {
		return Reference{}, false
	}
	return c.opts.Link(href)
}

func referenceInline(ref Reference) inline {
	typ := "taskReference"
	if ref.Kind == ReferenceDoc {
		typ = "docReference"
	}
	return inline{Type: typ, Props: map[string]any{"id": ref.ID, "title": ref.Title}}
}

// card converts a smart link, which shows a live title ADF does not contain:
// it becomes a reference to the imported task or document, else a link whose
// text is the address.
func (c *converter) card(n node) []inline {
	target, name := str(n.Attrs, "url"), ""
	if data, ok := n.Attrs["data"].(map[string]any); ok { // JSON-LD form
		target, name = firstNonEmpty(target, str(data, "url")), str(data, "name")
	}
	href, ok := c.href(target)
	if !ok {
		// Also a card that shows the result of a search, which has no url.
		return c.placeholder(n.Type, firstNonEmpty(name, target, "smart link"))
	}
	if ref, ok := c.reference(href); ok {
		return []inline{referenceInline(ref)}
	}
	return []inline{{Type: "link", Href: href, Content: []inline{plain(firstNonEmpty(name, href))}}}
}

func (c *converter) mention(n node) inline {
	id := str(n.Attrs, "id")
	if c.opts.Mention != nil {
		if m, ok := c.opts.Mention(id); ok {
			return inline{Type: "teamMention", Props: map[string]any{"id": m.ID, "name": m.Name}}
		}
	}
	name := strings.TrimPrefix(str(n.Attrs, "text"), "@")
	c.report(IssueUnresolved, n.Type, firstNonEmpty(name, id))
	return plain("@" + firstNonEmpty(name, "unknown user"))
}

func (c *converter) mediaInline(n node) []inline {
	name := str(n.Attrs, "alt")
	file, ok := c.file(n)
	if !ok {
		c.report(IssueUnresolved, n.Type, name)
		return c.missing(firstNonEmpty(name, "attachment"))
	}
	name = firstNonEmpty(file.Name, name, file.URL)
	if !webURL(file.URL) {
		// A stored file's own address, such as attachment://, opens from a
		// file block, not from a link: keep the name, and the file stays
		// with what it is attached to.
		c.report(IssueSimplified, n.Type, name)
		return []inline{plain(name)}
	}
	return []inline{{Type: "link", Href: file.URL, Content: []inline{plain(name)}}}
}

// dateText formats a date node's timestamp, milliseconds since the epoch at
// midnight UTC, as an ISO date.
func dateText(timestamp any) string {
	var ms int64
	switch v := timestamp.(type) {
	case string:
		parsed, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return v
		}
		ms = parsed
	case float64:
		ms = int64(v)
	default:
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.DateOnly)
}

// status converts a status lozenge to text on a background of its color.
func status(n node) inline {
	color := str(n.Attrs, "color")
	switch color {
	case "purple", "blue", "red", "yellow", "green":
	default: // neutral, or one newer than this package
		color = "gray"
	}
	return inline{
		Type:   "text",
		Text:   str(n.Attrs, "text"),
		Styles: map[string]any{"bold": true, "backgroundColor": color},
	}
}

// inlineText returns the text of inline content without its styles.
func inlineText(items []inline) string {
	var b strings.Builder
	for _, item := range items {
		switch item.Type {
		case "text":
			b.WriteString(item.Text)
		case "link":
			b.WriteString(inlineText(item.Content))
		default:
			b.WriteString(firstNonEmpty(str(item.Props, "name"), str(item.Props, "title")))
		}
	}
	return b.String()
}

// webURL reports whether a link to the address opens in a browser.
func webURL(raw string) bool {
	lower := strings.ToLower(raw)
	return strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(raw, "/")
}
