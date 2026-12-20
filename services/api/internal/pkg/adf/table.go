package adf

import (
	"fmt"
	"maps"
	"strings"
)

// maxSpan bounds a cell's colspan, so that a malformed document cannot ask for
// an enormous grid. A rowspan is bounded by the rows there are.
const maxSpan = 100

type tableContent struct {
	Type         string     `json:"type"`
	ColumnWidths []*int     `json:"columnWidths"` // nil: automatic
	HeaderRows   int        `json:"headerRows,omitempty"`
	HeaderCols   int        `json:"headerCols,omitempty"`
	Rows         []tableRow `json:"rows"`
}

type tableRow struct {
	Cells []tableCell `json:"cells"`
}

type tableCell struct {
	Type    string         `json:"type"`
	Props   map[string]any `json:"props"`
	Content []inline       `json:"content"`
}

func newCell(content []inline, colspan, rowspan int) tableCell {
	if content == nil {
		content = []inline{}
	}
	return tableCell{
		Type:    "tableCell",
		Props:   map[string]any{"colspan": colspan, "rowspan": rowspan},
		Content: content,
	}
}

// table converts a table. A BlockNote cell holds text only, so the blocks in a
// cell become lines of text, and its images and files follow the table.
func (c *converter) table(n node) []block {
	// A row whose cells are all covered by cells above has none of its own,
	// which the editor rejects, so it is dropped. kept[i] is the number of rows
	// kept among the first i, to shorten the spans that crossed a dropped row.
	rows := make([]node, 0, len(n.Content))
	index := make([]int, 0, len(n.Content)) // position in n.Content
	kept := make([]int, 1, len(n.Content)+1)
	for i, row := range n.Content {
		if len(row.Content) > 0 {
			rows = append(rows, row)
			index = append(index, i)
		}
		kept = append(kept, len(rows))
	}
	if len(rows) == 0 {
		return nil
	}

	var (
		moved    []block
		out      = tableContent{Type: "tableContent"}
		covered  []int // per column, how many more rows a cell above covers
		ends     = make([]int, len(rows))
		widths   = map[int]int{}
		header   = true // every row so far is made of header cells only
		firstCol = true // every first cell so far is a header cell
	)
	for r, row := range rows {
		cells := make([]tableCell, 0, len(row.Content))
		col, allHeaders := 0, true
		for i, cell := range row.Content {
			for col < len(covered) && covered[col] > 0 {
				col++
			}
			colspan := min(max(num(cell.Attrs, "colspan", 1), 1), maxSpan)
			lastRow := min(index[r]+max(num(cell.Attrs, "rowspan", 1), 1), len(n.Content))
			rowspan := kept[lastRow] - r
			colStart := col
			for range colspan {
				if col == len(covered) {
					covered = append(covered, 0)
				}
				covered[col] = rowspan
				col++
			}
			if list, ok := cell.Attrs["colwidth"].([]any); ok {
				for k, w := range list {
					if f, ok := w.(float64); ok && f > 0 && k < colspan && widths[colStart+k] == 0 {
						widths[colStart+k] = int(f)
					}
				}
			}

			content, files := c.cell(cell.Content)
			moved = append(moved, files...)
			converted := newCell(content, colspan, rowspan)
			if color := nearestColor(str(cell.Attrs, "background")); color != "" {
				converted.Props["backgroundColor"] = color
			}
			cells = append(cells, converted)

			isHeader := cell.Type == "tableHeader"
			allHeaders = allHeaders && isHeader
			if i == 0 && colStart == 0 {
				firstCol = firstCol && isHeader
			}
		}
		header = header && allHeaders
		if header {
			out.HeaderRows = r + 1
		}
		out.Rows = append(out.Rows, tableRow{Cells: cells})

		// Where this row ends, counting the cells that reach into it.
		for k, left := range covered {
			if left > 0 {
				ends[r]++
				covered[k]--
			}
		}
	}
	if firstCol {
		out.HeaderCols = 1
	}

	// The editor needs every row to be as wide as the table.
	for r := range out.Rows {
		for range len(covered) - ends[r] {
			out.Rows[r].Cells = append(out.Rows[r].Cells, newCell(nil, 1, 1))
		}
	}
	out.ColumnWidths = make([]*int, len(covered))
	for k, w := range widths {
		out.ColumnWidths[k] = &w
	}
	return append([]block{{Type: "table", Content: out}}, moved...)
}

// cell converts the blocks in a table cell to lines of text, and returns
// separately the images and files, which a cell cannot hold.
func (c *converter) cell(content []node) ([]inline, []block) {
	f := &flattener{}
	f.blocks(c.blocks(content), "")
	if len(f.files) > 0 {
		c.report(IssueSimplified, "tableCell", "file moved below the table")
	}
	if f.nested {
		c.report(IssueSimplified, "tableCell", "nested table")
	}
	return f.out, f.files
}

// flattener turns blocks into lines of inline content.
type flattener struct {
	out    []inline
	files  []block
	nested bool
	lines  int
}

func (f *flattener) line(prefix string, content []inline) {
	if f.lines > 0 {
		f.out = joinInline(f.out, []inline{plain("\n")})
	}
	f.lines++
	f.out = joinInline(f.out, []inline{plain(prefix)})
	f.out = joinInline(f.out, content)
}

func (f *flattener) blocks(blocks []block, indent string) {
	number := 0
	for _, b := range blocks {
		if b.Type != "numberedListItem" {
			number = 0
		}
		switch b.Type {
		case "bulletListItem":
			f.line(indent+"• ", b.inlines())
		case "toggleListItem":
			f.line(indent+"▸ ", b.inlines())
		case "checkListItem":
			box := "☐ "
			if b.Props["checked"] == true {
				box = "☑ "
			}
			f.line(indent+box, b.inlines())
		case "numberedListItem":
			number++
			if start, ok := b.Props["start"].(int); ok {
				number = start
			}
			f.line(fmt.Sprintf("%s%d. ", indent, number), b.inlines())
		case "heading":
			f.line(indent, styled(b.inlines(), "bold"))
		case "codeBlock":
			f.line(indent, styled(b.inlines(), "code"))
		case "divider":
		case "image", "video", "audio", "file":
			f.files = append(f.files, b)
			f.line(indent, []inline{plain("[" + firstNonEmpty(str(b.Props, "name"), b.Type) + "]")})
		case "table":
			f.nested = true
			f.table(b, indent)
		default:
			f.line(indent, b.inlines())
		}
		f.blocks(b.Children, indent+strings.Repeat("\u00a0", 4))
	}
}

func (f *flattener) table(b block, indent string) {
	content, _ := b.Content.(tableContent)
	for _, row := range content.Rows {
		var line []inline
		for i, cell := range row.Cells {
			if i > 0 {
				line = joinInline(line, []inline{plain(" | ")})
			}
			line = joinInline(line, cell.Content)
		}
		f.line(indent, line)
	}
}

// styled returns content with one more style on all of its text.
func styled(content []inline, style string) []inline {
	out := make([]inline, len(content))
	for i, item := range content {
		switch item.Type {
		case "text":
			if item.Styles["code"] != true { // excludes every other style
				styles := map[string]any{style: true}
				if style != "code" {
					maps.Copy(styles, item.Styles)
				}
				item.Styles = styles
			}
		case "link":
			item.Content = styled(item.Content, style)
		}
		out[i] = item
	}
	return out
}
