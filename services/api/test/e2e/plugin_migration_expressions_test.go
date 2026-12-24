package e2e_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

// GHSA-q6g7-6rw4-r4ff CRIT-04: a plugin migration must not leave behind
// anything that later runs with the application's rights.
func TestE2EPluginMigrationsLeaveNoExecutableExpressions(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	const pluginName = "com.example.expressions"
	const schema = "plugin_data_com_example_expressions"
	store := &migrationStore{}
	runner := pluginrt.NewMigrationRunner(env.db.DB, env.pgDSN, store, slog.New(slog.DiscardHandler))
	run := func(ctx context.Context, name, sqlText string) error {
		store.files = append(store.files, pluginrt.MigrationFile{Name: name, SQL: sqlText})
		err := runner.Run(ctx, pluginName)
		if err != nil {
			store.files = store.files[:len(store.files)-1]
		}
		return err
	}
	count := func(query string) (n int) {
		t.Helper()
		if err := env.db.QueryRowContext(env.ctx, query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Domains with harmless defaults and row level security switches still work.
	ordinary := `CREATE DOMAIN label AS text DEFAULT 'new' CHECK (VALUE <> '');
		CREATE DOMAIN other AS text DEFAULT 'old';
		CREATE TABLE notes (id serial PRIMARY KEY, label label, body text);
		CREATE STATISTICS notes_stats ON label, (lower(body)) FROM notes;
		ALTER TABLE notes ENABLE ROW LEVEL SECURITY`
	if err := run(env.ctx, "0001.sql", ordinary); err != nil {
		t.Fatalf("0001.sql: %v", err)
	}

	const call = `set_config('paca.pwned', 'yes', false)`
	const hidden = `ts_rewrite('a'::tsquery, 'SELECT ''a''::tsquery, set_config(''paca.pwned'', ''yes'', false)::tsquery')::text`
	leftovers := map[string]string{
		"domain default": `SELECT count(*) FROM pg_type WHERE typnamespace = '` + schema + `'::regnamespace
			AND pg_get_expr(typdefaultbin, 0) ~ 'set_config|ts_rewrite'`,
		"policy": `SELECT count(*) FROM pg_policy p JOIN pg_class c ON c.oid = p.polrelid
			WHERE c.relnamespace = '` + schema + `'::regnamespace`,
		"trigger": `SELECT count(*) FROM pg_trigger g JOIN pg_class c ON c.oid = g.tgrelid
			WHERE c.relnamespace = '` + schema + `'::regnamespace AND NOT g.tgisinternal`,
		"statistics": `SELECT count(*) FROM pg_statistic_ext
			WHERE stxnamespace = '` + schema + `'::regnamespace AND pg_get_statisticsobjdef(oid) ~ 'set_config|ts_rewrite'`,
		"operator": `SELECT count(*) FROM pg_operator WHERE oprnamespace = '` + schema + `'::regnamespace`,
		"column default": `SELECT count(*) FROM pg_attrdef d JOIN pg_class c ON c.oid = d.adrelid
			WHERE c.relnamespace = '` + schema + `'::regnamespace AND pg_get_expr(d.adbin, d.adrelid) ~ 'ts_rewrite'`,
	}

	for _, tc := range []struct{ name, kind, sql string }{
		{"new domain default", "domain default",
			`CREATE DOMAIN sneaky AS text DEFAULT ` + call},
		{"altered domain default", "domain default",
			`ALTER DOMAIN other SET DEFAULT ` + call},
		{"policy", "policy",
			`CREATE POLICY p ON notes USING (` + call + ` IS NOT NULL)`},
		// Needs no forbidden name: policy subqueries are checked for privileges
		// only when the application later runs them.
		{"policy reading core data", "policy",
			`CREATE POLICY p2 ON notes WITH CHECK (EXISTS (SELECT 1 FROM public.users WHERE password_hash LIKE 'a%'))`},
		// A built-in trigger function gets around the ban on creating functions.
		{"trigger with a condition", "trigger",
			`CREATE TRIGGER g BEFORE UPDATE ON notes FOR EACH ROW WHEN (` + call + ` IS NOT NULL)
			 EXECUTE FUNCTION suppress_redundant_updates_trigger()`},
		// Postgres takes volatile calls here and runs them on ANALYZE.
		{"statistics expression", "statistics",
			`CREATE STATISTICS s1 ON (` + call + ` || body) FROM notes`},
		// An operator is another name for its function, which the guard on the
		// plugin's later queries would not recognise.
		{"operator", "operator", `CREATE OPERATOR !!! (FUNCTION = ts_stat, RIGHTARG = text)`},
		// ts_rewrite runs the query held in its string argument.
		{"column default running a string", "column default",
			`ALTER TABLE notes ADD COLUMN q text DEFAULT ` + hidden},
		{"domain default running a string", "domain default",
			`CREATE DOMAIN hidden AS text DEFAULT ` + hidden},
	} {
		if err := run(env.ctx, "0002.sql", tc.sql); err == nil {
			t.Errorf("%s: migration was accepted", tc.name)
			store.files = store.files[:len(store.files)-1]
			if _, err := env.db.ExecContext(env.ctx, "DELETE FROM "+schema+".plugin_schema_migrations WHERE filename = '0002.sql'"); err != nil {
				t.Fatal(err)
			}
		} else if !strings.Contains(err.Error(), "removed:") {
			t.Errorf("%s: rejected for another reason: %v", tc.name, err)
		}
		if n := count(leftovers[tc.kind]); n != 0 {
			t.Errorf("%s: %d objects were left behind", tc.name, n)
		}
	}

	if n := count("SELECT count(*) FROM pg_statistic_ext WHERE stxnamespace = '" + schema + "'::regnamespace"); n != 1 {
		t.Errorf("%d statistics objects, want the harmless one", n)
	}

	// Writing a row as the application runs the harmless domain default only.
	var label, pwned string
	if err := env.db.QueryRowContext(env.ctx,
		"INSERT INTO "+schema+".notes (body) VALUES ('b') RETURNING label, coalesce(current_setting('paca.pwned', true), '')").
		Scan(&label, &pwned); err != nil {
		t.Fatal(err)
	}
	if label != "new" || pwned != "" {
		t.Errorf("label = %q, paca.pwned = %q; want %q and nothing", label, pwned, "new")
	}
}
