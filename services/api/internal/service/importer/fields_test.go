package importsvc

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	importdom "github.com/Paca-AI/api/internal/domain/importer"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/atlassian"
)

const jiraFieldTypes = "com.atlassian.jira.plugin.system.customfieldtypes:"

// customField is a Jira custom field as /field lists it.
func customField(id, name, typ, items, custom string) atlassian.Field {
	return atlassian.Field{ID: id, Name: name, Custom: true, Schema: &atlassian.FieldSchema{Type: typ, Items: items, Custom: custom}}
}

// fieldsProject is a Jira project with a field of every kind, and one issue
// for each set of raw values.
func (h *harness) fieldsProject(issues ...map[string]string) {
	h.bigProject(len(issues))
	h.jira.fields = append(h.jira.fields,
		atlassian.Field{ID: "components", Name: "Components"},
		atlassian.Field{ID: "fixVersions", Name: "Fix versions"},
		customField("cf_1", "Customer", "string", "", jiraFieldTypes+"textfield"),
		customField("cf_2", "Notes", "string", "", jiraFieldTypes+"textarea"),
		customField("cf_3", "Spec", "string", "", jiraFieldTypes+"url"),
		customField("cf_4", "Budget", "number", "", jiraFieldTypes+"float"),
		customField("cf_5", "Go live", "date", "", jiraFieldTypes+"datepicker"),
		customField("cf_6", "Outage start", "datetime", "", jiraFieldTypes+"datetime"),
		customField("cf_7", "Severity", "option", "", jiraFieldTypes+"select"),
		customField("cf_8", "Region", "option-with-child", "", jiraFieldTypes+"cascadingselect"),
		customField("cf_9", "Platforms", "array", "option", jiraFieldTypes+"multicheckboxes"),
		customField("cf_10", "Reviewers", "array", "user", jiraFieldTypes+"multiuserpicker"),
		customField("cf_11", "Customer", "string", "", jiraFieldTypes+"textfield"),
		customField("cf_12", "Время", "string", "", jiraFieldTypes+"textfield"),
		customField("cf_13", "SLA", "sd-servicelevelagreement", "", "com.atlassian.servicedesk:sd-sla-field"),
		customField("cf_14", "Rank", "any", "", "com.pyxis.greenhopper.jira:gh-lexo-rank"),
		customField("cf_15", "Never used", "string", "", jiraFieldTypes+"textfield"),
	)
	for i, raw := range issues {
		for id, v := range raw {
			h.jira.issues[i].Raw[id] = json.RawMessage(v)
		}
	}
}

func (h *harness) field(t *testing.T, key string) *taskdom.CustomFieldDefinition {
	t.Helper()
	for _, d := range h.store.fields {
		if d.FieldKey == key {
			return d
		}
	}
	t.Fatalf("no field %q", key)
	return nil
}

func optionValues(d *taskdom.CustomFieldDefinition) []string {
	var out []string
	for _, o := range d.Options {
		out = append(out, o.Value)
	}
	return out
}

func reportNotes(imp *importdom.ProjectImport) map[string]int {
	out := map[string]int{}
	for _, n := range imp.Report.Notes {
		out[string(n.Code)+"/"+n.Detail] = n.Count
	}
	return out
}

