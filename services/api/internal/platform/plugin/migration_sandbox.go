package plugin

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// Plugin migrations are SQL written by the plugin author, so they run as a
// throw-away database role that owns the plugin's schema and nothing else
// (GHSA-xh83-g99h-f5pw). It has its own login and connection on purpose:
// SET ROLE on the application's connection can be undone by the SQL itself.

// referencedTables are the core tables a plugin's own tables may point foreign
// keys at. REFERENCES gives no right to read or change their rows.
const referencedCoreTables = "public.projects, public.tasks, public.project_members"

// gitTables are the core tables the official Git provider plugins copy their
// pre-SPI data into (migrations github/0002 and gitlab/0004).
var gitTables = []string{
	"git_identities", "git_webhook_endpoints", "git_repositories",
	"git_change_requests", "git_task_links", "git_task_branches",
}

var gitProviderPlugins = map[string]bool{"com.paca.github": true, "com.paca.gitlab": true}

// migrationSandbox is the restricted role and the connection logged in as it.
type migrationSandbox struct {
	admin  *sql.DB
	db     *sql.DB
	role   string // generated here from hex digits, so safe to splice into SQL
	schema string // quoted
}

func (mr *MigrationRunner) openSandbox(ctx context.Context, pluginName string) (_ *migrationSandbox, err error) {
	cfg, err := pgx.ParseConfig(mr.dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database DSN: %w", err)
	}
	var suffix, password [16]byte
	_, _ = rand.Read(suffix[:])
	_, _ = rand.Read(password[:])
	s := &migrationSandbox{
		admin:  mr.db,
		role:   "paca_mig_" + hex.EncodeToString(suffix[:]),
		schema: quoteIdentifier(schemaName(pluginName)),
	}

	// VALID UNTIL bounds the password if the process dies before close().
	create := fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' VALID UNTIL '%s'",
		s.role, hex.EncodeToString(password[:]), time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	if _, err := s.admin.ExecContext(ctx, create); err != nil {
		return nil, fmt.Errorf("create the restricted migration role (the database user needs CREATEROLE): %w", err)
	}
	defer func() {
		if err != nil {
			_ = s.close(ctx)
		}
	}()

	var version int
	if err := s.admin.QueryRowContext(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
		return nil, err
	}
	// Membership lets a non-superuser hand objects to the role and take them back.
	membership := "GRANT " + s.role + " TO CURRENT_USER"
	if version >= 160000 {
		membership += " WITH INHERIT TRUE, SET TRUE"
	}
	setup := []string{
		membership,
		"GRANT USAGE, CREATE ON SCHEMA " + s.schema + " TO " + s.role,
		"GRANT REFERENCES ON " + referencedCoreTables + " TO " + s.role,
		// Objects from earlier migrations, so this one can alter them. Functions
		// and views are deliberately not handed over.
		fmt.Sprintf(`DO $sandbox$
DECLARE o record;
BEGIN
	FOR o IN SELECT c.oid::regclass AS name, c.relkind FROM pg_class c
		LEFT JOIN pg_depend d ON d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype IN ('a', 'i')
		WHERE c.relnamespace = to_regnamespace(%[1]s) AND c.relkind IN ('r', 'p', 'S') AND d.objid IS NULL
	LOOP
		EXECUTE format('ALTER %%s %%s OWNER TO %[2]s', CASE o.relkind WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END, o.name);
	END LOOP;
	FOR o IN SELECT oid::regtype AS name FROM pg_type
		WHERE typnamespace = to_regnamespace(%[1]s) AND typtype IN ('e', 'd')
	LOOP
		EXECUTE format('ALTER TYPE %%s OWNER TO %[2]s', o.name);
	END LOOP;
END $sandbox$`, quoteLiteral(s.schema), s.role),
	}
	if gitProviderPlugins[pluginName] {
		setup = append(setup, "GRANT SELECT, INSERT ON public."+strings.Join(gitTables, ", public.")+" TO "+s.role)
	}
	if pluginName == "com.paca.gitlab" {
		// 0004 imports from the community GitLab plugin's schema, whose name it
		// discovers itself.
		setup = append(setup, fmt.Sprintf(`DO $sandbox$
DECLARE n record;
BEGIN
	FOR n IN SELECT nspname FROM pg_namespace WHERE nspname LIKE 'plugin\_data\_%%' LOOP
		EXECUTE format('GRANT USAGE ON SCHEMA %%I TO %[1]s', n.nspname);
		EXECUTE format('GRANT SELECT ON ALL TABLES IN SCHEMA %%I TO %[1]s', n.nspname);
	END LOOP;
END $sandbox$`, s.role))
	}
	for _, stmt := range setup {
		if _, err := s.admin.ExecContext(ctx, stmt); err != nil {
			return nil, fmt.Errorf("prepare the restricted migration role: %w", err)
		}
	}

	cfg.User, cfg.Password = s.role, hex.EncodeToString(password[:])
	s.db = stdlib.OpenDB(*cfg)
	if err := s.db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("log in as the restricted migration role: %w", err)
	}
	return s, nil
}

