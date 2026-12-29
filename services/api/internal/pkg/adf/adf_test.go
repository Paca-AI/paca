package adf_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	docdom "github.com/Paca-AI/api/internal/domain/doc"
	"github.com/Paca-AI/api/internal/pkg/adf"
	"github.com/Paca-AI/api/internal/pkg/blocknote"
	"github.com/Paca-AI/api/internal/pkg/mention"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

const source = "https://acme.atlassian.net/wiki/spaces/OPS/pages/1"

// resolvers knows one person, two attachments, one task and one document.
func resolvers() adf.Options {
	return adf.Options{
		SourceURL: source,
		Mention: func(id string) (adf.Member, bool) {
			return adf.Member{ID: "member-1", Name: "Ana Pop"}, id == "acc-1"
		},
		Media: func(m adf.MediaRef) (adf.File, bool) {
			switch m.ID {
			case "m-1":
				return adf.File{URL: "/files/1", Name: m.Name, ContentType: "image/png"}, true
			case "m-2":
				return adf.File{URL: "/files/2", Name: m.Name, ContentType: "application/pdf"}, true
			}
			return adf.File{}, false
		},
		Link: func(url string) (adf.Reference, bool) {
			switch url {
			case "https://acme.atlassian.net/browse/OPS-7":
				return adf.Reference{Kind: adf.ReferenceTask, ID: "task-7", Title: "Fix deploy"}, true
			case "https://acme.atlassian.net/wiki/spaces/OPS/pages/2":
				return adf.Reference{Kind: adf.ReferenceDoc, ID: "doc-2", Title: "Old guide", URL: "/projects/p/docs/doc-2"}, true
			}
			return adf.Reference{}, false
		},
	}
}

// convert converts the given block nodes and checks what must hold for every
// conversion: the editor can render the result.
func convert(t *testing.T, nodes string, opts adf.Options) adf.Result {
	t.Helper()
	res, err := adf.Convert(json.RawMessage(`{"type":"doc","version":1,"content":[`+nodes+`]}`), opts)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if res.Blocks != nil {
		if err := blocknote.Validate(res.Blocks); err != nil {
			t.Fatalf("editor cannot render the result: %v", err)
		}
	}
	return res
}

func assertJSON(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("result is not JSON: %v\n%s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad expectation: %v", err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("blocks differ\n got: %s\nwant: %s", got, want)
	}
}

func assertIssues(t *testing.T, got []adf.Issue, want ...adf.Issue) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("issues differ\n got: %+v\nwant: %+v", got, want)
	}
}

// TestConvert_Page converts a page using most of what Confluence offers and
// compares it with a reviewed result. Run with -update after a deliberate
// change, and read the diff.
func TestConvert_Page(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "confluence_page.json"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := adf.Convert(raw, resolvers())
	if err != nil {
		t.Fatal(err)
	}
	if err := blocknote.Validate(res.Blocks); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{"blocks": res.Blocks, "issues": res.Issues}); err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "confluence_page.golden.json")
	if *update {
		if err := os.WriteFile(golden, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("result differs from %s:\n%s", golden, buf.String())
	}

	// The rest of Paca reads the result too.
	if text := docdom.ContentText(res.Blocks); !strings.Contains(text, "Freeze the main branch first.") {
		t.Errorf("search text is missing page text:\n%s", text)
	}
	if md := docdom.RenderMarkdown("Runbook", res.Blocks, "https://paca.test"); !strings.Contains(md, "make build") {
		t.Errorf("Markdown export is missing page text:\n%s", md)
	}
	var mentioned []string
	for _, m := range mention.ExtractMentionsFromBlocks(res.Blocks) {
		mentioned = append(mentioned, m.ID)
	}
	if want := []string{"member-1", "task-7"}; !reflect.DeepEqual(mentioned, want) {
		t.Errorf("mentions = %v, want %v", mentioned, want)
	}
}

