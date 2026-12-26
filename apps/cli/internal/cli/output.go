package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"

	blocknote2md "github.com/Paca-AI/go-blocknote2md"

	"github.com/Paca-AI/paca/apps/cli/internal/client"
)

// listOf reads a list answer: a bare array, or an object holding "items" (or
// "data", or the list's own name) beside its paging fields.
func listOf(data json.RawMessage) (items []any, meta map[string]any, ok bool) {
	var v any
	if json.Unmarshal(data, &v) != nil {
		return nil, nil, false
	}
	switch t := v.(type) {
	case []any:
		return t, map[string]any{}, true
	case map[string]any:
		for _, k := range []string{"items", "data", "annotations", "plugins"} {
			if list, ok := t[k].([]any); ok {
				return list, t, true
			}
		}
		// {"items": null} is an empty list.
		if raw, present := t["items"]; present && raw == nil {
			return []any{}, t, true
		}
	}
	return nil, nil, false
}

// print writes an answer: JSON with --json, otherwise a table or a list of
// fields.
func (a *App) print(res *client.Response, cols string) error {
	if a.outputFile != "" {
		body := res.Raw
		if res.Data != nil {
			body = res.Data
		}
		if err := os.WriteFile(a.outputFile, body, 0o600); err != nil {
			return err
		}
		_, _ = fmt.Fprintln(a.Err, "Wrote", a.outputFile)
		return nil
	}
	if res.Data == nil {
		// A file, a diff or a log: written as it is.
		if len(res.Raw) > 0 {
			_, err := a.Out.Write(res.Raw)
			return err
		}
		a.done(res)
		return nil
	}
	if string(res.Data) == "null" {
		a.done(res)
		return nil
	}
	if a.jsonOut {
		var out bytes.Buffer
		if err := json.Indent(&out, res.Data, "", "  "); err != nil {
			return err
		}
		_, err := fmt.Fprintln(a.Out, out.String())
		return err
	}
	if items, _, ok := listOf(res.Data); ok {
		a.table(a.Out, items, cols)
		return nil
	}
	var v any
	if err := json.Unmarshal(res.Data, &v); err != nil {
		return err
	}
	a.fields(a.Out, v, "")
	return nil
}

func (a *App) done(res *client.Response) {
	if res.Status == http.StatusAccepted {
		_, _ = fmt.Fprintln(a.Err, "Accepted.")
		return
	}
	_, _ = fmt.Fprintln(a.Err, "Done.")
}

var defaultCols = []string{"task_number", "task_key", "key", "name", "title", "username", "handle", "label", "status", "status_name", "type", "enabled", "project_name", "created_at", "id"}

func (a *App) table(out io.Writer, items []any, cols string) {
	if len(items) == 0 {
		_, _ = fmt.Fprintln(a.Err, "Nothing found.")
		return
	}
	type col struct{ key, head string }
	var columns []col
	for _, c := range strings.Split(cols, ",") {
		if key, head, ok := strings.Cut(c, ":"); ok {
			columns = append(columns, col{key, head})
		}
	}
	first, isObject := items[0].(map[string]any)
	if !isObject {
		for _, it := range items {
			_, _ = fmt.Fprintln(out, cell(it))
		}
		return
	}
	if len(columns) == 0 {
		for _, k := range defaultCols {
			if _, ok := first[k]; ok {
				columns = append(columns, col{k, strings.ToUpper(k)})
			}
		}
	}
	if len(columns) == 0 {
		for _, it := range items {
			raw, _ := json.Marshal(it)
			_, _ = fmt.Fprintln(out, string(raw))
		}
		return
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	heads := make([]string, len(columns))
	for i, c := range columns {
		heads[i] = c.head
	}
	_, _ = fmt.Fprintln(w, strings.Join(heads, "\t"))
	for _, it := range items {
		m, _ := it.(map[string]any)
		row := make([]string, len(columns))
		for i, c := range columns {
			if c.key == "payload" {
				row[i] = cell(said(m[c.key]))
				continue
			}
			row[i] = cell(at(m, c.key))
		}
		_, _ = fmt.Fprintln(w, strings.Join(row, "\t"))
	}
	_ = w.Flush()
}

// at is the value of a column, whose key may reach into an object: "file.name".
func at(m map[string]any, key string) any {
	head, rest, nested := strings.Cut(key, ".")
	if !nested {
		return m[key]
	}
	inner, _ := m[head].(map[string]any)
	return at(inner, rest)
}

// maxCell is the widest a table cell gets.
const maxCell = 70

// cell is one value on one line, without control characters: names come from
// other people and must not drive the terminal.
func cell(v any) string {
	var s string
	switch t := v.(type) {
	case nil:
		return "-"
	case string:
		s = t
	case float64:
		s = strings.TrimSuffix(fmt.Sprintf("%.2f", t), ".00")
	case bool:
		s = fmt.Sprint(t)
	default:
		raw, _ := json.Marshal(t)
		s = string(raw)
	}
	s = sanitize(strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\t", " "))
	if utf8.RuneCountInString(s) > maxCell {
		s = string([]rune(s)[:maxCell-1]) + "…"
	}
	return s
}

// said is the readable part of a conversation event: its text, else what a tool
// call or the end of a turn is called, else the payload itself.
func said(payload any) any {
	m, ok := payload.(map[string]any)
	if !ok {
		return payload
	}
	if content, ok := m["content"].(map[string]any); ok {
		if text, ok := content["text"].(string); ok {
			return text
		}
	}
	for _, key := range []string{"title", "text", "message", "stopReason"} {
		if text, ok := m[key].(string); ok && text != "" {
			return text
		}
	}
	return payload
}

// sanitize drops control and formatting characters, except line breaks and tabs.
func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || (unicode.Is(unicode.Cf, r) && r != '\u200d')) {
			return -1
		}
		return r
	}, s)
}

