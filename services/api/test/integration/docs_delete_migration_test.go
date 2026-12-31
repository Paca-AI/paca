package integration_test

import (
	"io/fs"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/bootstrap/defaultroles"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/platform/database"
	"github.com/Paca-AI/api/migrations"
)

const docsDeleteMigrationFile = "000125_add_docs_delete_action.sql"

// Splitting docs:delete out of docs:write leaves deleting to project admins:
// the built-in Editor and Analyst roles lose it, every other role keeps what
// it allowed, and nothing that was denied is opened.
func TestDocsDeleteMigration(t *testing.T) {
	db := newMigrationTestDB(t)
	if err := database.RunMigrationsFS(db, migrationsBefore(t, docsDeleteMigrationFile)); err != nil {
		t.Fatalf("migrate to the version before: %v", err)
	}
	sqlText, err := fs.ReadFile(migrations.FS, docsDeleteMigrationFile)
	if err != nil {
		t.Fatal(err)
	}

	project, custom := uuid.New(), uuid.New()
	p, c := "project/"+project.String(), "project/"+custom.String()
	mustExec(t, db, `INSERT INTO projects (id, name) VALUES ($1, 'P'), ($2, 'C')`, project, custom)
	insert := func(name string, project any, policy string) {
		mustExec(t, db, `INSERT INTO roles (name, project_id, policy) VALUES ($1, $2, $3::jsonb)`, name, project, policy)
	}
	for _, r := range defaultroles.Instantiate(project) {
		insert(r.Name, project, string(r.Policy))
	}
	statements := func(s string) string { return `{"version":"2026-10-01","statements":[` + s + `]}` }
	insert("Writer", project, statements(`{"effect":"Allow","actions":["docs:read","docs:write"],"resources":["`+p+`/*"]}`))
	insert("OneFolder", project, statements(`{"effect":"Allow","actions":["docs:write"],"resources":["`+p+`/doc/*"],
		"conditions":{"In":{"doc.ancestor_folder_ids":["f1"]}}}`))
	insert("Frozen", project, statements(`{"effect":"Allow","actions":["docs:*"],"resources":["`+p+`/*"]},
		{"effect":"Deny","actions":["docs:write"],"resources":["`+p+`/doc/d1"]}`))
	insert("Reader", project, statements(`{"effect":"Allow","actions":["docs:read"],"resources":["`+p+`/*"]}`))
	insert("Workspace", nil, statements(`{"effect":"Allow","actions":["docs:write"],"resources":["project/*"]}`))
	// An Editor role an administrator gave every docs action, with an exception:
	// the exception must hold for deleting too.
	insert("Editor", custom, statements(`{"effect":"Allow","actions":["docs:*"],"resources":["`+c+`/*"]},
		{"effect":"Deny","actions":["docs:write"],"resources":["`+c+`/doc/d1"]}`))

	policyOf := func(name string, project any) *iam.Policy {
		t.Helper()
		var raw []byte
		if err := db.QueryRowContext(t.Context(), `SELECT policy FROM roles WHERE name = $1 AND project_id IS NOT DISTINCT FROM $2`, name, project).Scan(&raw); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		parsed, err := iam.ParsePolicy(raw)
		if err != nil {
			t.Fatalf("%s: stored policy does not parse: %v\n%s", name, err, raw)
		}
		return parsed
	}
	inF1 := map[string][]string{"doc.ancestor_folder_ids": {"f1"}}

	for run := 1; run <= 2; run++ {
		mustExec(t, db, string(sqlText))
		for _, tc := range []struct {
			role          string
			project       any
			resource      string
			attrs         map[string][]string
			write, remove bool
		}{
			{"Admin", project, p + "/doc/d1", nil, true, true},
			{"Editor", project, p + "/doc/d1", nil, true, false},
			{"Analyst", project, p + "/doc/d1", nil, true, false},
			{"Viewer", project, p + "/doc/d1", nil, false, false},
			{"Writer", project, p + "/doc/d1", nil, true, true},
			{"OneFolder", project, p + "/doc/d1", inF1, true, true},
			{"OneFolder", project, p + "/doc/d1", map[string][]string{"doc.ancestor_folder_ids": {"f2"}}, false, false},
			{"Frozen", project, p + "/doc/d1", nil, false, false},
			{"Frozen", project, p + "/doc/d2", nil, true, true},
			{"Reader", project, p + "/doc/d1", nil, false, false},
			{"Workspace", nil, p + "/doc/d1", nil, true, true},
			{"Editor", custom, c + "/doc/d1", nil, false, false},
			{"Editor", custom, c + "/doc/d2", nil, true, true},
		} {
			grant := []iam.Grant{{RoleID: "r", Policy: policyOf(tc.role, tc.project)}}
			for action, want := range map[string]bool{"docs:write": tc.write, "docs:delete": tc.remove} {
				if got := iam.Evaluate(grant, iam.Request{Action: action, Resource: tc.resource, Attrs: tc.attrs}).Allowed; got != want {
					t.Errorf("run %d: %s %s on %s with %v = %v, want %v", run, tc.role, action, tc.resource, tc.attrs, got, want)
				}
			}
		}
	}
}