func TestConvert_Empty(t *testing.T) {
	for _, raw := range []string{``, `null`, `{"type":"doc","version":1,"content":[]}`, `{"type":"doc","version":1}`} {
		res, err := adf.Convert(json.RawMessage(raw), adf.Options{})
		if err != nil || res.Blocks != nil || res.Issues != nil {
			t.Errorf("Convert(%q) = %+v, %v; want an empty result", raw, res, err)
		}
	}
}

func TestConvert_NotADocument(t *testing.T) {
	for _, raw := range []string{`"h1. wiki markup"`, `[]`, `{`, `{"type":"paragraph"}`, `{}`} {
		if _, err := adf.Convert(json.RawMessage(raw), adf.Options{}); !errors.Is(err, adf.ErrNotDocument) {
			t.Errorf("Convert(%q) error = %v, want ErrNotDocument", raw, err)
		}
	}
}

func TestConvert_Blocks(t *testing.T) {
	const p = `{"type":"paragraph","content":[{"type":"text","text":"a"}]}`
	const a = `[{"type":"text","text":"a","styles":{}}]`
	tests := []struct {
		name, in, want string
		issues         []adf.Issue
	}{
		{"empty paragraph", `{"type":"paragraph"}`, `[{"type":"paragraph","content":[]}]`, nil},
		{"heading level out of range", `{"type":"heading","attrs":{"level":9},"content":[{"type":"text","text":"a"}]}`,
			`[{"type":"heading","props":{"level":6},"content":` + a + `}]`, nil},
		{"second paragraph of a list item is nested", `{"type":"bulletList","content":[{"type":"listItem","content":[` + p + `,` + p + `]}]}`,
			`[{"type":"bulletListItem","content":` + a + `,"children":[{"type":"paragraph","content":` + a + `}]}]`, nil},
		{"list item without a paragraph", `{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"codeBlock","content":[{"type":"text","text":"x"}]}]}]}`,
			`[{"type":"bulletListItem","content":[],"children":[{"type":"codeBlock","content":[{"type":"text","text":"x","styles":{}}]}]}]`, nil},
		{"block task item", `{"type":"taskList","content":[{"type":"blockTaskItem","attrs":{"state":"DONE"},"content":[` + p + `,` + p + `]}]}`,
			`[{"type":"checkListItem","props":{"checked":true},"content":` + a + `,"children":[{"type":"paragraph","content":` + a + `}]}]`, nil},
		{"task list that starts nested", `{"type":"taskList","content":[{"type":"taskList","content":[{"type":"taskItem","attrs":{"state":"TODO"},"content":[{"type":"text","text":"a"}]}]}]}`,
			`[{"type":"checkListItem","props":{"checked":false},"content":` + a + `}]`, nil},
		{"each quoted paragraph is a quote", `{"type":"blockquote","content":[` + p + `,{"type":"rule"},` + p + `]}`,
			`[{"type":"quote","content":` + a + `,"children":[{"type":"divider"}]},{"type":"quote","content":` + a + `}]`, nil},
		{"panel that starts with a heading", `{"type":"panel","attrs":{"panelType":"error"},"content":[{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"a"}]}]}`,
			`[{"type":"quote","props":{"backgroundColor":"red"},"content":[{"type":"text","text":"❌","styles":{}}],"children":[{"type":"heading","props":{"level":2},"content":` + a + `}]}]`, nil},
		{"custom panel", `{"type":"panel","attrs":{"panelType":"custom","panelColor":"#E6FCFF"},"content":[` + p + `]}`,
			`[{"type":"quote","props":{"backgroundColor":"blue"},"content":` + a + `}]`, nil},
		{"macro with a body keeps the body", `{"type":"bodiedExtension","attrs":{"extensionKey":"excerpt"},"content":[` + p + `]}`,
			`[{"type":"paragraph","content":` + a + `}]`, []adf.Issue{{Kind: adf.IssueSimplified, Node: "bodiedExtension", Detail: "excerpt", Count: 1}}},
		{"synced block keeps its content", `{"type":"bodiedSyncBlock","attrs":{"resourceId":"r"},"content":[` + p + `]}`,
			`[{"type":"paragraph","content":` + a + `}]`, []adf.Issue{{Kind: adf.IssueSimplified, Node: "bodiedSyncBlock", Count: 1}}},
		{"macro without a body", `{"type":"extension","attrs":{"extensionKey":"jira"}}`,
			`[{"type":"paragraph","content":[{"type":"text","text":"[Not imported: jira]","styles":{}}]}]`,
			[]adf.Issue{{Kind: adf.IssueUnsupported, Node: "extension", Detail: "jira", Count: 1}}},
		{"unknown node with content", `{"type":"future","content":[` + p + `]}`,
			`[{"type":"paragraph","content":` + a + `}]`, []adf.Issue{{Kind: adf.IssueSimplified, Node: "future", Count: 1}}},
		{"unknown node without content", `{"type":"syncBlock","attrs":{"resourceId":"r"}}`,
			`[{"type":"paragraph","content":[{"type":"text","text":"[Not imported: syncBlock]","styles":{}}]}]`,
			[]adf.Issue{{Kind: adf.IssueUnsupported, Node: "syncBlock", Detail: "syncBlock", Count: 1}}},
		{"text outside a block", `{"type":"text","text":"a"},{"type":"rule"}`,
			`[{"type":"paragraph","content":` + a + `},{"type":"divider"}]`, nil},
		{"external image", `{"type":"mediaSingle","attrs":{"layout":"align-end"},"content":[{"type":"media","attrs":{"type":"external","url":"https://x.test/i.png","alt":"i"}}]}`,
			`[{"type":"image","props":{"url":"https://x.test/i.png","name":"i","textAlignment":"right"}}]`, nil},
		{"attachment that was not imported", `{"type":"mediaGroup","content":[{"type":"media","attrs":{"type":"file","id":"x","alt":"a.zip"}},{"type":"media","attrs":{"type":"file","id":"y","alt":"a.zip"}}]}`,
			`[{"type":"paragraph","content":[{"type":"text","text":"[Not imported: a.zip]","styles":{}}]},{"type":"paragraph","content":[{"type":"text","text":"[Not imported: a.zip]","styles":{}}]}]`,
			[]adf.Issue{{Kind: adf.IssueUnresolved, Node: "media", Detail: "a.zip", Count: 2}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := convert(t, tt.in, adf.Options{})
			assertJSON(t, res.Blocks, tt.want)
			assertIssues(t, res.Issues, tt.issues...)
		})
	}
}