// isBlocks reports whether v is a BlockNote document.
func isBlocks(v any) bool {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return false
	}
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			return false
		}
		if _, ok := m["type"].(string); !ok {
			return false
		}
		if _, content := m["content"]; !content {
			if _, props := m["props"]; !props {
				return false
			}
		}
	}
	return true
}

func (a *App) fields(w io.Writer, v any, indent string) {
	m, ok := v.(map[string]any)
	if !ok {
		raw, _ := json.MarshalIndent(v, indent, "  ")
		_, _ = fmt.Fprintln(w, indent+sanitize(string(raw)))
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// The identifying fields first, long texts last.
	rank := func(k string) int {
		if i := slices.Index([]string{"id", "task_number", "name", "title", "username", "handle", "status"}, k); i >= 0 {
			return i
		}
		if isBlocks(m[k]) {
			return 1000
		}
		return 100
	}
	slices.SortFunc(keys, func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	for _, k := range keys {
		switch t := m[k].(type) {
		case nil:
		case map[string]any:
			if len(t) == 0 {
				continue
			}
			_, _ = fmt.Fprintf(w, "%s%s:\n", indent, k)
			a.fields(w, t, indent+"  ")
		case []any:
			if len(t) == 0 {
				continue
			}
			if isBlocks(t) {
				md := sanitize(strings.TrimRight(blocknote2md.ConvertBlocks(t), "\n"))
				_, _ = fmt.Fprintf(w, "%s%s:\n", indent, k)
				for _, line := range strings.Split(md, "\n") {
					_, _ = fmt.Fprintln(w, indent+"  "+line)
				}
				continue
			}
			// A list of records reads as a table; other lists stay JSON.
			if _, records := t[0].(map[string]any); records {
				var table bytes.Buffer
				a.table(&table, t, "")
				_, _ = fmt.Fprintf(w, "%s%s:\n", indent, k)
				for _, line := range strings.Split(strings.TrimRight(table.String(), "\n"), "\n") {
					_, _ = fmt.Fprintln(w, indent+"  "+line)
				}
				continue
			}
			raw, _ := json.Marshal(t)
			_, _ = fmt.Fprintf(w, "%s%s: %s\n", indent, k, sanitize(string(raw)))
		case string:
			if strings.Contains(t, "\n") {
				_, _ = fmt.Fprintf(w, "%s%s:\n", indent, k)
				for _, line := range strings.Split(sanitize(t), "\n") {
					_, _ = fmt.Fprintln(w, indent+"  "+line)
				}
				continue
			}
			_, _ = fmt.Fprintf(w, "%s%s: %s\n", indent, k, sanitize(t))
		default:
			_, _ = fmt.Fprintf(w, "%s%s: %s\n", indent, k, cell(t))
		}
	}
}
