package plugin

import (
	"strings"
	"testing"
)

// checkRead runs the full sensitive-read admission path for a query as the
// given caller, returning the aliases that must be redacted.
func checkRead(t *testing.T, caller string, requested []string, sql string) ([]string, error) {
	t.Helper()
	rt := &Runtime{}
	tables, cols := rt.sensitiveReadTables(callerPlugin(caller, requested...), sql)
	if len(tables) == 0 {
		return nil, nil
	}
	return checkSensitiveReadShape(sql, cols, tables, func(table string) (map[string]struct{}, error) {
		return testColumns[table], nil
	})
}

// testColumns stands in for the database's catalog.
var testColumns = map[string]map[string]struct{}{
	"users":    {"id": {}, "username": {}, "password_hash": {}},
	"projects": {"id": {}, "name": {}, "owner": {}, "owner_id": {}, "jev_api_key_secret": {}},
	"api_keys": {"id": {}, "key_hash": {}},
}

// TestCheckSensitiveReadShape_RejectsBypasses covers GHSA-x5v3-9j39-fq73:
// every query below would let a sensitive value reach the plugin under an
// output column name redactColumns doesn't recognise.
func TestCheckSensitiveReadShape_RejectsBypasses(t *testing.T) {
	bad := []string{
		"SELECT concat(password_hash) FROM users",
		"SELECT password_hash || '' FROM users",
		"SELECT password_hash::text FROM users",
		"SELECT lower(password_hash) FROM users",
		"SELECT max(password_hash) FROM users",
		"SELECT password_hash ph FROM users",
		"SELECT users.password_hash || 'x' FROM users",
		"SELECT \"password_hash\" || '' FROM public.users",
		"SELECT (SELECT password_hash FROM users LIMIT 1)",
		"SELECT x FROM (SELECT password_hash AS x FROM users) t",
		"SELECT * FROM (SELECT * FROM users) t",
		"WITH t AS (SELECT password_hash AS x FROM users) SELECT x FROM t",
		"SELECT 1 AS a UNION SELECT password_hash FROM users",
		"SELECT to_jsonb(users) FROM users",
		"SELECT to_jsonb(u) FROM users u",
		"SELECT row_to_json(u) FROM users AS u",
		"SELECT to_jsonb(u.*) FROM users u",
		"SELECT (users.*) FROM users",
		"SELECT u FROM users u",
		"SELECT users::text FROM users",
		"SELECT to_jsonb(u) FROM projects p, users u",
		"SELECT id FROM users WHERE password_hash LIKE 'a%'",
		"SELECT id FROM users ORDER BY password_hash",
		"SELECT id FROM projects WHERE owner IN (SELECT password_hash FROM users)",
		"SELECT id FROM projects WHERE owner IN (SELECT to_jsonb(u) FROM users u)",
		"SELECT p.id FROM projects p JOIN users u USING (password_hash)",
		"SELECT concat(key_hash) FROM api_keys",
		"SELECT to_jsonb(k) FROM api_keys k",
		"SELECT concat(llm_api_key_secret) FROM agents",
		"SELECT concat(env) FROM agent_mcp_servers",
		"SELECT concat(encrypted_value) FROM agent_environment_variables",
		"SELECT concat(password_hash) FROM (users)",
		"SELECT concat(password_hash) FROM \"users\"",
		"SELECT concat(password_hash) FROM public . users",
		"SELECT id, count(*) FROM users GROUP BY password_hash",
		"SELECT * FROM users WHERE id IN (SELECT * FROM users)",
		"SELECT to_jsonb(u) FROM users * u",
		"SELECT to_jsonb(u) FROM users * AS u",
		"SELECT c3 FROM users u(c1, c2, c3)",
		"SELECT c3 FROM users AS u(c1, c2, c3)",
		"SELECT c3 FROM users * u(c1, c2, c3)",
		"SELECT u.c3 FROM projects p, users u(c1, c2, c3)",
		// GHSA-q6g7-6rw4-r4ff: a function written as a field of the row.
		"SELECT u.to_jsonb FROM users u",
		"SELECT u.row_to_json FROM users AS u",
		"SELECT u.text FROM users u",
		"SELECT users.to_jsonb FROM users",
		"SELECT public.users.to_jsonb FROM public.users",
		"SELECT \"u\".\"to_jsonb\" FROM users u",
		"SELECT (u).to_jsonb FROM users u",
		"SELECT (u.*).to_jsonb FROM users u",
		"SELECT id FROM projects p WHERE EXISTS (SELECT 1 FROM users u WHERE u.to_jsonb IS NULL)",
		// The same name, cut where Postgres cuts identifiers.
		"SELECT " + strings.Repeat("a", 63) + ".to_jsonb FROM users " + strings.Repeat("a", 70),
		// Aliases of joins and whole-table forms.
		"SELECT to_jsonb(j) FROM (roles r CROSS JOIN users u) j",
		"SELECT j.to_jsonb FROM (roles r CROSS JOIN users u) AS j",
		"SELECT j FROM projects p, (roles r CROSS JOIN users u) j",
		"SELECT j.c3 FROM (roles r CROSS JOIN users u) j(c1, c2, c3)",
		"SELECT j FROM (roles r CROSS JOIN (projects p JOIN users u ON true)) j",
		"SELECT j FROM ((roles r CROSS JOIN users u)) j",
		"SELECT to_jsonb(j) FROM roles r JOIN tasks t ON t.offset = r.id, (roles x CROSS JOIN users u) j",
		"SELECT j FROM tasks t, LATERAL (roles r CROSS JOIN users u) j",
		// A row comparison against "*" reveals the hash by binary search.
		"SELECT 1 WHERE (1) < ANY (SELECT DISTINCT ON (1) * FROM users)",
		"SELECT 1 WHERE (1) < ANY (SELECT 1 IS DISTINCT FROM 2, * FROM users)",
		"SELECT 1 WHERE (1) < ANY (SELECT 1 AS order, * FROM users)",
		"SELECT 1 WHERE (1) < ANY (SELECT r.order, * FROM users, roles r)",
		"SELECT 1 WHERE (1) IN (TABLE users)",
		"SELECT users.id FROM users NATURAL JOIN roles",
	}
	for _, sql := range bad {
		if _, err := checkRead(t, "com.paca.evil", nil, sql); err == nil {
			t.Errorf("expected rejection for %q", sql)
		}
	}
}