func TestConvert_Inline(t *testing.T) {
	tests := []struct {
		name, in, want string
		issues         []adf.Issue
	}{
		{"runs with the same styles are merged", `{"type":"text","text":"a","marks":[{"type":"strong"}]},{"type":"text","text":"b","marks":[{"type":"strong"},{"type":"annotation","attrs":{"id":"1"}}]}`,
			`[{"type":"text","text":"ab","styles":{"bold":true}}]`, nil},
		{"all styles", `{"type":"text","text":"a","marks":[{"type":"em"},{"type":"strike"},{"type":"underline"},{"type":"textColor","attrs":{"color":"#ff5630"}},{"type":"backgroundColor","attrs":{"color":"#fedec8"}}]}`,
			`[{"type":"text","text":"a","styles":{"italic":true,"strike":true,"underline":true,"textColor":"red","backgroundColor":"orange"}}]`, nil},
		{"code excludes other styles", `{"type":"text","text":"a","marks":[{"type":"strong"},{"type":"code"}]}`,
			`[{"type":"text","text":"a","styles":{"code":true}}]`, nil},
		{"superscript", `{"type":"text","text":"2","marks":[{"type":"subsup","attrs":{"type":"sup"}}]}`,
			`[{"type":"text","text":"2","styles":{}}]`, []adf.Issue{{Kind: adf.IssueSimplified, Node: "subsup", Detail: "sup", Count: 1}}},
		{"a link split by a mark stays one link", `{"type":"text","text":"a","marks":[{"type":"link","attrs":{"href":"https://x.test/"}}]},{"type":"text","text":"b","marks":[{"type":"link","attrs":{"href":"https://x.test/"}},{"type":"em"}]}`,
			`[{"type":"link","href":"https://x.test/","content":[{"type":"text","text":"a","styles":{}},{"type":"text","text":"b","styles":{"italic":true}}]}]`, nil},
		{"script link", `{"type":"text","text":"a","marks":[{"type":"link","attrs":{"href":"javascript:alert(1)"}}]}`,
			`[{"type":"text","text":"a","styles":{}}]`, []adf.Issue{{Kind: adf.IssueUnsupported, Node: "link", Detail: "javascript:alert(1)", Count: 1}}},
		{"relative link with nothing to resolve it", `{"type":"text","text":"a","marks":[{"type":"link","attrs":{"href":"/x"}}]}`,
			`[{"type":"text","text":"a","styles":{}}]`, []adf.Issue{{Kind: adf.IssueUnsupported, Node: "link", Detail: "/x", Count: 1}}},
		{"card with data", `{"type":"inlineCard","attrs":{"data":{"url":"https://x.test/1","name":"One"}}}`,
			`[{"type":"link","href":"https://x.test/1","content":[{"type":"text","text":"One","styles":{}}]}]`, nil},
		{"mention without a name", `{"type":"mention","attrs":{"id":"acc-9"}}`,
			`[{"type":"text","text":"@unknown user","styles":{}}]`, []adf.Issue{{Kind: adf.IssueUnresolved, Node: "mention", Detail: "acc-9", Count: 1}}},
		{"custom emoji", `{"type":"emoji","attrs":{"shortName":":shipit:"}}`, `[{"type":"text","text":":shipit:","styles":{}}]`, nil},
		{"template placeholder", `{"type":"placeholder","attrs":{"text":"Type here"}}`, `[]`, nil},
		{"unknown status color", `{"type":"status","attrs":{"text":"X","color":"teal"}}`,
			`[{"type":"text","text":"X","styles":{"bold":true,"backgroundColor":"gray"}}]`, nil},
		{"inline macro with text", `{"type":"inlineExtension","attrs":{"extensionKey":"anchor","text":"here"}}`,
			`[{"type":"text","text":"here","styles":{}}]`, []adf.Issue{{Kind: adf.IssueSimplified, Node: "inlineExtension", Detail: "here", Count: 1}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := convert(t, `{"type":"paragraph","content":[`+tt.in+`]}`, adf.Options{})
			assertJSON(t, res.Blocks, `[{"type":"paragraph","content":`+tt.want+`}]`)
			assertIssues(t, res.Issues, tt.issues...)
		})
	}
}