func TestImportJira_CustomFields(t *testing.T) {
	h := newHarness()
	h.fieldsProject(
		map[string]string{
			"components":  `[{"id":"1","name":"API"},{"id":"2","name":"Web"}]`,
			"fixVersions": `[{"id":"9","name":"1.4","released":true}]`,
			"versions":    `[]`,
			"resolution":  `{"id":"1","name":"Won't Do"}`,
			"environment": string(doc(para(text("Prod, "), `{"type":"text","text":"eu","marks":[{"type":"strong"}]}`))),
			"cf_1":        `" Acme "`,
			"cf_2":        string(doc(para(text("First_line")), para(text("Second")))),
			"cf_3":        `"https://example.com/spec"`,
			"cf_4":        `12.5`,
			"cf_5":        `"2025-03-01"`,
			"cf_6":        `"2025-03-01T01:30:00.000+0200"`,
			"cf_7":        `{"id":"1","value":"High"}`,
			"cf_8":        `{"id":"1","value":"EMEA","child":{"id":"2","value":"Romania"}}`,
			"cf_9":        `[{"value":"iOS"},{"value":"Android"},{"value":"iOS"}]`,
			"cf_10":       `[{"accountId":"acc-cy","displayName":"Cy Twombly"}]`,
			"cf_11":       `"Other"`,
			"cf_12":       `"x"`,
			"cf_13":       `{"name":"Time to resolution"}`,
			"cf_14":       `"0|i0001:"`,
			"cf_15":       `null`,
		},
		map[string]string{
			"components": `[{"id":"3","name":"Docs"}]`,
			"cf_7":       `{"id":"2","value":"Low"}`,
			"cf_4":       `"not a number"`,
			"cf_13":      `{"name":"Time to resolution"}`,
		},
	)
	imp := h.start(t, importdom.Options{})
	if err := h.svc.Execute(context.Background(), imp.ID); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	want := map[string]any{
		"components":   []string{"API", "Web"},
		"fix_versions": []string{"1.4"},
		"resolution":   "Won't Do",
		"environment":  "Prod, **eu**",
		"customer":     "Acme",
		"notes":        "First_line\n\nSecond",
		"spec":         "https://example.com/spec",
		"budget":       12.5,
		"go_live":      "2025-03-01T00:00:00Z",
		"outage_start": "2025-03-01T00:00:00Z",
		"severity":     "High",
		"region":       "EMEA / Romania",
		"platforms":    []string{"iOS", "Android"},
		"reviewers":    []string{"Cy Twombly"},
		"customer_2":   "Other",
		"cf_12":        "x",
	}
	got := h.taskByNumber(t, 1).CustomFields
	for k, v := range want {
		if !reflect.DeepEqual(got[k], v) {
			t.Errorf("%s = %#v, want %#v", k, got[k], v)
		}
	}
	if len(got) != len(want) || len(h.store.fields) != len(want) {
		t.Errorf("%d values in %d fields, want %d: only fields with a value are created: %v", len(got), len(h.store.fields), len(want), got)
	}
	for key, typ := range map[string]taskdom.FieldType{
		"components": taskdom.FieldTypeMultiSelect, "resolution": taskdom.FieldTypeSelect, "environment": taskdom.FieldTypeLongText,
		"customer": taskdom.FieldTypeText, "notes": taskdom.FieldTypeLongText, "spec": taskdom.FieldTypeURL, "budget": taskdom.FieldTypeNumber,
		"go_live": taskdom.FieldTypeDate, "severity": taskdom.FieldTypeSelect, "platforms": taskdom.FieldTypeMultiSelect,
	} {
		if d := h.field(t, key); d.FieldType != typ || d.ProjectID != imp.ProjectID {
			t.Errorf("%s = %+v, want type %s", key, d, typ)
		}
	}
	if d := h.field(t, "components"); d.DisplayName != "Components" || !slices.Equal(optionValues(d), []string{"API", "Web", "Docs"}) {
		t.Errorf("components = %+v", d)
	}
	if got := optionValues(h.field(t, "severity")); !slices.Equal(got, []string{"High", "Low"}) {
		t.Errorf("severity options = %v", got)
	}
	done := h.mustGet(t, imp.ID)
	if done.Progress.Fields != len(want) {
		t.Errorf("progress.fields = %d, want %d", done.Progress.Fields, len(want))
	}
	notes := reportNotes(done)
	for key, n := range map[string]int{
		"field_skipped/SLA": 2, "field_skipped/Budget": 1, "field_simplified/Outage start": 1, "field_simplified/Environment": 1,
		"field_simplified/Notes": 0, "field_skipped/Rank": 0,
	} {
		if notes[key] != n {
			t.Errorf("note %s = %d, want %d (all: %v)", key, notes[key], n, notes)
		}
	}
	if h.store.forgotten != 2 {
		t.Errorf("schema cache cleared %d times, want 2: after the statuses and after the batch", h.store.forgotten)
	}
}

