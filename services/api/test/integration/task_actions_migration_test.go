package integration_test

import (
	"encoding/json"
	"io/fs"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/bootstrap/defaultroles"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/platform/database"
	"github.com/Paca-AI/api/migrations"
)

const splitTaskActionsMigrationFile = "000112_split_task_delete_and_comment_actions.sql"

// Splitting tasks:delete and tasks:comment out of tasks:write must not change
// what any existing role allows: after the migration both new actions are
// decided exactly as tasks:write is, Deny statements and conditions included.
func TestSplitTaskActionsMigrationKeepsAccess(t *testing.T) {
	db := newMigrationTestDB(t)
	if err := database.RunMigrationsFS(db, migrationsBefore(t, splitTaskActionsMigrationFile)); err != nil {
		t.Fatalf("migrate to the version before: %v", err)
	}
	sqlText, err := fs.ReadFile(migrations.FS, splitTaskActionsMigrationFile)
	if err != nil {
		t.Fatal(err)
	}

	project := uuid.New()
	p := "project/" + project.String()
	mustExec(t, db, `INSERT INTO projects (id, name) VALUES ($1, 'P')`, project)
	roles := map[string]struct {
		project any
		policy  string
	}{
		"Writer": {project, `{"version":"2026-10-01","statements":[
			{"sid":"Work","effect":"Allow","actions":["tasks:read","tasks:write","views:read"],"resources":["` + p + `/*"]}]}`},
		"DenyOne": {project, `{"version":"2026-10-01","statements":[
			{"effect":"Allow","actions":["tasks:write"],"resources":["` + p + `/*"]},
			{"sid":"Frozen","effect":"Deny","actions":["tasks:write"],"resources":["` + p + `/task/frozen"]}]}`},
		"Conditioned": {project, `{"version":"2026-10-01","statements":[
			{"effect":"Allow","actions":["tasks:write"],"resources":["` + p + `/task/*"],
			 "conditions":{"In":{"task.status_category":["backlog"]}}}]}`},
		"Wildcard": {project, `{"version":"2026-10-01","statements":[{"effect":"Allow","actions":["tasks:*"],"resources":["` + p + `/*"]}]}`},
		"WildcardDeny": {project, `{"version":"2026-10-01","statements":[
			{"effect":"Allow","actions":["tasks:*"],"resources":["` + p + `/*"]},
			{"effect":"Deny","actions":["tasks:write"],"resources":["` + p + `/*"]}]}`},
		"Reader":    {project, `{"version":"2026-10-01","statements":[{"effect":"Allow","actions":["tasks:read"],"resources":["` + p + `/*"]}]}`},
		"Workspace": {nil, `{"version":"2026-10-01","statements":[{"effect":"Allow","actions":["tasks:write"],"resources":["project/*"]}]}`},
	}
	for name, r := range roles {
		mustExec(t, db, `INSERT INTO roles (name, project_id, policy) VALUES ($1, $2, $3::jsonb)`, name, r.project, r.policy)
	}
	policyOf := func(name string) (string, *iam.Policy) {
		t.Helper()
		var raw []byte
		if err := db.QueryRowContext(t.Context(), `SELECT policy FROM roles WHERE name = $1`, name).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		parsed, err := iam.ParsePolicy(raw)
		if err != nil {
			t.Fatalf("%s: stored policy does not parse: %v\n%s", name, err, raw)
		}
		return string(raw), parsed
	}
	resources := []string{p, p + "/task/t1", p + "/task/frozen", "project/" + uuid.NewString() + "/task/t1"}
	attrs := []map[string][]string{nil, {"task.status_category": {"backlog"}}, {"task.status_category": {"done"}}}
	allowed := func(policy *iam.Policy, action, resource string, a map[string][]string) bool {
		return iam.Evaluate([]iam.Grant{{RoleID: "r", Policy: policy}}, iam.Request{Action: action, Resource: resource, Attrs: a}).Allowed
	}

	before := map[string]*iam.Policy{}
	for name := range roles {
		_, before[name] = policyOf(name)
	}
	var first map[string]string
	for run := 1; run <= 2; run++ {
		if _, err := db.ExecContext(t.Context(), string(sqlText)); err != nil {
			t.Fatalf("run %d: apply %s: %v", run, splitTaskActionsMigrationFile, err)
		}
		stored := map[string]string{}
		for name := range roles {
			raw, after := policyOf(name)
			stored[name] = raw
			for _, res := range resources {
				for _, a := range attrs {
					want := allowed(before[name], "tasks:write", res, a)
					for _, action := range []string{"tasks:write", "tasks:delete", "tasks:comment"} {
						if got := allowed(after, action, res, a); got != want {
							t.Errorf("run %d: %s %s on %s with %v = %v, want %v", run, name, action, res, a, got, want)
						}
					}
				}
			}
		}
		if run == 1 {
			first = stored
		} else if !reflect.DeepEqual(stored, first) {
			t.Errorf("a second run changed the policies:\n got  %v\n want %v", stored, first)
		}
	}
	if raw, _ := policyOf("Reader"); raw == "" || allowed(before["Reader"], "tasks:write", p+"/task/t1", nil) {
		t.Error("the Reader fixture must not hold tasks:write")
	}
}

// A project created before the split ends with the same task grants as one
// created after it, so the shipped templates and the migration cannot drift.
func TestSplitTaskActionsMigrationMatchesTemplates(t *testing.T) {
	db := newMigrationTestDB(t)
	if err := database.RunMigrationsFS(db, migrationsBefore(t, splitTaskActionsMigrationFile)); err != nil {
		t.Fatal(err)
	}
	sqlText, err := fs.ReadFile(migrations.FS, splitTaskActionsMigrationFile)
	if err != nil {
		t.Fatal(err)
	}
	project := uuid.New()
	mustExec(t, db, `INSERT INTO projects (id, name) VALUES ($1, 'P')`, project)
	newActions := map[string]bool{"tasks:delete": true, "tasks:comment": true}
	for _, r := range defaultroles.Instantiate(project) {
		// What this role looked like before the split.
		var old map[string]any
		if err := json.Unmarshal(r.Policy, &old); err != nil {
			t.Fatal(err)
		}
		for _, s := range old["statements"].([]any) {
			st := s.(map[string]any)
			var kept []any
			for _, a := range st["actions"].([]any) {
				if !newActions[a.(string)] {
					kept = append(kept, a)
				}
			}
			st["actions"] = kept
		}
		raw, err := json.Marshal(old)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, db, `INSERT INTO roles (name, project_id, policy) VALUES ($1, $2, $3::jsonb)`, r.Name, project, string(raw))
	}
	mustExec(t, db, string(sqlText))
	for _, r := range defaultroles.Instantiate(project) {
		var raw []byte
		if err := db.QueryRowContext(t.Context(), `SELECT policy FROM roles WHERE name = $1 AND project_id = $2`, r.Name, project).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var got, want any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(r.Policy, &want); err != nil {
			t.Fatal(err)
		}
		normalizePolicy(got)
		normalizePolicy(want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s after the migration differs from the template:\n got  %s\n want %s", r.Name, raw, r.Policy)
		}
	}
}