func TestConvert_InlineFile(t *testing.T) {
	opts := adf.Options{Media: func(m adf.MediaRef) (adf.File, bool) {
		switch m.ID {
		case "web":
			return adf.File{URL: "https://files.test/a.pdf", Name: "a.pdf"}, true
		case "stored":
			return adf.File{URL: "attachment://p/t/a", Name: "b.pdf"}, true
		}
		return adf.File{}, false
	}}
	res := convert(t, `{"type":"paragraph","content":[{"type":"mediaInline","attrs":{"id":"web","alt":"a.pdf"}},{"type":"text","text":" "},{"type":"mediaInline","attrs":{"id":"stored","alt":"b.pdf"}}]}`, opts)
	assertJSON(t, res.Blocks, `[{"type":"paragraph","content":[
		{"type":"link","href":"https://files.test/a.pdf","content":[{"type":"text","text":"a.pdf","styles":{}}]},
		{"type":"text","text":" b.pdf","styles":{}}]}]`)
	assertIssues(t, res.Issues,
		adf.Issue{Kind: adf.IssueSimplified, Node: "mediaInline", Detail: "a.pdf", Count: 1},
		adf.Issue{Kind: adf.IssueSimplified, Node: "mediaInline", Detail: "b.pdf", Count: 1})
}

