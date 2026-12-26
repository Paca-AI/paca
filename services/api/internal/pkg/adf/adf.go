// Package adf converts Atlassian Document Format, the JSON that Jira and
// Confluence Cloud return for rich text, into the BlockNote blocks Paca stores
// task descriptions, comments and documents in.
//
// The two formats do not cover the same ground, so a conversion follows three
// rules. Text is never dropped without a trace: a node BlockNote has no block
// for keeps its content in a simpler form, and one with no content to keep
// leaves a visible placeholder that links to the original. Every such loss is
// listed in Result.Issues, for an import report. And only block types the web
// editor can render are written (see package blocknote).
//
// Purely cosmetic attributes (exact colors, page width, indentation, font
// size) are approximated or left out without an issue. So are inline-comment
// anchors, which carry no text of their own.
package adf

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
)

// ErrNotDocument is returned for input that is JSON but not an ADF document.
var ErrNotDocument = errors.New("adf: not an Atlassian document")

// Options supplies what the document refers to but does not contain. Every
// field is optional: whatever is not resolved is kept as text.
type Options struct {
	// SourceURL is the address of the issue or page the document comes from.
	// Placeholders link to it and relative links resolve against it. Anything
	// but an http or https address is ignored.
	SourceURL string
	// Mention finds the project member an Atlassian account was mapped to.
	Mention func(accountID string) (Member, bool)
	// Media finds the stored copy of an attachment.
	Media func(MediaRef) (File, bool)
	// Link finds the task or document that a link to Jira or Confluence
	// became. It is given an absolute URL.
	Link func(url string) (Reference, bool)
}

// Member is a person a mention resolves to.
type Member struct {
	// ID is what a teamMention carries: the user id of a person, the agent
	// id of an agent.
	ID   string
	Name string
}

// MediaRef identifies an attachment as the document names it. ID is the
// Atlassian media-services id, which is not the attachment id of the Jira API.
type MediaRef struct {
	ID         string
	Collection string
	Name       string // alternative text, usually the file name; may be empty
}

// File is an attachment as stored in Paca.
type File struct {
	URL         string
	Name        string
	ContentType string // decides between an image, video, audio and file block
}

// ReferenceKind says what a Reference points at.
type ReferenceKind string

// ReferenceKind values.
const (
	ReferenceTask ReferenceKind = "task"
	ReferenceDoc  ReferenceKind = "doc"
)

// Reference is the Paca entity a link resolves to.
type Reference struct {
	Kind  ReferenceKind
	ID    string
	Title string
	// URL replaces the target of a link that has its own text. When empty,
	// such a link keeps its original target.
	URL string
}

// IssueKind classifies what a conversion could not carry over.
type IssueKind string

// IssueKind values.
const (
	// IssueUnsupported: content was left out, with a placeholder in its place
	// where a reader would miss it.
	IssueUnsupported IssueKind = "unsupported"
	// IssueSimplified: the content is there but lost some of its form.
	IssueSimplified IssueKind = "simplified"
	// IssueUnresolved: a person, attachment or link was not found, and its
	// name was kept as text.
	IssueUnresolved IssueKind = "unresolved"
)

// Issue is one kind of loss, with how often it occurred in the document.
type Issue struct {
	Kind IssueKind `json:"kind"`
	// Node is the ADF node or mark type.
	Node string `json:"node"`
	// Detail names the macro, file or person concerned; may be empty.
	Detail string `json:"detail,omitempty"`
	Count  int    `json:"count"`
}

// Result is a converted document.
type Result struct {
	// Blocks is the BlockNote JSON array, or nil for a document with no
	// content. The same input always gives the same bytes.
	Blocks json.RawMessage
	// Issues lists what was lost, in order of first occurrence.
	Issues []Issue
}

// Convert converts one ADF document. Empty input and JSON null, which Jira
// returns for a field that was never filled in, give an empty Result.
func Convert(raw json.RawMessage, opts Options) (Result, error) {
	if len(raw) == 0 {
		return Result{}, nil
	}
	var doc *node
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrNotDocument, err)
	}
	if doc == nil {
		return Result{}, nil
	}
	if doc.Type != "doc" {
		return Result{}, fmt.Errorf("%w: root node is %q", ErrNotDocument, doc.Type)
	}

	c := &converter{opts: opts, seen: map[Issue]int{}}
	if u, err := url.Parse(opts.SourceURL); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
		c.base = u
	}
	blocks := c.blocks(doc.Content)
	if len(blocks) == 0 {
		return Result{Issues: c.issues}, nil
	}
	out, err := json.Marshal(blocks)
	if err != nil {
		return Result{}, fmt.Errorf("adf: encode blocks: %w", err)
	}
	return Result{Blocks: out, Issues: c.issues}, nil
}

// node is any ADF node.
type node struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs"`
	Content []node         `json:"content"`
	Marks   []mark         `json:"marks"`
	Text    string         `json:"text"`
}

type mark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs"`
}

// str returns a string attribute, or "" when it is absent or not a string.
func str(attrs map[string]any, key string) string {
	s, _ := attrs[key].(string)
	return s
}

// num returns a whole-number attribute, or def when it is absent.
func num(attrs map[string]any, key string, def int) int {
	if f, ok := attrs[key].(float64); ok {
		return int(f)
	}
	return def
}

// block is a BlockNote block. Blocks carry no id, like those the web editor
// saves: the editor assigns them on load.
type block struct {
	Type     string         `json:"type"`
	Props    map[string]any `json:"props,omitempty"`
	Content  any            `json:"content,omitempty"` // []inline or tableContent
	Children []block        `json:"children,omitempty"`
}

// inlines returns the block's inline content, nil when it holds none.
func (b block) inlines() []inline {
	in, _ := b.Content.([]inline)
	return in
}

// textBlock returns a block holding inline content.
func textBlock(typ string, content []inline) block {
	if content == nil {
		content = []inline{}
	}
	return block{Type: typ, Content: content}
}

// setProp sets one prop, leaving props absent on a block that has none.
func (b *block) setProp(key string, value any) {
	if b.Props == nil {
		b.Props = map[string]any{}
	}
	b.Props[key] = value
}

type converter struct {
	opts   Options
	base   *url.URL
	issues []Issue
	seen   map[Issue]int // issue without its count -> index in issues
}

func (c *converter) report(kind IssueKind, nodeType, detail string) {
	key := Issue{Kind: kind, Node: nodeType, Detail: detail}
	if i, ok := c.seen[key]; ok {
		c.issues[i].Count++
		return
	}
	c.seen[key] = len(c.issues)
	key.Count = 1
	c.issues = append(c.issues, key)
}
