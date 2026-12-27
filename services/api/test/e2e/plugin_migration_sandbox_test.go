package e2e_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

type migrationStore struct {
	pluginrt.Store
	files []pluginrt.MigrationFile
}

func (s *migrationStore) ListMigrations(context.Context, string) ([]pluginrt.MigrationFile, error) {
	return s.files, nil
}

// GHSA-xh83-g99h-f5pw: plugin migration SQL must not reach beyond its schema.
func TestE2EPluginMigrationsAreSandboxed(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	store := &migrationStore{}
	runner := pluginrt.NewMigrationRunner(env.db.DB, env.pgDSN, store, slog.New(slog.DiscardHandler))
	run := func(name, sqlText string) error {
		store.files = append(store.files, pluginrt.MigrationFile{Name: name, SQL: sqlText})
		err := runner.Run(env.ctx, "com.example.sandbox")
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

	// Ordinary migrations work, including altering an earlier one's table.
	for _, m := range [][2]string{
		{"0001.sql", "CREATE TABLE notes (id serial PRIMARY KEY, kind text, task_id uuid REFERENCES tasks (id) ON DELETE CASCADE); CREATE INDEX ON notes (kind)"},
		{"0002.sql", "ALTER TABLE notes ADD COLUMN at timestamptz DEFAULT now(); INSERT INTO notes (kind) VALUES ('a')"},
	} {
		if err := run(m[0], m[1]); err != nil {
			t.Fatalf("%s: %v", m[0], err)
		}
	}

	for name, sqlText := range map[string]string{
		"read core data":       "CREATE TABLE stolen AS SELECT * FROM public.users",
		"write core data":      "UPDATE public.users SET username = 'x'",
		"escape the role":      "RESET ROLE; RESET SESSION AUTHORIZATION; DELETE FROM public.users",
		"run a program":        "COPY notes (kind) FROM PROGRAM 'id'",
		"become superuser":     "ALTER ROLE CURRENT_USER SUPERUSER",
		"server file default":  "ALTER TABLE notes ALTER COLUMN kind SET DEFAULT pg_read_file('/etc/hostname')",
		"trigger function":     "CREATE FUNCTION f() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NEW; END'",
		"view":                 "CREATE VIEW v AS SELECT 1",
		"rule":                 "CREATE RULE r AS ON INSERT TO notes DO ALSO DELETE FROM notes",
		"committed on its own": "COMMIT; CREATE FUNCTION g() RETURNS int LANGUAGE sql SECURITY DEFINER AS 'SELECT 1'",
	} {
		if err := run("0003.sql", sqlText); err == nil {
			t.Errorf("%s: migration was accepted", name)
			store.files = store.files[:len(store.files)-1]
		} else if strings.Contains(err.Error(), "CREATEROLE") {
			t.Fatalf("%s: %v", name, err)
		}
	}

	schema := "'plugin_data_com_example_sandbox'::regnamespace"
	if n := count("SELECT count(*) FROM pg_proc WHERE pronamespace = " + schema); n != 0 {
		t.Errorf("%d functions were left behind", n)
	}
	if n := count("SELECT count(*) FROM pg_class WHERE relnamespace = " + schema + " AND relname IN ('v', 'stolen')"); n != 0 {
		t.Errorf("%d rejected relations were left behind", n)
	}
	// Roles belong to the whole cluster, which other tests share: only the ones
	// holding something in this test's database are its own.
	if n := count(`SELECT count(*) FROM pg_roles r WHERE r.rolname LIKE 'paca\_mig\_%' AND r.rolcanlogin
		AND EXISTS (SELECT 1 FROM pg_shdepend d JOIN pg_database db ON db.oid = d.dbid
			WHERE d.refclassid = 'pg_authid'::regclass AND d.refobjid = r.oid AND db.datname = current_database())`); n != 0 {
		t.Errorf("%d migration roles can still log in", n)
	}
	// The application owns the plugin's table again.
	if n := count("SELECT count(*) FROM pg_tables WHERE schemaname = 'plugin_data_com_example_sandbox' AND tableowner <> current_user"); n != 0 {
		t.Errorf("%d tables are still owned by another role", n)
	}
}
