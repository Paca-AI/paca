package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

// GHSA-q6g7-6rw4-r4ff CRIT-03: a plugin's SQL may write only its own schema.
// These tests send statements through a real WASM plugin (testdata/sqlplugin)
// to the real db_exec/db_query2 host functions, against real Postgres.

var (
	sqlWasmOnce sync.Once
	sqlWasm     []byte
	sqlWasmErr  error
)

func buildSQLPluginFixture(t *testing.T) []byte {
	t.Helper()
	sqlWasmOnce.Do(func() {
		dir, err := os.MkdirTemp("", "sqlplugin-*")
		if err != nil {
			sqlWasmErr = err
			return
		}
		defer func() { _ = os.RemoveAll(dir) }()
		out := filepath.Join(dir, "sql.wasm")
		cmd := exec.CommandContext(context.Background(), "go", "build", "-buildmode=c-shared", "-o", out, "./testdata/sqlplugin")
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
		if output, buildErr := cmd.CombinedOutput(); buildErr != nil {
			sqlWasmErr = fmt.Errorf("%w: %s", buildErr, output)
			return
		}
		sqlWasm, sqlWasmErr = os.ReadFile(out)
	})
	if sqlWasmErr != nil {
		t.Fatalf("build sqlplugin fixture: %v", sqlWasmErr)
	}
	return sqlWasm
}

const (
	sqlProbeName   = "com.paca.sql-probe"
	sqlProbeSchema = "plugin_data_com_paca_sql_probe"
)

type sqlProbe struct {
	p *pluginRuntimeE2EEnv
}

type sqlProbeReply struct {
	Error        string `json:"error"`
	RowsAffected int    `json:"rows_affected"`
	Result       *struct {
		Rows [][]any `json:"rows"`
	} `json:"result"`
}

// newSQLProbe loads the fixture with a manifest that asks for the given sensitive
// fields, and gives it a schema holding one table.
func newSQLProbe(t *testing.T, sensitiveFields ...string) *sqlProbe {
	t.Helper()
	p := newPluginRuntimeE2EEnv(t, pluginrt.DefaultResourceLimits())
	probe := &sqlProbe{p: p}
	probe.mustSQL(t, `CREATE SCHEMA `+sqlProbeSchema)
	probe.mustSQL(t, `CREATE TABLE `+sqlProbeSchema+`.notes (id SERIAL PRIMARY KEY, body TEXT NOT NULL UNIQUE)`)

	wasm := buildSQLPluginFixture(t)
	if p.s3Mode {
		t.Skip("the fixture is staged for the local plugin store only")
	}
	dir := filepath.Join(p.wasmDir, sqlProbeName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backend.wasm"), wasm, 0o600); err != nil {
		t.Fatalf("write wasm: %v", err)
	}
	if err := p.runtime.Load(p.env.ctx, plugindom.Plugin{
		ID:       uuid.New(),
		Name:     sqlProbeName,
		Enabled:  true,
		Manifest: plugindom.PluginManifest{Backend: &plugindom.BackendManifest{RequestedSensitiveFields: sensitiveFields}},
	}); err != nil {
		t.Fatalf("load sqlplugin: %v", err)
	}
	t.Cleanup(func() { p.runtime.Unload(context.Background(), sqlProbeName) })
	return probe
}

