package integration_test

import (
	"encoding/json"
	"io/fs"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/bootstrap/defaultroles"
	roledom "github.com/Paca-AI/api/internal/domain/role"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/platform/database"
	"github.com/Paca-AI/api/migrations"
)

const globalChatMigrationFile = "000115_global_chat_permission.sql"

// Global agent chat was open to every signed-in account. After the migration
// every workspace role allows it, except project-role templates, which must
// stay templates.
func TestGlobalChatPermissionMigration(t *testing.T) {
	db := newMigrationTestDB(t)
	if err := database.RunMigrationsFS(db, migrationsBefore(t, globalChatMigrationFile)); err != nil {
		t.Fatalf("migrate to the version before: %v", err)
	}
	sqlText, err := fs.ReadFile(migrations.FS, globalChatMigrationFile)
	if err != nil {
		t.Fatal(err)
	}
	doc := func(statements string) string { return `{"version":"2026-10-01","statements":` + statements + `}` }
	project := uuid.New()
	mustExec(t, db, `INSERT INTO projects (id, name) VALUES ($1, 'P')`, project)

	const (
		gains     = "gains the statement"
		untouched = "is left alone"
	)
	const chat = `"actions":["conversations:read","conversations:write"]`
	roles := map[string]struct {
		project any
		policy  string
		want    string
	}{
		"Custom":            {nil, doc(`[{"effect":"Allow","actions":["users:read"],"resources":["user/*"]}]`), gains},
		"Empty":             {nil, doc(`[]`), gains},
		"NullStatements":    {nil, doc(`null`), gains},
		"NoStatements":      {nil, `{"version":"2026-10-01"}`, gains},
		"SpecificProject":   {nil, doc(`[{"effect":"Allow","actions":["tasks:read"],"resources":["project/` + project.String() + `/*"]}]`), gains},
		"TemplatePlusUsers": {nil, doc(`[{"effect":"Allow","actions":["*"],"resources":["project/*","user/*"]}]`), gains},
		"NoResources": {nil, doc(`[{"effect":"Allow","actions":["tasks:read"],"resources":["project/*"]},
			{"effect":"Allow","actions":["tasks:read"],"resources":[]}]`), gains},
		"ReadOnly": {nil, doc(`[{"effect":"Allow","actions":["conversations:read"],"resources":["agent/*"]}]`), gains},
		"Conditioned": {nil, doc(`[{"effect":"Allow","actions":["*"],"resources":["agent/*"],
			"conditions":{"StringEquals":{"agent.environment_id":"e"}}}]`), gains},
		"OneAgent": {nil, doc(`[{"effect":"Allow",` + chat + `,"resources":["agent/a1"]}]`), gains},
		"Denied":   {nil, doc(`[{"effect":"Deny",` + chat + `,"resources":["agent/*"]}]`), gains},

		"Star":         {nil, doc(`[{"effect":"Allow","actions":["*"],"resources":["*"]}]`), untouched},
		"StarOnAgents": {nil, doc(`[{"effect":"Allow","actions":["*"],"resources":["agent","agent/*"]}]`), untouched},
		"DomainStar":   {nil, doc(`[{"effect":"Allow","actions":["conversations:*"],"resources":["agent/*"],"conditions":{}}]`), untouched},
		"SplitStatements": {nil, doc(`[{"effect":"Allow","actions":["conversations:read"],"resources":["agent/*"]},
			{"effect":"Allow","actions":["conversations:write"],"resources":["*"]}]`), untouched},
		"Template": {nil, doc(`[{"effect":"Allow","actions":["*"],"resources":["project/*"]}]`), untouched},
		"TemplateOfKinds": {nil, doc(`[{"effect":"Allow","actions":["tasks:read"],"resources":["project/*/task/*"]},
			{"effect":"Deny","actions":["docs:read"],"resources":["project/*","project/*/doc/*"]}]`), untouched},
		"ProjectRole":      {project, doc(`[{"effect":"Allow","actions":["*"],"resources":["project/` + project.String() + `/*"]}]`), untouched},
		"ProjectRoleEmpty": {project, doc(`[]`), untouched},
	}
	for name, r := range roles {
		mustExec(t, db, `INSERT INTO roles (name, project_id, policy) VALUES ($1, $2, $3::jsonb)`, name, r.project, r.policy)
	}
	rawOf := func(name string) []byte {
		t.Helper()
		var raw []byte
		if err := db.QueryRowContext(t.Context(), `SELECT policy FROM roles WHERE name = $1`, name).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	parse := func(name string) *iam.Policy {
		t.Helper()
		p, err := iam.ParsePolicy(rawOf(name))
		if err != nil {
			t.Fatalf("%s: stored policy does not parse: %v", name, err)
		}
		return p
	}

	before, wasTemplate := map[string]*iam.Policy{}, map[string]bool{}
	for name := range roles {
		before[name], wasTemplate[name] = parse(name), roledom.PolicyIsProjectTemplate(rawOf(name))
	}
	statement := iam.Statement{
		Sid: "ChatWithGlobalAgents", Effect: iam.EffectAllow,
		Actions: []string{"conversations:read", "conversations:write"}, Resources: []string{"agent", "agent/*"},
	}
	for run := 1; run <= 2; run++ {
		mustExec(t, db, string(sqlText))
		for name, r := range roles {
			after := parse(name)
			want := before[name].Statements
			if r.want == gains {
				want = append(slices.Clone(want), statement)
			}
			if !reflect.DeepEqual(after.Statements, want) {
				t.Errorf("run %d: %s %s, got %+v", run, name, r.want, after.Statements)
			}
			if after.Version != before[name].Version {
				t.Errorf("run %d: %s version = %q", run, name, after.Version)
			}
			if got := roledom.PolicyIsProjectTemplate(rawOf(name)); got != wasTemplate[name] {
				t.Errorf("run %d: %s is a project template = %v, want %v", run, name, got, wasTemplate[name])
			}
			// The point of it: whoever holds the role may still chat.
			if r.project != nil || wasTemplate[name] || name == "Denied" {
				continue
			}
			for _, action := range statement.Actions {
				if !iam.Evaluate([]iam.Grant{{RoleID: "r", Policy: after}}, iam.Request{Action: action, Resource: "agent/" + uuid.NewString()}).Allowed {
					t.Errorf("run %d: %s does not allow %s on a global agent", run, name, action)
				}
			}
		}
	}
}

// An installation created before the permission ends with the shipped USER
// policy, so the migration and the seed cannot drift; ADMIN and SUPER_ADMIN
// cover global chat already and are not touched.
func TestGlobalChatPermissionMigrationMatchesShippedRoles(t *testing.T) {
	db := newMigrationTestDB(t)
	if err := database.RunMigrationsFS(db, migrationsBefore(t, globalChatMigrationFile)); err != nil {
		t.Fatal(err)
	}
	sqlText, err := fs.ReadFile(migrations.FS, globalChatMigrationFile)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `DELETE FROM role_attachments`)
	mustExec(t, db, `DELETE FROM roles`)
	for _, r := range defaultroles.Platform() {
		// What the role looked like before the permission.
		var old map[string]any
		if err := json.Unmarshal(r.Policy, &old); err != nil {
			t.Fatal(err)
		}
		old["statements"] = slices.DeleteFunc(old["statements"].([]any), func(s any) bool {
			return s.(map[string]any)["sid"] == "ChatWithGlobalAgents"
		})
		raw, err := json.Marshal(old)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, db, `INSERT INTO roles (name, policy) VALUES ($1, $2::jsonb)`, r.Name, string(raw))
	}
	mustExec(t, db, string(sqlText))
	for _, r := range defaultroles.Platform() {
		var raw []byte
		if err := db.QueryRowContext(t.Context(), `SELECT policy FROM roles WHERE name = $1`, r.Name).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var got, want any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(r.Policy, &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s after the migration differs from the shipped policy:\n got  %s\n want %s", r.Name, raw, r.Policy)
		}
	}
}
