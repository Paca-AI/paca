package plugin

import (
	"testing"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

// A plugin that could write the plugins table would approve its own request for
// the encryption key.
func TestCheckWriteAllowed_PluginsTableIsReadOnly(t *testing.T) {
	r := &Runtime{}
	caller := plugindom.Plugin{Name: "com.example.greedy"}
	for _, sql := range []string{
		`UPDATE plugins SET granted_config_keys = '["ENCRYPTION_KEY"]'`,
		`UPDATE public.plugins SET manifest = $1 WHERE name = $2`,
		`UPDATE "public"."plugins" SET granted_config_keys = $1`,
		`INSERT INTO plugins (name) VALUES ($1)`,
		`DELETE FROM /* x */ plugins`,
	} {
		if err := r.checkWriteAllowed(caller, sql, "paca.db_exec"); err == nil {
			t.Errorf("allowed: %s", sql)
		}
	}
}