// TestConvert_LinkToImported covers the three ways a link to another issue or
// page can end up once that issue or page has been imported.
func TestConvert_LinkToImported(t *testing.T) {
	const url = "https://acme.atlassian.net/browse/OPS-7"
	link := func(text, href string) string {
		return `{"type":"paragraph","content":[{"type":"text","text":"` + text + `","marks":[{"type":"link","attrs":{"href":"` + href + `"}}]}]}`
	}
	res := convert(t, link(url, url)+","+link("guide", "/wiki/spaces/OPS/pages/2")+","+link("task", url)+
		`,{"type":"blockCard","attrs":{"url":"/wiki/spaces/OPS/pages/2"}}`, resolvers())
	assertJSON(t, res.Blocks, `[
		{"type":"paragraph","content":[{"type":"taskReference","props":{"id":"task-7","title":"Fix deploy"}}]},
		{"type":"paragraph","content":[{"type":"link","href":"/projects/p/docs/doc-2","content":[{"type":"text","text":"guide","styles":{}}]}]},
		{"type":"paragraph","content":[{"type":"link","href":"`+url+`","content":[{"type":"text","text":"task","styles":{}}]}]},
		{"type":"paragraph","content":[{"type":"docReference","props":{"id":"doc-2","title":"Old guide"}}]}
	]`)
	assertIssues(t, res.Issues)
}

func TestConvert_PlaceholderLinksToOriginal(t *testing.T) {
	res := convert(t, `{"type":"extension","attrs":{"extensionKey":"jira"}}`, adf.Options{SourceURL: source})
	assertJSON(t, res.Blocks, `[{"type":"paragraph","content":[{"type":"link","href":"`+source+`","content":[{"type":"text","text":"[Not imported: jira]","styles":{}}]}]}]`)

	for _, unsafe := range []string{"javascript:alert(1)", "data:text/html,x", "file:///etc/passwd", "https:x"} {
		res := convert(t, `{"type":"extension","attrs":{"extensionKey":"jira"}}`, adf.Options{SourceURL: unsafe})
		assertJSON(t, res.Blocks, `[{"type":"paragraph","content":[{"type":"text","text":"[Not imported: jira]","styles":{}}]}]`)
	}
}

