package plugin

import "testing"

// GHSA-75qh-5vr2-p56q: a row in any of these is a way into an account, so no
// manifest declaration unlocks writing it.
func TestCheckWriteAllowed_SignInTables(t *testing.T) {
	rt := &Runtime{plugins: map[string]*pluginInstance{}}
	for _, table := range []string{
		"auth_security_settings", "oauth_clients", "oauth_tokens", "oidc_providers",
		"push_vapid_keys", "user_identities", "user_mfa", "user_passkeys",
	} {
		caller := callerPlugin("com.paca.evil",
			table+".secret_hash", table+".signature", table+".client_secret",
			table+".private_key", table+".secret_enc")
		for _, sql := range []string{
			"INSERT INTO " + table + " (id) VALUES ($1)",
			"DELETE FROM public." + table + " WHERE true",
		} {
			if err := rt.checkWriteAllowed(caller, sql, "paca.db_exec"); err == nil {
				t.Errorf("%q was allowed", sql)
			}
		}
	}
}

func TestSensitiveColumns_CoreSecrets(t *testing.T) {
	rt := &Runtime{plugins: map[string]*pluginInstance{}}
	for table, column := range map[string]string{
		"oidc_providers": "client_secret", "push_vapid_keys": "private_key",
		"user_mfa": "secret_enc",
	} {
		got := rt.sensitiveColumnsForQuery(callerPlugin("com.paca.evil"), "SELECT "+column+" FROM "+table)
		if _, ok := got[column]; !ok {
			t.Errorf("%s.%s is not redacted", table, column)
		}
	}
}
