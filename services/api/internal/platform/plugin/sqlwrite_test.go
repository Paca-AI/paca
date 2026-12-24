package plugin

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestExplainNodeWriteTargets(t *testing.T) {
	const plan = `{
		"Node Type": "ModifyTable", "Schema": "plugin_data_a", "Relation Name": "own",
		"Plans": [
			{"Node Type": "ModifyTable", "Schema": "public", "Relation Name": "projects",
			 "Plans": [{"Node Type": "Seq Scan", "Schema": "public", "Relation Name": "projects"}]},
			{"Node Type": "ModifyTable",
			 "Target Tables": [{"Schema": "public", "Relation Name": "tasks_1"}]},
			{"Node Type": "Seq Scan", "Schema": "public", "Relation Name": "users"}
		]
	}`
	var node explainNode
	if err := json.Unmarshal([]byte(plan), &node); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	want := []explainTarget{
		{Schema: "plugin_data_a", RelationName: "own"},
		{Schema: "public", RelationName: "projects"},
		{Schema: "public", RelationName: "tasks_1"},
	}
	if got := node.writeTargets(); !slices.Equal(got, want) {
		t.Fatalf("writeTargets() = %v, want %v (tables only read must not be listed)", got, want)
	}
}

func TestValidatePluginSQL_CoreWritingFunctions(t *testing.T) {
	for _, sql := range []string{
		"SELECT next_doc_seq($1)",
		`SELECT public."file_ensure_project_folders"($1)`,
		"SELECT * FROM file_classify($1)",
		"SELECT setval('some_seq', 1)",
	} {
		if _, err := validatePluginSQL(sql, sqlModeQuery); err == nil {
			t.Errorf("%q was allowed", sql)
		}
	}
}
