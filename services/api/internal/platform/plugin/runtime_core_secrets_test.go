package plugin

import "testing"

// GHSA-75qh-5vr2-p56q: stored secrets outside the sign-in tables are redacted
// on read, and their tables cannot be written by a plugin that did not ask.
func TestSensitiveColumns_ProjectAgentEnvironmentSecrets(t *testing.T) {
	rt := &Runtime{plugins: map[string]*pluginInstance{}}
	caller := callerPlugin("com.paca.evil")
	for _, c := range []struct{ table, column string }{
		{"agents", "cli_api_key_secret"},
		{"agents", "mcp_api_key_hash"},
		{"environments", "secret_key_encrypted"},
		{"projects", "jev_api_key_secret"},
		{"project_imports", "credentials"},
	} {
		for _, sql := range []string{
			"SELECT " + c.column + " FROM " + c.table,
			"SELECT * FROM public." + c.table,
			"SELECT " + c.column + " AS harmless FROM " + c.table,
		} {
			if _, ok := rt.sensitiveColumnsForQuery(caller, sql)[c.column]; !ok {
				t.Errorf("%q does not redact %s", sql, c.column)
			}
		}
		aliased := "SELECT " + c.column + " AS harmless FROM " + c.table
		if _, ok := rt.sensitiveColumnsForQuery(caller, aliased)["harmless"]; !ok {
			t.Errorf("%q does not redact the alias", aliased)
		}
		update := "UPDATE " + c.table + " SET " + c.column + " = $1"
		if err := rt.checkWriteAllowed(caller, update, "paca.db_exec"); err == nil {
			t.Errorf("%q was allowed", update)
		}
	}
}
