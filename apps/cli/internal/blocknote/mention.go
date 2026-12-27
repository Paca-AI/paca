package blocknote

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Member is a project member an @mention can name.
type Member struct {
	ID       string
	UserID   string
	AgentID  string
	Type     string
	Username string
	FullName string
}

// "@Full Name (id: <uuid>)" is how a mention reads back as Markdown;
// "@username" is the short form.
var mentionPattern = regexp.MustCompile(`@(?:[^@\n()]{1,80}?\s*\(id:\s*([0-9a-fA-F-]{36})\)|([\w.-]+))`)

func find(members []Member, id, username string) *Member {
	for i, m := range members {
		if id != "" {
			if strings.EqualFold(m.ID, id) || strings.EqualFold(m.UserID, id) || strings.EqualFold(m.AgentID, id) {
				return &members[i]
			}
			continue
		}
		if m.Username != "" && strings.EqualFold(m.Username, strings.TrimRight(username, ".")) {
			return &members[i]
		}
	}
	return nil
}

// mentionID is the id the web editor puts in a mention: the agent's for an
// agent, so that the API starts it, and the user's otherwise.
func mentionID(m *Member) string {
	if m.Type == "agent" && m.AgentID != "" {
		return m.AgentID
	}
	if m.UserID != "" {
		return m.UserID
	}
	return m.ID
}

// LinkMentions replaces the @mentions of known members in the text of blocks
// with mention chips, so that those members are notified. Code and unknown
// names stay as they are.
func LinkMentions(blocks []any, members []Member) {
	for _, it := range blocks {
		b, ok := it.(map[string]any)
		if !ok || b["type"] == "codeBlock" {
			continue
		}
		switch content := b["content"].(type) {
		case []any:
			b["content"] = linkInline(content, members)
		case map[string]any:
			rows, _ := content["rows"].([]any)
			for _, row := range rows {
				r, _ := row.(map[string]any)
				cells, _ := r["cells"].([]any)
				for _, cell := range cells {
					if m, ok := cell.(map[string]any); ok {
						if inline, ok := m["content"].([]any); ok {
							m["content"] = linkInline(inline, members)
						}
					}
				}
			}
		}
		if children, ok := b["children"].([]any); ok {
			LinkMentions(children, members)
		}
	}
}

func linkInline(content []any, members []Member) []any {
	out := []any{}
	for _, it := range content {
		node, ok := it.(map[string]any)
		s, _ := node["text"].(string)
		styles, _ := node["styles"].(map[string]any)
		if !ok || node["type"] != "text" || styles["code"] == true {
			out = append(out, it)
			continue
		}
		last := 0
		for _, m := range mentionPattern.FindAllStringSubmatchIndex(s, -1) {
			start, end := m[0], m[1]
			// Not part of an e-mail address.
			if prev, _ := utf8.DecodeLastRuneInString(s[:start]); start > 0 && (prev == '@' || prev == '_' || unicode.IsLetter(prev) || unicode.IsDigit(prev)) {
				continue
			}
			var id, username string
			if m[2] >= 0 {
				id = s[m[2]:m[3]]
			}
			if m[4] >= 0 {
				username = s[m[4]:m[5]]
				// A closing full stop belongs to the sentence.
				end = start + len(strings.TrimRight(s[start:end], "."))
			}
			member := find(members, id, username)
			if member == nil {
				continue
			}
			if start > last {
				out = append(out, run(s[last:start], styles))
			}
			out = append(out, map[string]any{
				"type":  "teamMention",
				"props": map[string]any{"id": mentionID(member), "name": member.FullName, "avatar": ""},
			})
			last = end
		}
		switch {
		case last == 0:
			out = append(out, node)
		case last < len(s):
			out = append(out, run(s[last:], styles))
		}
	}
	return out
}