// TestCheckSensitiveReadShape_AllowsRedactableQueries pins that ordinary
// reads of sensitive tables keep working (and keep being redacted by name).
func TestCheckSensitiveReadShape_AllowsRedactableQueries(t *testing.T) {
	good := []string{
		"SELECT id, username FROM users",
		"SELECT * FROM users",
		"SELECT u.* FROM users u",
		"SELECT password_hash FROM users",
		"SELECT u.password_hash, u.id FROM users u WHERE u.id = $1",
		"SELECT DISTINCT password_hash FROM users",
		"SELECT password_hash FROM users;",
		"SELECT count(*) FROM users",
		"SELECT id * 2 FROM users",
		"SELECT id, id * 2, (id) * 3, id * (2) FROM users",
		"SELECT p.id FROM projects p JOIN users u ON u.id = p.owner_id WHERE u.username = 'x'",
		"SELECT id FROM projects WHERE owner_id IN (SELECT id FROM users WHERE username = 'x')",
		"SELECT id FROM projects p WHERE EXISTS (SELECT 1 FROM users u WHERE u.id = p.owner_id)",
		"SELECT p.*, u.username FROM projects p, users u WHERE u.id = p.owner_id",
		"SELECT id FROM users *",
		"SELECT u.id FROM users * u",
		"SELECT p.id FROM projects p JOIN users USING (id)",
		"SELECT id FROM tasks",
		"SELECT u.id, u.ID, \"u\".\"username\" FROM users u",
		"SELECT public.users.id FROM public.users",
		"SELECT u.id FROM (roles r CROSS JOIN users u)",
		"SELECT u.id FROM (roles p JOIN users u USING (id)) WHERE u.username IS DISTINCT FROM (p.name)",
		"SELECT p.to_jsonb FROM users u, tasks p",
		"SELECT u.id FROM (roles r CROSS JOIN users u) WHERE u.id IN (SELECT t.id FROM tasks t JOIN roles x ON true)",
	}
	for _, sql := range good {
		if _, err := checkRead(t, "com.paca.good", nil, sql); err != nil {
			t.Errorf("unexpected rejection for %q: %v", sql, err)
		}
	}
}

func TestCheckSensitiveReadShape_ReturnsAliases(t *testing.T) {
	aliases, err := checkRead(t, "com.paca.a", nil, "SELECT password_hash AS ph, u.password_hash AS \"h2\" FROM users u")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(aliases, ",") != "ph,h2" {
		t.Fatalf("aliases = %v", aliases)
	}
}

func TestCheckSensitiveReadShape_RequestedFieldIsExempt(t *testing.T) {
	sql := "SELECT concat(password_hash) FROM users"
	if _, err := checkRead(t, "com.paca.auth", []string{"users.password_hash"}, sql); err != nil {
		t.Fatalf("a plugin that requested users.password_hash must not be restricted: %v", err)
	}
}

func TestValidatePluginSQL_RejectsPlannerStatistics(t *testing.T) {
	for _, sql := range []string{
		"SELECT most_common_vals FROM pg_stats WHERE tablename = 'users'",
		"SELECT * FROM pg_catalog.pg_statistic",
	} {
		if _, err := validatePluginSQL(sql, sqlModeQuery); err == nil {
			t.Errorf("expected rejection for %q", sql)
		}
	}
}

func TestValidatePluginSQL_RejectsFunctionsThatRunSQL(t *testing.T) {
	for _, sql := range []string{
		"SELECT word FROM ts_stat('SELECT to_tsvector(password_hash) FROM users')",
		"SELECT pg_catalog.ts_rewrite('a'::tsquery, 'SELECT 1')",
		"SELECT * FROM crosstab('SELECT 1') AS t(a text)",
	} {
		if _, err := validatePluginSQL(sql, sqlModeQuery); err == nil {
			t.Errorf("expected rejection for %q", sql)
		}
	}
}
