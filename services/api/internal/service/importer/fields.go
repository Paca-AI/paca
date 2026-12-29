package importsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	docdom "github.com/Paca-AI/api/internal/domain/doc"
	importdom "github.com/Paca-AI/api/internal/domain/importer"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/pkg/adf"
	"github.com/Paca-AI/api/internal/platform/atlassian"
)

// systemFields are the Jira system fields with no counterpart on a task that
// are imported as custom fields, with the name to use when Jira doesn't give
// one.
var systemFields = []struct {
	id, name string
	typ      taskdom.FieldType
}{
	{"components", "Components", taskdom.FieldTypeMultiSelect},
	{"fixVersions", "Fix versions", taskdom.FieldTypeMultiSelect},
	{"versions", "Affects versions", taskdom.FieldTypeMultiSelect},
	{"resolution", "Resolution", taskdom.FieldTypeSelect},
	{"environment", "Environment", taskdom.FieldTypeLongText},
}

// ignoredFieldTypes are custom field types that hold nothing of their own:
// the epic link repeats the issue's parent, and the others are Jira's
// ordering, colors, development panel and figures worked out from the history.
var ignoredFieldTypes = map[string]bool{
	atlassian.SprintFieldType:                                                     true,
	"com.pyxis.greenhopper.jira:gh-epic-link":                                     true,
	"com.pyxis.greenhopper.jira:gh-epic-color":                                    true,
	"com.pyxis.greenhopper.jira:gh-epic-status":                                   true,
	"com.pyxis.greenhopper.jira:gh-lexo-rank":                                     true,
	"com.pyxis.greenhopper.jira:jsw-issue-color":                                  true,
	"com.atlassian.jpo:jpo-custom-field-parent":                                   true,
	"com.atlassian.jira.plugins.jira-development-integration-plugin:devsummarycf": true,
	"com.atlassian.jira.ext.charting:timeinstatus":                                true,
	"com.atlassian.jira.ext.charting:firstresponsedate":                           true,
}

// extraField is a Jira field imported as a custom field.
type extraField struct {
	id, name string
	// typ is empty for a field Paca has no type for: its values are counted
	// in the report.
	typ taskdom.FieldType
	// withTime: the values are dates with a time, which is dropped.
	withTime bool
}

// extraFields picks the fields to import as custom fields, in Jira's order
// after the system ones. used are the custom fields a task has a place for.
func extraFields(fields []atlassian.Field, used fieldIDs) []extraField {
	names := map[string]string{}
	for _, f := range fields {
		names[f.ID] = strings.TrimSpace(f.Name)
	}
	var out []extraField
	for _, sf := range systemFields {
		name := names[sf.id]
		if name == "" {
			name = sf.name
		}
		out = append(out, extraField{id: sf.id, name: name, typ: sf.typ})
	}
	for _, f := range fields {
		if !f.Custom || f.Schema == nil || ignoredFieldTypes[f.Schema.Custom] ||
			f.ID == used.sprint || f.ID == used.startDate || slices.Contains(used.storyPoints, f.ID) {
			continue
		}
		name := names[f.ID]
		if name == "" {
			name = f.ID
		}
		out = append(out, extraField{id: f.ID, name: name, typ: fieldType(*f.Schema), withTime: f.Schema.Type == "datetime"})
	}
	return out
}

// fieldType is the type a Jira field gets here, "" when there is none.
func fieldType(s atlassian.FieldSchema) taskdom.FieldType {
	switch _, custom, _ := strings.Cut(s.Custom, ":"); custom {
	case "textarea":
		return taskdom.FieldTypeLongText
	case "url":
		return taskdom.FieldTypeURL
	}
	switch s.Type {
	case "number":
		return taskdom.FieldTypeNumber
	case "date", "datetime":
		return taskdom.FieldTypeDate
	case "string", "user", "group", "project":
		return taskdom.FieldTypeText
	case "option", "option-with-child", "version", "component", "priority", "resolution", "team":
		return taskdom.FieldTypeSelect
	case "array":
		switch s.Items {
		case "string", "option", "version", "component", "user", "group":
			return taskdom.FieldTypeMultiSelect
		}
	}
	return ""
}

// emptyValue reports whether Jira's value for a field says nothing.
func emptyValue(raw json.RawMessage) bool {
	switch strings.TrimSpace(string(raw)) {
	case "", "null", `""`, "[]", "{}", `"{}"`:
		return true
	}
	return false
}