// mustSQL runs a statement as the application, not as the plugin.
func (s *sqlProbe) mustSQL(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := s.p.env.db.ExecContext(s.p.env.ctx, query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func (s *sqlProbe) count(t *testing.T, query string) int {
	t.Helper()
	var n int
	if err := s.p.env.db.QueryRowContext(s.p.env.ctx, query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// run sends one statement to the plugin, which hands it to the host.
func (s *sqlProbe) run(t *testing.T, fn, query string, params ...any) sqlProbeReply {
	t.Helper()
	body, err := json.Marshal(map[string]any{"fn": fn, "sql": query, "params": params})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	respBytes, err := s.p.runtime.HandleRequest(s.p.env.ctx, sqlProbeName, mustJSON(t, map[string]any{
		"method": http.MethodPost, "path": "sql", "body": body,
	}))
	if err != nil {
		t.Fatalf("handle request: %v", err)
	}
	var resp struct {
		Body []byte `json:"body"`
	}
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		t.Fatalf("decode response %q: %v", respBytes, err)
	}
	var reply sqlProbeReply
	if err := json.Unmarshal(resp.Body, &reply); err != nil {
		t.Fatalf("decode reply %q: %v", resp.Body, err)
	}
	return reply
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func TestE2EPluginSQL_CannotWriteOutsideOwnSchema(t *testing.T) {
	t.Parallel()
	s := newSQLProbe(t)

	projectID := uuid.New()
	s.mustSQL(t, `INSERT INTO projects (id, name) VALUES ($1, 'victim')`, projectID)
	groupID := uuid.New()
	s.mustSQL(t, `INSERT INTO project_groups (id, name) VALUES ($1, 'victims')`, groupID)
	s.mustSQL(t, `INSERT INTO plugins (id, name, version, manifest) VALUES ($1, 'com.paca.victim', '1.0.0', '{}')`, uuid.New())
	s.mustSQL(t, `CREATE SCHEMA plugin_data_com_paca_other`)
	s.mustSQL(t, `CREATE TABLE plugin_data_com_paca_other.items (body TEXT)`)
	// A view in the plugin's own schema over a core table is still that table.
	s.mustSQL(t, `CREATE VIEW `+sqlProbeSchema+`.project_view AS SELECT * FROM public.projects`)

	cases := []struct{ name, fn, sql string }{
		{"plugins update", "exec", `UPDATE public.plugins SET manifest = '{"owned":true}'`},
		{"plugins unqualified", "exec", `UPDATE plugins SET enabled = false`},
		{"plugins returning", "query", `UPDATE public.plugins SET enabled = false RETURNING name`},
		{"projects delete", "exec", `DELETE FROM projects`},
		{"quoted identifiers", "exec", `UPDATE "public"."projects" SET name = 'owned'`},
		{"project into a group", "exec", fmt.Sprintf(`UPDATE projects SET project_group_id = '%s'`, groupID)},
		{"project groups", "exec", `UPDATE project_groups SET name = 'owned'`},
		{"project group members", "exec", fmt.Sprintf(`INSERT INTO project_group_members (group_id, account_id, role_id)
			SELECT '%s', a.id, r.id FROM accounts a, roles r`, groupID)},
		{"environments", "exec", `DELETE FROM environments`},
		{"environment ssh keys", "exec", `DELETE FROM environment_ssh_keys`},
		{"tasks", "exec", `DELETE FROM tasks`},
		{"documents", "exec", `DELETE FROM documents`},
		{"workspace settings", "exec", `DELETE FROM workspace_settings`},
		{"data-modifying CTE", "exec", `WITH x AS (UPDATE projects SET name = 'owned' RETURNING id) SELECT id FROM x`},
		{"unreferenced CTE before own write", "exec", `WITH x AS (DELETE FROM projects) INSERT INTO notes (body) VALUES ('cte')`},
		{"view over a core table", "exec", `UPDATE project_view SET name = 'owned'`},
		{"another plugin's schema", "exec", `INSERT INTO plugin_data_com_paca_other.items (body) VALUES ('x')`},
		{"matches no row", "exec", `UPDATE projects SET name = 'owned' WHERE false`},
		{"core function writes from SELECT", "query", fmt.Sprintf(`SELECT file_ensure_project_folders('%s')`, projectID)},
		{"core sequence function from SELECT", "query", fmt.Sprintf(`SELECT next_doc_seq('%s')`, projectID)},
		{"core function writes from own insert", "exec", fmt.Sprintf(`INSERT INTO notes (body) SELECT next_doc_seq('%s')::text`, projectID)},
		{"quoted core function", "exec", fmt.Sprintf(`INSERT INTO notes (body) SELECT public."file_ensure_system_folder"('%s', 'k', 'n')::text`, projectID)},
	}
	for _, tc := range cases {
		if reply := s.run(t, tc.fn, tc.sql); reply.Error == "" {
			t.Errorf("%s: %q was allowed", tc.name, tc.sql)
		}
	}

	for query, want := range map[string]int{
		`SELECT count(*) FROM projects WHERE name = 'victim' AND project_group_id IS NULL`:            1,
		`SELECT count(*) FROM project_groups WHERE name = 'victims'`:                                  1,
		`SELECT count(*) FROM project_group_members`:                                                  0,
		`SELECT count(*) FROM plugins WHERE name = 'com.paca.victim' AND enabled AND manifest = '{}'`: 1,
		`SELECT count(*) FROM plugin_data_com_paca_other.items`:                                       0,
		`SELECT count(*) FROM ` + sqlProbeSchema + `.notes`:                                           0,
		`SELECT count(*) FROM doc_sync_state`:                                                         0,
	} {
		if got := s.count(t, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}

// Being allowed to read the sensitive field of a core table allows no write to
// that table.
func TestE2EPluginSQL_SensitiveFieldAllowsNoWrite(t *testing.T) {
	t.Parallel()
	s := newSQLProbe(t, "projects.jev_api_key_secret")
	groupID := uuid.New()
	s.mustSQL(t, `INSERT INTO project_groups (id, name) VALUES ($1, 'victims')`, groupID)
	s.mustSQL(t, `INSERT INTO projects (id, name) VALUES ($1, 'victim')`, uuid.New())

	if reply := s.run(t, "query", `SELECT jev_api_key_secret FROM projects`); reply.Error != "" {
		t.Fatalf("the requested field cannot be read: %s", reply.Error)
	}
	for _, sql := range []string{
		fmt.Sprintf(`UPDATE projects SET project_group_id = '%s'`, groupID),
		`UPDATE projects SET jev_api_key_secret = 'owned'`,
	} {
		if reply := s.run(t, "exec", sql); reply.Error == "" {
			t.Errorf("%q was allowed", sql)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM projects WHERE project_group_id IS NULL AND jev_api_key_secret IS DISTINCT FROM 'owned'`); n != 1 {
		t.Errorf("the project was changed")
	}
}

// Core functions that write are refused by name, so a migration that adds one
// has to add it to the list too.
func TestE2EPluginSQL_CoreWritingFunctionsAreRefused(t *testing.T) {
	t.Parallel()
	s := newSQLProbe(t)

	rows, err := s.p.env.db.QueryContext(s.p.env.ctx, `
		SELECT p.proname FROM pg_proc p
		WHERE p.pronamespace = 'public'::regnamespace
		  AND p.provolatile = 'v'
		  AND p.prorettype <> 'trigger'::regtype
		  AND NOT EXISTS (SELECT 1 FROM pg_depend d
		                  WHERE d.classid = 'pg_proc'::regclass AND d.objid = p.oid AND d.deptype = 'e')`)
	if err != nil {
		t.Fatalf("list functions: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan: %v", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("list functions: %v", err)
	}
	if len(names) == 0 {
		t.Fatal("found no writing function in public; the query is wrong")
	}
	for _, name := range names {
		reply := s.run(t, "exec", fmt.Sprintf(`INSERT INTO notes (body) SELECT %s()::text`, name))
		if !strings.Contains(reply.Error, "is not allowed") {
			t.Errorf("public.%s can be called by a plugin write: %q", name, reply.Error)
		}
	}
}

// The write rule must not take away what plugins do with their own tables.
func TestE2EPluginSQL_OwnSchemaStillWorks(t *testing.T) {
	t.Parallel()
	s := newSQLProbe(t)
	projectID := uuid.New()
	s.mustSQL(t, `INSERT INTO projects (id, name) VALUES ($1, 'Source')`, projectID)
	s.mustSQL(t, `INSERT INTO sprints (id, project_id, name) VALUES ($1, $2, 'Source')`, uuid.New(), projectID)

	exec := []struct {
		sql    string
		params []any
		rows   int
	}{
		{`INSERT INTO notes (body) VALUES ($1)`, []any{"a"}, 1},
		{`INSERT INTO ` + sqlProbeSchema + `.notes (body) VALUES ($1)`, []any{"b"}, 1},
		{`INSERT INTO notes (body) VALUES ($1) ON CONFLICT (body) DO UPDATE SET body = EXCLUDED.body`, []any{"a"}, 1},
		// Reading core data into the plugin's own tables is still allowed.
		{`INSERT INTO notes (body) SELECT name FROM public.sprints`, nil, 1},
		{`UPDATE notes SET body = $1 WHERE body = $2`, []any{"c", "b"}, 1},
		{`WITH gone AS (DELETE FROM notes WHERE body = $1 RETURNING body) INSERT INTO notes (body) SELECT body || '!' FROM gone`, []any{"c"}, 1},
		{`DELETE FROM notes WHERE body = $1`, []any{"c!"}, 1},
		{`DELETE FROM notes WHERE false`, nil, 0},
	}
	for _, tc := range exec {
		reply := s.run(t, "exec", tc.sql, tc.params...)
		if reply.Error != "" || reply.RowsAffected != tc.rows {
			t.Errorf("%q: rows=%d error=%q, want rows=%d", tc.sql, reply.RowsAffected, reply.Error, tc.rows)
		}
	}

	reply := s.run(t, "query", `INSERT INTO notes (body) VALUES ($1) RETURNING body`, "d")
	if reply.Error != "" || reply.Result == nil || len(reply.Result.Rows) != 1 || reply.Result.Rows[0][0] != "d" {
		t.Errorf("insert returning: %+v", reply)
	}
	reply = s.run(t, "query", `SELECT count(*) FROM public.sprints`)
	if reply.Error != "" || reply.Result == nil || len(reply.Result.Rows) != 1 {
		t.Errorf("select core table: %+v", reply)
	}
	// A constraint violation still reaches the plugin as Postgres reports it.
	reply = s.run(t, "exec", `INSERT INTO notes (body) VALUES ('d')`)
	if !strings.Contains(reply.Error, "23505") {
		t.Errorf("unique violation: %q", reply.Error)
	}
}