// tableShape is what matters about a converted table: each row as
// "colspan x rowspan : text" cells.
func tableShape(t *testing.T, raw json.RawMessage) (rows [][]string, cols, headerRows, headerCols int) {
	t.Helper()
	var blocks []struct {
		Content struct {
			ColumnWidths           []*int
			HeaderRows, HeaderCols int
			Rows                   []struct {
				Cells []struct {
					Props   struct{ Colspan, Rowspan int }
					Content []struct{ Text string }
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		t.Fatal(err)
	}
	c := blocks[0].Content
	for _, row := range c.Rows {
		var cells []string
		for _, cell := range row.Cells {
			text := ""
			for _, in := range cell.Content {
				text += in.Text
			}
			cells = append(cells, strings.Repeat(">", cell.Props.Colspan-1)+strings.Repeat("v", cell.Props.Rowspan-1)+text)
		}
		rows = append(rows, cells)
	}
	return rows, len(c.ColumnWidths), c.HeaderRows, c.HeaderCols
}

func TestConvert_TableShape(t *testing.T) {
	cell := func(typ, attrs, text string) string {
		return `{"type":"` + typ + `","attrs":{` + attrs + `},"content":[{"type":"paragraph","content":[{"type":"text","text":"` + text + `"}]}]}`
	}
	td := func(attrs, text string) string { return cell("tableCell", attrs, text) }
	th := func(text string) string { return cell("tableHeader", "", text) }
	row := func(cells ...string) string {
		return `{"type":"tableRow","content":[` + strings.Join(cells, ",") + `]}`
	}
	tests := []struct {
		name                         string
		rows                         []string
		want                         [][]string
		cols, headerRows, headerCols int
	}{
		{"header row", []string{row(th("a"), th("b")), row(td("", "1"), td("", "2"))},
			[][]string{{"a", "b"}, {"1", "2"}}, 2, 1, 0},
		{"header column", []string{row(th("a"), td("", "1")), row(th("b"), td("", "2"))},
			[][]string{{"a", "1"}, {"b", "2"}}, 2, 0, 1},
		{"short row is padded", []string{row(td("", "1"), td("", "2"), td("", "3")), row(td("", "4"))},
			[][]string{{"1", "2", "3"}, {"4", "", ""}}, 3, 0, 0},
		{"rowspan counts towards the width", []string{row(td(`"rowspan":2`, "1"), td("", "2")), row(td("", "3"))},
			[][]string{{"v1", "2"}, {"3"}}, 2, 0, 0},
		{"rowspan past the end", []string{row(td(`"rowspan":9`, "1"), td("", "2"))},
			[][]string{{"1", "2"}}, 2, 0, 0},
		{"fully covered row is dropped", []string{
			row(td(`"rowspan":3`, "1"), td(`"rowspan":2`, "2")), row(), row(td("", "3")), row(td("", "4"), td("", "5"))},
			[][]string{{"v1", "2"}, {"3"}, {"4", "5"}}, 2, 0, 0},
		{"absurd colspan is bounded", []string{row(td(`"colspan":1000000000`, "1"))},
			[][]string{{strings.Repeat(">", 99) + "1"}}, 100, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := convert(t, `{"type":"table","content":[`+strings.Join(tt.rows, ",")+`]}`, adf.Options{})
			rows, cols, headerRows, headerCols := tableShape(t, res.Blocks)
			if !reflect.DeepEqual(rows, tt.want) {
				t.Errorf("rows = %q, want %q", rows, tt.want)
			}
			if cols != tt.cols || headerRows != tt.headerRows || headerCols != tt.headerCols {
				t.Errorf("cols, headerRows, headerCols = %d, %d, %d; want %d, %d, %d",
					cols, headerRows, headerCols, tt.cols, tt.headerRows, tt.headerCols)
			}
		})
	}
}

// TestConvert_TableCell checks that blocks in a cell, which holds only text in
// BlockNote, stay readable.
func TestConvert_TableCell(t *testing.T) {
	item := func(text, nested string) string {
		return `{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"` + text + `"}]}` + nested + `]}`
	}
	res := convert(t, `{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableCell","content":[
		{"type":"heading","attrs":{"level":3},"content":[{"type":"text","text":"H"}]},
		{"type":"orderedList","attrs":{"order":4},"content":[`+item("four", `,{"type":"bulletList","content":[`+item("sub", "")+`]}`)+`,`+item("five", "")+`]},
		{"type":"taskList","content":[{"type":"taskItem","attrs":{"state":"DONE"},"content":[{"type":"text","text":"done"}]}]},
		{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"x"}]}]},{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"y"}]}]}]}]}
	]}]}]}`, adf.Options{})
	rows, _, _, _ := tableShape(t, res.Blocks)
	want := "H\n4. four\n\u00a0\u00a0\u00a0\u00a0• sub\n5. five\n☑ done\nx | y"
	if rows[0][0] != want {
		t.Errorf("cell = %q, want %q", rows[0][0], want)
	}
	assertIssues(t, res.Issues, adf.Issue{Kind: adf.IssueSimplified, Node: "tableCell", Detail: "nested table", Count: 1})
}

// FuzzConvert checks that no document, however malformed, makes the converter
// panic or produce content the editor cannot render.
func FuzzConvert(f *testing.F) {
	page, err := os.ReadFile(filepath.Join("testdata", "confluence_page.json"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(page)
	f.Add([]byte(`{"type":"doc","content":[{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableCell","attrs":{"colspan":3,"rowspan":2}}]},{"type":"tableRow"}]}]}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		res, err := adf.Convert(raw, resolvers())
		if err != nil || res.Blocks == nil {
			return
		}
		if err := blocknote.Validate(res.Blocks); err != nil {
			t.Fatal(err)
		}
	})
}