// valueText is how a single value reads: a string as it is, and the name of
// an option, version, component, person, group or project. A cascading
// option reads "Parent / Child".
func valueText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var v struct {
		Value       string          `json:"value"`
		Name        string          `json:"name"`
		DisplayName string          `json:"displayName"`
		AccountID   string          `json:"accountId"`
		Child       json.RawMessage `json:"child"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	for _, s := range []string{v.Value, v.DisplayName, v.Name, v.AccountID} {
		if s = strings.TrimSpace(s); s != "" {
			if !emptyValue(v.Child) {
				if child := valueText(v.Child); child != "" {
					return s + " / " + child
				}
			}
			return s
		}
	}
	return ""
}

// isDocument reports whether a value is rich text.
func isDocument(raw json.RawMessage) bool {
	var v struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(raw, &v) == nil && v.Type == "doc"
}

// customFields are the import's custom fields as written so far.
type customFields struct {
	list []extraField
	defs map[string]*taskdom.CustomFieldDefinition // by Jira field id
	keys map[string]bool                           // the field keys in use
}

// loadFields picks the fields to import and reads the definitions earlier
// runs wrote for them.
func (r *run) loadFields(ctx context.Context, fields []atlassian.Field) error {
	r.custom = customFields{
		list: extraFields(fields, r.fields),
		defs: map[string]*taskdom.CustomFieldDefinition{},
		keys: map[string]bool{},
	}
	existing, err := r.s.schema.ListCustomFieldDefinitions(ctx, r.imp.ProjectID)
	if err != nil {
		return err
	}
	byID := make(map[uuid.UUID]*taskdom.CustomFieldDefinition, len(existing))
	for _, d := range existing {
		byID[d.ID] = d
		r.custom.keys[d.FieldKey] = true
	}
	items, err := r.s.repo.Items(ctx, r.imp.ID, importdom.ItemField)
	if err != nil {
		return err
	}
	for id, it := range items {
		if it.TargetID == nil {
			continue
		}
		// One deleted since is made again.
		if d, ok := byID[*it.TargetID]; ok {
			c := *d
			c.Options = slices.Clone(d.Options)
			r.custom.defs[id] = &c
		}
	}
	return nil
}

// addCustomFields sets the task's custom fields from the issue's. A field is
// created when the first issue with a value for it comes up, since Jira lists
// every field of the site, most of them unused in this project.
func (r *run) addCustomFields(b *importdom.Batch, t *taskdom.Task, iss *atlassian.Issue) error {
	for _, f := range r.custom.list {
		raw := iss.Raw[f.id]
		if emptyValue(raw) {
			continue
		}
		value, err := r.fieldValue(f, raw, iss.Key)
		if err != nil {
			return err
		}
		if value == nil {
			r.notes.add(importdom.NoteFieldSkipped, f.name, 1)
			continue
		}
		def := r.definition(b, f)
		t.CustomFields[def.FieldKey] = value
		switch v := value.(type) {
		case string:
			if f.typ == taskdom.FieldTypeSelect {
				r.addOptions(b, def, v)
			}
		case []string:
			r.addOptions(b, def, v...)
		}
	}
	return nil
}

// fieldValue is a field's value as Paca stores it, nil when it can't be
// kept.
func (r *run) fieldValue(f extraField, raw json.RawMessage, key string) (any, error) {
	switch f.typ {
	case taskdom.FieldTypeNumber:
		var n float64
		if json.Unmarshal(raw, &n) == nil {
			return n, nil
		}
	case taskdom.FieldTypeDate:
		var at atlassian.Time
		if json.Unmarshal(raw, &at) == nil && !at.IsZero() {
			if f.withTime {
				r.notes.add(importdom.NoteFieldSimplified, f.name, 1)
			}
			// The day as Jira shows it, in the form the web app stores.
			return at.Format(time.DateOnly) + "T00:00:00Z", nil
		}
	case taskdom.FieldTypeMultiSelect:
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) != nil {
			return nil, nil
		}
		var out []string
		for _, item := range list {
			if s := valueText(item); s != "" && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	case taskdom.FieldTypeText, taskdom.FieldTypeLongText, taskdom.FieldTypeURL, taskdom.FieldTypeSelect:
		if isDocument(raw) {
			return r.documentText(f, raw, key)
		}
		if s := valueText(raw); s != "" {
			return s, nil
		}
	case taskdom.FieldTypeBoolean:
	}
	return nil, nil
}

// documentText is a rich text field's value as Markdown, since a custom
// field holds plain text only.
func (r *run) documentText(f extraField, raw json.RawMessage, key string) (any, error) {
	res, err := adf.Convert(raw, adf.Options{SourceURL: "https://" + r.site + "/browse/" + key})
	if errors.Is(err, adf.ErrNotDocument) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("field %s: %w", f.id, err)
	}
	md := strings.TrimSpace(docdom.BodyMarkdown(res.Blocks, ""))
	if md == "" {
		return nil, nil
	}
	if len(res.Issues) > 0 || letters(md) != letters(docdom.ContentText(res.Blocks)) {
		r.notes.add(importdom.NoteFieldSimplified, f.name, 1)
	}
	return md, nil
}

// letters is a text without its spacing and Markdown's escapes, to tell
// whether two differ in more than those.
func letters(s string) string {
	return strings.Map(func(c rune) rune {
		if c == '\\' || unicode.IsSpace(c) {
			return -1
		}
		return c
	}, s)
}

// definition is the field's definition, added to the batch the first time.
func (r *run) definition(b *importdom.Batch, f extraField) *taskdom.CustomFieldDefinition {
	if d, ok := r.custom.defs[f.id]; ok {
		return d
	}
	now := r.s.now()
	d := &taskdom.CustomFieldDefinition{
		ID: uuid.New(), ProjectID: r.imp.ProjectID, FieldKey: r.custom.newKey(f), DisplayName: f.name, FieldType: f.typ,
		Rows: taskdom.DefaultLongTextRows, CreatedAt: now, UpdatedAt: now,
	}
	r.custom.defs[f.id] = d
	b.Fields = append(b.Fields, d)
	b.FieldItems = append(b.FieldItems, importdom.Item{
		Kind: importdom.ItemField, SourceID: f.id, TargetID: &d.ID, SourceKey: f.name, Done: true,
	})
	r.progress.Fields++
	return d
}

// addOptions adds the values a select field doesn't offer yet.
func (r *run) addOptions(b *importdom.Batch, d *taskdom.CustomFieldDefinition, values ...string) {
	for _, v := range values {
		if slices.ContainsFunc(d.Options, func(o taskdom.CustomFieldOption) bool { return o.Value == v }) {
			continue
		}
		o := taskdom.CustomFieldOption{Value: v}
		d.Options = append(d.Options, o)
		if slices.Contains(b.Fields, d) {
			continue // written with the field
		}
		if b.FieldOptions == nil {
			b.FieldOptions = map[uuid.UUID][]taskdom.CustomFieldOption{}
		}
		b.FieldOptions[d.ID] = append(b.FieldOptions[d.ID], o)
	}
}

// maxFieldKey is how long a field key the web app makes gets.
const maxFieldKey = 64

// newKey makes a key from the field's name the way the web app does, or from
// its Jira id when the name has no Latin letters or digits.
func (c *customFields) newKey(f extraField) string {
	base := fieldKey(f.name)
	if strings.Trim(base, "_") == "" {
		base = fieldKey(f.id)
	}
	key := base
	for n := 2; c.keys[key]; n++ {
		suffix := fmt.Sprintf("_%d", n)
		key = base[:min(len(base), maxFieldKey-len(suffix))] + suffix
	}
	c.keys[key] = true
	return key
}

func fieldKey(name string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(name) {
		switch {
		case unicode.IsSpace(c):
			c = '_'
		case (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_':
			continue
		}
		if c == '_' && strings.HasSuffix(b.String(), "_") {
			continue
		}
		b.WriteRune(c)
	}
	s := b.String()
	return s[:min(len(s), maxFieldKey)]
}

// noteLeftOut counts what an issue has that Paca has no place for.
func (r *run) noteLeftOut(iss *atlassian.Issue) {
	var (
		worklog  struct{ Total int }
		watches  struct{ WatchCount int }
		votes    struct{ Votes int }
		access   struct{ IssueRestrictions map[string]json.RawMessage }
		seconds  float64
		hasTimes bool
	)
	// A value in another form counts as none.
	read := func(id string, v any) { _ = json.Unmarshal(iss.Raw[id], v) }
	read("worklog", &worklog)
	read("watches", &watches)
	read("votes", &votes)
	read("issuerestriction", &access)
	for _, id := range []string{"timeoriginalestimate", "timeestimate", "timespent"} {
		seconds = 0
		read(id, &seconds)
		hasTimes = hasTimes || seconds > 0
	}
	if !emptyValue(iss.Raw["security"]) || len(access.IssueRestrictions) > 0 {
		r.notes.add(importdom.NoteSecurityDropped, valueText(iss.Raw["security"]), 1)
	}
	if hasTimes || worklog.Total > 0 {
		r.notes.add(importdom.NoteTimeTracking, "", 1)
	}
	if watches.WatchCount > 0 {
		r.notes.add(importdom.NoteWatchers, "", 1)
	}
	if votes.Votes > 0 {
		r.notes.add(importdom.NoteVotes, "", 1)
	}
}