// A later batch adds options to a field an earlier one wrote, also when the
// import stopped in between.
func TestImportJira_CustomFieldsResume(t *testing.T) {
	h := newHarness()
	issues := make([]map[string]string, 2*issuesPerBatch+1)
	for i := range issues {
		issues[i] = map[string]string{"cf_7": fmt.Sprintf(`{"value":"Batch %d"}`, i/issuesPerBatch)}
	}
	h.fieldsProject(issues...)
	h.store.failBatch = 2
	imp := h.start(t, importdom.Options{})
	if err := h.svc.Execute(context.Background(), imp.ID); err == nil {
		t.Fatal("Execute succeeded, want the second batch to fail")
	}
	if ok, err := h.store.Retry(context.Background(), imp.ID); err != nil || !ok {
		t.Fatalf("Retry = %v, %v", ok, err)
	}
	if err := h.svc.Execute(context.Background(), imp.ID); err != nil {
		t.Fatalf("Execute again: %v", err)
	}
	if len(h.store.fields) != 1 {
		t.Fatalf("%d fields, want 1", len(h.store.fields))
	}
	if got := optionValues(h.store.fields[0]); !slices.Equal(got, []string{"Batch 0", "Batch 1", "Batch 2"}) {
		t.Errorf("options = %v", got)
	}
	if got := h.mustGet(t, imp.ID).Progress.Fields; got != 1 {
		t.Errorf("progress.fields = %d, want 1", got)
	}
}

func TestImportJira_ReportsWhatIsLeftOut(t *testing.T) {
	h := newHarness()
	h.fieldsProject(
		map[string]string{
			"worklog":          `{"total":3,"worklogs":[]}`,
			"timespent":        `3600`,
			"watches":          `{"watchCount":2,"isWatching":false}`,
			"votes":            `{"votes":1,"hasVoted":false}`,
			"security":         `{"id":"1","name":"Staff only"}`,
			"issuerestriction": `{"issuerestrictions":{},"shouldDisplay":false}`,
		},
		map[string]string{
			"worklog":              `{"total":0,"worklogs":[]}`,
			"timeoriginalestimate": `7200`,
			"watches":              `{"watchCount":0,"isWatching":false}`,
			"votes":                `{"votes":0,"hasVoted":false}`,
			"security":             `null`,
			"issuerestriction":     `{"issuerestrictions":{"projectrole":[{"id":"1"}]},"shouldDisplay":true}`,
		},
		map[string]string{"timeestimate": `0`, "timespent": `null`, "watches": `"odd"`},
	)
	imp := h.start(t, importdom.Options{})
	if err := h.svc.Execute(context.Background(), imp.ID); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	notes := reportNotes(h.mustGet(t, imp.ID))
	want := map[string]int{
		"time_tracking_skipped/": 2, "watchers_skipped/": 1, "votes_skipped/": 1,
		"security_dropped/Staff only": 1, "security_dropped/": 1,
	}
	if !reflect.DeepEqual(notes, want) {
		t.Errorf("notes = %v, want %v", notes, want)
	}
}

func TestFieldKey(t *testing.T) {
	c := customFields{keys: map[string]bool{"team": true, "team_2": true}}
	long := strings.Repeat("a", 70)
	for _, tc := range []struct{ name, want string }{
		{"Team", "team_3"}, {"Due  By (est.)", "due_by_est"}, {"Größe", "gre"}, {"名前", "customfield_1"},
		{long, strings.Repeat("a", 64)}, {long, strings.Repeat("a", 62) + "_2"},
	} {
		if got := c.newKey(extraField{id: "customfield_1", name: tc.name}); got != tc.want {
			t.Errorf("newKey(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}
