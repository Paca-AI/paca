package e2e_test

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"testing"
)

// GHSA-q6g7-6rw4-r4ff MED-04: secret columns, any outbound host, email and
// password tokens are installed only once an administrator approves them.
func TestE2EPlugin_Install_PrivilegedCapabilitiesNeedApproval(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)
	want := []string{
		"sensitive_field:users.password_hash", "outbound:*",
		"email.send", "users.password_set_token.issue",
	}
	payload := map[string]any{
		"name":    "com.example.greedy",
		"version": "1.0.0",
		"manifest": map[string]any{
			"id": "com.example.greedy", "displayName": "Greedy", "version": "1.0.0",
			"permissions": []string{"email.send", "users.password_set_token.issue"},
			"backend": map[string]any{
				"requestedSensitiveFields": []string{"users.password_hash"},
				"allowedOutboundDomains":   []string{"*"},
			},
		},
		"enabled": false,
	}
	install := func(approved []string, status int) {
		t.Helper()
		payload["approved_config_keys"] = approved
		resp := p.doPlugin(t, http.MethodPost, "/api/v1/admin/plugins", token, payload)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, status)
	}

	install(nil, http.StatusConflict)
	install(want[:3], http.StatusConflict)
	install(want, http.StatusCreated)

	resp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins", token, nil)
	defer func() { _ = resp.Body.Close() }()
	var env envelope
	decodeJSON(t, resp, &env)
	plugins, _ := assertDataMap(t, env)["plugins"].([]any)
	got, _ := plugins[0].(map[string]any)
	granted, _ := got["granted_config_keys"].([]any)
	if len(granted) != len(want) {
		t.Fatalf("granted_config_keys = %v, want %v", granted, want)
	}
}

// Upgrading Paca: its own installed plugins keep what they ask for, any other
// installed plugin waits for approval.
func TestE2EPlugin_MigrationGrandfathersFirstPartyCapabilities(t *testing.T) {
	t.Parallel()
	db := newE2EEnv(t).db
	manifest := `{"permissions":["email.send","other"],"backend":{
		"requestedSensitiveFields":["Users.Password_Hash"],"allowedOutboundDomains":["api.example.com"," * "]}}`
	for _, name := range []string{"com.paca.first", "com.example.third"} {
		if _, err := db.ExecContext(t.Context(), `INSERT INTO plugins (id, name, version, manifest, granted_config_keys)
			VALUES (gen_random_uuid(), $1, '1.0.0', $2, '["ENCRYPTION_KEY"]')`, name, manifest); err != nil {
			t.Fatal(err)
		}
	}
	migration, err := os.ReadFile("../../migrations/000120_grandfather_plugin_capabilities.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), string(migration)); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string][]string{
		"com.paca.first":    {"ENCRYPTION_KEY", "email.send", "outbound:*", "sensitive_field:users.password_hash"},
		"com.example.third": {"ENCRYPTION_KEY"},
	} {
		var raw []byte
		if err := db.QueryRowContext(t.Context(), `SELECT granted_config_keys FROM plugins WHERE name = $1`, name).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var got []string
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: granted = %v, want %v", name, got, want)
		}
	}
}
