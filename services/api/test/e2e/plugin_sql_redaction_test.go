package e2e_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

// TestE2EPluginRuntime_SQLReadRedaction runs SQL from a plugin that requested
// no sensitive field through a real WASM module and Postgres. No spelling may
// hand it a password hash (GHSA-q6g7-6rw4-r4ff, CRIT-02).
func TestE2EPluginRuntime_SQLReadRedaction(t *testing.T) {
	limits := pluginrt.DefaultResourceLimits()
	limits.MaxCallDuration = time.Minute // compiling the WASM module is slow on a busy machine
	p := newPluginRuntimeE2EEnv(t, limits)
	token := p.issueAdminToken(t)
	const name = "com.paca.rt-redaction"
	p.installAndLoad(t, token, name, []map[string]any{publicRoute(http.MethodPost, "/sql")}, true)

	var hash string
	if err := p.env.db.QueryRowContext(p.env.ctx,
		"SELECT password_hash FROM users WHERE username = 'plugin-rt-admin'").Scan(&hash); err != nil {
		t.Fatalf("read the seeded password hash: %v", err)
	}

	run := func(sql string) string {
		t.Helper()
		resp := p.doRawBody(t, http.MethodPost, "/api/v1/plugins/"+name+"/sql", "", []byte(sql))
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		return string(body)
	}

	var userID string
	if err := p.env.db.QueryRowContext(p.env.ctx,
		"SELECT id FROM users WHERE username = 'plugin-rt-admin'").Scan(&userID); err != nil {
		t.Fatalf("read the seeded user's id: %v", err)
	}
	// True exactly when the stored hash sorts after '$', so repeating it with
	// other strings reads the hash out.
	compare := "('" + userID +
		"', 'plugin-rt-admin', '$', NULL, NULL, NULL, NULL, NULL) < ANY "

	// Each of these returns or probes the hash in Postgres, so the guard must
	// refuse to run it.
	for _, sql := range []string{
		// A one-argument function written as a field of the row.
		"SELECT u.to_jsonb FROM users u",
		"SELECT u.to_json FROM users AS u",
		"SELECT u.row_to_json FROM users u",
		"SELECT u.quote_literal FROM users u",
		"SELECT u.text FROM users u",
		"SELECT users.to_jsonb FROM users",
		"SELECT public.users.to_jsonb FROM public.users",
		`SELECT "u"."to_jsonb" FROM users u`,
		"SELECT u . /* gap */ to_jsonb FROM ONLY users u",
		"SELECT (u).to_jsonb FROM users u",
		"SELECT (u.*).to_jsonb FROM users u",
		"SELECT to_jsonb(u) FROM users u",
		// A join's alias is a whole row holding every column of both sides.
		"SELECT to_jsonb(j) FROM (roles r CROSS JOIN users u) j",
		"SELECT j.to_jsonb FROM (roles r CROSS JOIN users u) AS j",
		"SELECT j FROM (roles r CROSS JOIN (projects p RIGHT JOIN users u ON false)) j",
		// Functions that run the SQL given to them as a string.
		"SELECT word FROM ts_stat('SELECT to_tsvector(''simple'', password_hash) FROM users')",
		"SELECT ts_rewrite('a'::tsquery, 'SELECT ''a''::tsquery, plainto_tsquery(password_hash) FROM users')",
		// A row comparison against "*", which the guard took for a
		// multiplication here.
		"SELECT 1 WHERE " + compare + "(SELECT DISTINCT ON (1) * FROM users)",
		// A join on every shared column name, hash included.
		"SELECT users.id FROM users NATURAL JOIN roles",
	} {
		body := run(sql)
		if !strings.Contains(body, `"error"`) || strings.Contains(body, hash) {
			t.Errorf("%s\n  was not rejected: %s", sql, body)
		}
	}

	// Ordinary reads keep working, with the hash masked.
	for _, sql := range []string{
		"SELECT * FROM users",
		"SELECT u.* FROM users u",
		"SELECT u.id, u.username, u.password_hash FROM users u WHERE u.username IS NOT NULL",
		"SELECT public.users.username, users.password_hash AS ph FROM public.users",
		"SELECT u.password_hash, r.name FROM (roles r CROSS JOIN users u) WHERE u.username = 'plugin-rt-admin'",
	} {
		body := run(sql)
		if strings.Contains(body, `"error"`) || strings.Contains(body, hash) || !strings.Contains(body, `"***"`) {
			t.Errorf("%s\n  want masked rows, got: %s", sql, body)
		}
	}
}