// rejectExecutableObjects drops whatever the sandbox role created that would
// later run with the application's rights rather than the role's: triggers,
// policies and expressions run as whoever touches the row, views, rules and
// statistics as their owner, who is the application again after close(). It
// returns an error naming them.
//
// Every catalog column holding an expression (type pg_node_tree) is either
// checked here or cannot hold one that matters: routine bodies go with their
// routine, partition keys and generated columns must be immutable, partition
// bounds are stored as constants, and publications need a database privilege.
func (s *migrationSandbox) rejectExecutableObjects(ctx context.Context) error {
	rows, err := s.admin.QueryContext(ctx, `
		SELECT 'ROUTINE ' || p.oid::regprocedure FROM pg_proc p WHERE p.proowner = $1::regrole
		UNION ALL
		SELECT CASE c.relkind WHEN 'm' THEN 'MATERIALIZED VIEW ' ELSE 'VIEW ' END || c.oid::regclass
			FROM pg_class c WHERE c.relowner = $1::regrole AND c.relkind IN ('v', 'm')
		UNION ALL
		SELECT 'RULE ' || quote_ident(r.rulename) || ' ON ' || c.oid::regclass
			FROM pg_rewrite r JOIN pg_class c ON c.oid = r.ev_class
			WHERE c.relowner = $1::regrole AND c.relkind IN ('r', 'p')
		UNION ALL
		-- Even without a forbidden name: a policy's subqueries are checked for
		-- privileges only when the application runs them.
		SELECT 'POLICY ' || quote_ident(p.polname) || ' ON ' || c.oid::regclass
			FROM pg_policy p JOIN pg_class c ON c.oid = p.polrelid
			WHERE c.relowner = $1::regrole
		UNION ALL
		-- Built-in trigger functions need no CREATE FUNCTION. A partition's copy
		-- of a trigger goes with its parent.
		SELECT 'TRIGGER ' || quote_ident(g.tgname) || ' ON ' || c.oid::regclass
			FROM pg_trigger g JOIN pg_class c ON c.oid = g.tgrelid
			WHERE c.relowner = $1::regrole AND NOT g.tgisinternal AND g.tgparentid = 0
		UNION ALL
		-- Another name for a function, hiding it from the guard on plugin queries.
		SELECT 'OPERATOR ' || o.oid::regoperator FROM pg_operator o WHERE o.oprowner = $1::regrole`, s.role)
	if err != nil {
		return err
	}
	found, err := scanStrings(rows)
	if err != nil {
		return err
	}
	for _, object := range found {
		if _, err := s.admin.ExecContext(ctx, "DROP "+object+" CASCADE"); err != nil && !strings.Contains(err.Error(), "does not exist") {
			return fmt.Errorf("drop %s: %w", object, err)
		}
	}

	// Defaults, constraints, indexes and statistics may call functions that
	// change the application's session or need its rights.
	rows, err = s.admin.QueryContext(ctx, `
		SELECT format('ALTER TABLE %s ALTER COLUMN %I DROP DEFAULT', c.oid::regclass, a.attname),
		       pg_get_expr(d.adbin, d.adrelid)
			FROM pg_attrdef d JOIN pg_class c ON c.oid = d.adrelid
			JOIN pg_attribute a ON a.attrelid = d.adrelid AND a.attnum = d.adnum
			WHERE c.relowner = $1::regrole
		UNION ALL
		SELECT CASE WHEN n.conrelid <> 0
		         THEN format('ALTER TABLE %s DROP CONSTRAINT %I', n.conrelid::regclass, n.conname)
		         ELSE format('ALTER DOMAIN %s DROP CONSTRAINT %I', n.contypid::regtype, n.conname) END,
		       pg_get_constraintdef(n.oid)
			FROM pg_constraint n
			LEFT JOIN pg_class c ON c.oid = n.conrelid LEFT JOIN pg_type t ON t.oid = n.contypid
			WHERE COALESCE(c.relowner, t.typowner) = $1::regrole
		UNION ALL
		SELECT 'DROP INDEX ' || i.indexrelid::regclass, pg_get_indexdef(i.indexrelid)
			FROM pg_index i JOIN pg_class c ON c.oid = i.indrelid WHERE c.relowner = $1::regrole
		UNION ALL
		SELECT format('ALTER DOMAIN %s DROP DEFAULT', t.oid::regtype), pg_get_expr(t.typdefaultbin, 0)
			FROM pg_type t WHERE t.typowner = $1::regrole AND t.typdefaultbin IS NOT NULL
		UNION ALL
		SELECT format('DROP STATISTICS %I.%I', n.nspname, x.stxname), pg_get_statisticsobjdef(x.oid)
			FROM pg_statistic_ext x JOIN pg_namespace n ON n.oid = x.stxnamespace
			WHERE x.stxowner = $1::regrole`, s.role)
	if err != nil {
		return err
	}
	var drops []string
	for rows.Next() {
		var drop, expr string
		if err := rows.Scan(&drop, &expr); err != nil {
			_ = rows.Close()
			return err
		}
		if name := forbiddenIdentifier(expr); name != "" {
			drops = append(drops, drop)
			found = append(found, "expression calling "+name)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, drop := range drops {
		if _, err := s.admin.ExecContext(ctx, drop); err != nil {
			return fmt.Errorf("%s: %w", drop, err)
		}
	}

	if len(found) > 0 {
		return fmt.Errorf("migrations may not create functions, operators, triggers, policies, views or rules, or call server functions; removed: %s", strings.Join(found, ", "))
	}
	return nil
}

// close gives everything the role owns back to the application and drops it.
func (s *migrationSandbox) close(ctx context.Context) error {
	ctx = context.WithoutCancel(ctx)
	if s.db != nil {
		_ = s.db.Close()
	}
	for _, stmt := range []string{
		"ALTER ROLE " + s.role + " NOLOGIN",
		"REASSIGN OWNED BY " + s.role + " TO CURRENT_USER",
		"DROP OWNED BY " + s.role,
		"DROP ROLE " + s.role,
	} {
		if _, err := s.admin.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("remove the restricted migration role %s: %w", s.role, err)
		}
	}
	return nil
}

func forbiddenIdentifier(expr string) string {
	toks, err := lexSQL(expr)
	if err != nil {
		return "an unreadable expression"
	}
	for _, t := range toks {
		if t.kind != sqlTokWord && t.kind != sqlTokQuotedIdent {
			continue
		}
		for _, p := range forbiddenSQLIdentifierPrefixes {
			if strings.HasPrefix(t.text, p) {
				return t.text
			}
		}
	}
	return ""
}

func scanStrings(rows *sql.Rows) ([]string, error) {
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func quoteLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
