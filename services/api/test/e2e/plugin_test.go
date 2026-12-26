package e2e_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	jwttoken "github.com/Paca-AI/api/internal/platform/token"
	pgRepo "github.com/Paca-AI/api/internal/repository/postgres"
	pluginsvc "github.com/Paca-AI/api/internal/service/plugin"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	"github.com/Paca-AI/api/internal/transport/http/router"
)

// ---------------------------------------------------------------------------
// Plugin e2e environment
// ---------------------------------------------------------------------------

type pluginE2EEnv struct {
	base   string
	client *http.Client
	env    *e2eEnv
}

func newPluginE2EEnv(t *testing.T) *pluginE2EEnv {
	t.Helper()

	env := newE2EEnv(t)
	db := env.db

	authorizer := pgRepo.NewIAMAuthorizer(db)
	pluginRepo := pgRepo.NewPluginRepository(db)
	pluginService := pluginsvc.New(pluginRepo)
	pluginHandler := handler.NewPluginHandler(pluginService, nil, env.projectRepo)

	tm := jwttoken.New(e2eJWTSecret, e2eAccessTTL, e2eRefreshTTL)

	engine := router.New(router.Deps{
		TokenManager: tm,
		IAM:          authorizer,
		Health:       handler.NewHealthHandler(),
		Plugin:       pluginHandler,
		Log:          slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelWarn})),
	})

	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second}

	return &pluginE2EEnv{
		base:   srv.URL,
		client: client,
		env:    env,
	}
}

// issueAdminToken mints a JWT for an admin user seeded in the base env.
func (p *pluginE2EEnv) issueAdminToken(t *testing.T) string {
	t.Helper()
	seedUser(t, p.env, "plugin-admin", "Admin1234!", "Plugin Admin")
	// The account must actually hold the ADMIN role: authorization grants only
	// what the caller's role row stores, never anything implied by the "ADMIN"
	// name in the token below.
	assignPlatformRole(t, p.env, "plugin-admin", "ADMIN")
	admin, err := p.env.userRepo.FindByUsername(p.env.ctx, "plugin-admin")
	if err != nil {
		t.Fatalf("find admin user: %v", err)
	}
	token, err := jwttoken.New(e2eJWTSecret, e2eAccessTTL, e2eRefreshTTL).
		IssueAccess(admin.ID.String(), admin.Username, "ADMIN", "fam-plugin-admin", false)
	if err != nil {
		t.Fatalf("issue admin token: %v", err)
	}
	return token
}

// issueUserToken mints a JWT for a regular user seeded in the base env.
func (p *pluginE2EEnv) issueUserToken(t *testing.T) string {
	t.Helper()
	seedUser(t, p.env, "plugin-user", "User1234!", "Plugin User")
	u, err := p.env.userRepo.FindByUsername(p.env.ctx, "plugin-user")
	if err != nil {
		t.Fatalf("find user: %v", err)
	}
	token, err := jwttoken.New(e2eJWTSecret, e2eAccessTTL, e2eRefreshTTL).
		IssueAccess(u.ID.String(), u.Username, "USER", "fam-plugin-user", false)
	if err != nil {
		t.Fatalf("issue user token: %v", err)
	}
	return token
}

// doPlugin sends an authenticated request to the plugin test server.
func (p *pluginE2EEnv) doPlugin(t *testing.T, method, path, token string, body any) *http.Response {
	t.Helper()
	var req *http.Request
	var err error
	if body != nil {
		req, err = http.NewRequestWithContext(context.Background(), method, p.base+path, jsonBody(t, body))
	} else {
		req, err = http.NewRequestWithContext(context.Background(), method, p.base+path, http.NoBody)
	}
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	return resp
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func installPluginViaAPI(t *testing.T, p *pluginE2EEnv, token, name string) string {
	t.Helper()
	payload := map[string]any{
		"name":    name,
		"version": "1.0.0",
		"manifest": map[string]any{
			"id":          name,
			"displayName": name,
			"version":     "1.0.0",
		},
		"enabled": true,
	}
	resp := p.doPlugin(t, http.MethodPost, "/api/v1/admin/plugins", token, payload)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusCreated)
	var env envelope
	decodeJSON(t, resp, &env)
	data := assertDataMap(t, env)
	id, _ := data["id"].(string)
	return id
}

// ---------------------------------------------------------------------------
// GET /api/v1/plugins
// ---------------------------------------------------------------------------

func TestE2EPlugin_ListPlugins_AllowsAnonymous(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)

	resp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins", "", nil)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusOK)
}

func TestE2EPlugin_ListPlugins_EmptyInitially(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueUserToken(t)

	resp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins", token, nil)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusOK)

	var env envelope
	decodeJSON(t, resp, &env)
	data := assertDataMap(t, env)
	plugins, _ := data["plugins"].([]any)
	if len(plugins) != 0 {
		t.Errorf("expected 0 plugins in fresh DB, got %d", len(plugins))
	}
}

// ---------------------------------------------------------------------------
// POST /api/v1/admin/plugins  (install)
// ---------------------------------------------------------------------------

func TestE2EPlugin_Install_RequiresAuth(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)

	payload := map[string]any{
		"name": "com.paca.test", "version": "1.0.0",
		"manifest": map[string]any{"id": "com.paca.test", "displayName": "Test", "version": "1.0.0"},
		"enabled":  true,
	}
	resp := p.doPlugin(t, http.MethodPost, "/api/v1/admin/plugins", "", payload)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusUnauthorized)
}

func TestE2EPlugin_Install_Success(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)

	id := installPluginViaAPI(t, p, token, "com.paca.e2e-install")
	if id == "" {
		t.Fatal("expected non-empty plugin id after install")
	}

	// Verify it appears in the list.
	listResp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins", token, nil)
	defer func() { _ = listResp.Body.Close() }()
	assertStatus(t, listResp, http.StatusOK)
	var listEnv envelope
	decodeJSON(t, listResp, &listEnv)
	listData := assertDataMap(t, listEnv)
	plugins, _ := listData["plugins"].([]any)
	if len(plugins) != 1 {
		t.Errorf("expected 1 plugin after install, got %d", len(plugins))
	}
}

func TestE2EPlugin_Install_KeepsManifestTranslations(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)

	const name = "com.paca.translated"
	labels := map[string]any{"hu": "Idő", "pt-BR": "Tempo"}
	descriptions := map[string]any{"hu": "Láthatja az időt"}
	installResp := p.doPlugin(t, http.MethodPost, "/api/v1/admin/plugins", token, map[string]any{
		"name": name, "version": "1.0.0", "enabled": true,
		"manifest": map[string]any{
			"id": name, "displayName": "Translated", "version": "1.0.0",
			"frontend": map[string]any{
				"remoteEntryUrl":  "/plugins/translated/assets/remoteEntry.js",
				"extensionPoints": []any{map[string]any{"point": "project.page", "component": "Page", "label": "Time", "labels": labels}},
				"navItems":        []any{map[string]any{"scope": "project", "slug": "time", "component": "Page", "label": "Time", "labels": labels}},
			},
			"customPermissions": []any{map[string]any{
				"key": "translated:read", "label": "Time", "labels": labels,
				"description": "See the time", "descriptions": descriptions,
			}},
		},
	})
	defer func() { _ = installResp.Body.Close() }()
	assertStatus(t, installResp, http.StatusCreated)

	listResp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins", token, nil)
	defer func() { _ = listResp.Body.Close() }()
	assertStatus(t, listResp, http.StatusOK)
	var body struct {
		Data struct {
			Plugins []struct {
				Manifest struct {
					Frontend struct {
						ExtensionPoints []map[string]any `json:"extensionPoints"`
						NavItems        []map[string]any `json:"navItems"`
					} `json:"frontend"`
					CustomPermissions []map[string]any `json:"customPermissions"`
				} `json:"manifest"`
			} `json:"plugins"`
		} `json:"data"`
	}
	decodeJSON(t, listResp, &body)
	if len(body.Data.Plugins) != 1 {
		t.Fatalf("expected 1 plugin, got %d", len(body.Data.Plugins))
	}
	manifest := body.Data.Plugins[0].Manifest
	for what, items := range map[string][]map[string]any{
		"extensionPoints":   manifest.Frontend.ExtensionPoints,
		"navItems":          manifest.Frontend.NavItems,
		"customPermissions": manifest.CustomPermissions,
	} {
		if len(items) != 1 || !reflect.DeepEqual(items[0]["labels"], labels) {
			t.Errorf("%s = %v, want labels %v", what, items, labels)
		}
	}
	if got := manifest.CustomPermissions[0]["descriptions"]; !reflect.DeepEqual(got, descriptions) {
		t.Errorf("descriptions = %v, want %v", got, descriptions)
	}
}

func TestE2EPlugin_Install_DuplicateName_409(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)

	installPluginViaAPI(t, p, token, "com.paca.dup-e2e")

	payload := map[string]any{
		"name": "com.paca.dup-e2e", "version": "2.0.0",
		"manifest": map[string]any{"id": "com.paca.dup-e2e", "displayName": "Dup", "version": "2.0.0"},
		"enabled":  true,
	}
	resp := p.doPlugin(t, http.MethodPost, "/api/v1/admin/plugins", token, payload)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusConflict)
	assertErrorCode(t, resp, "PLUGIN_NAME_TAKEN")
}

func TestE2EPlugin_Install_MissingFields_400(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)

	// Missing 'name' field.
	payload := map[string]any{
		"version":  "1.0.0",
		"manifest": map[string]any{"id": "com.paca.noname", "displayName": "No Name", "version": "1.0.0"},
	}
	resp := p.doPlugin(t, http.MethodPost, "/api/v1/admin/plugins", token, payload)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusBadRequest)
}

// ---------------------------------------------------------------------------
// PATCH /api/v1/admin/plugins/:pluginId (update)
// ---------------------------------------------------------------------------

func TestE2EPlugin_Update_Success(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)

	id := installPluginViaAPI(t, p, token, "com.paca.update-e2e")

	payload := map[string]any{"version": "2.0.0"}
	resp := p.doPlugin(t, http.MethodPatch, fmt.Sprintf("/api/v1/admin/plugins/%s", id), token, payload)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusOK)

	var env envelope
	decodeJSON(t, resp, &env)
	data := assertDataMap(t, env)
	if data["version"] != "2.0.0" {
		t.Errorf("expected version 2.0.0, got %v", data["version"])
	}
}

func TestE2EPlugin_Update_NotFound_404(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)

	resp := p.doPlugin(t, http.MethodPatch,
		"/api/v1/admin/plugins/00000000-0000-0000-0000-000000000001", token,
		map[string]any{"version": "9.9.9"})
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusNotFound)
	assertErrorCode(t, resp, "PLUGIN_NOT_FOUND")
}

func TestE2EPlugin_Update_Disable(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)

	id := installPluginViaAPI(t, p, token, "com.paca.disable-e2e")

	disabled := false
	payload := map[string]any{"enabled": disabled}
	resp := p.doPlugin(t, http.MethodPatch, fmt.Sprintf("/api/v1/admin/plugins/%s", id), token, payload)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusOK)

	var env envelope
	decodeJSON(t, resp, &env)
	data := assertDataMap(t, env)
	if enabled, _ := data["enabled"].(bool); enabled {
		t.Error("expected plugin to be disabled")
	}
}

// ---------------------------------------------------------------------------
// DELETE /api/v1/admin/plugins/:pluginId
// ---------------------------------------------------------------------------

func TestE2EPlugin_Delete_Success(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)

	id := installPluginViaAPI(t, p, token, "com.paca.delete-e2e")

	resp := p.doPlugin(t, http.MethodDelete, fmt.Sprintf("/api/v1/admin/plugins/%s", id), token, nil)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusNoContent)

	// Verify it's gone from the list.
	listResp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins", token, nil)
	defer func() { _ = listResp.Body.Close() }()
	assertStatus(t, listResp, http.StatusOK)
	var listEnv envelope
	decodeJSON(t, listResp, &listEnv)
	listData := assertDataMap(t, listEnv)
	plugins, _ := listData["plugins"].([]any)
	if len(plugins) != 0 {
		t.Errorf("expected 0 plugins after delete, got %d", len(plugins))
	}
}

func TestE2EPlugin_Delete_NotFound_404(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)

	resp := p.doPlugin(t, http.MethodDelete,
		"/api/v1/admin/plugins/00000000-0000-0000-0000-000000000002", token, nil)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusNotFound)
	assertErrorCode(t, resp, "PLUGIN_NOT_FOUND")
}

// ---------------------------------------------------------------------------
// PATCH /api/v1/admin/plugin-extension-settings
// ---------------------------------------------------------------------------

func TestE2EPlugin_UpdateExtensionSetting_Success(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	adminToken := p.issueAdminToken(t)

	pluginID := installPluginViaAPI(t, p, adminToken, "com.paca.pref-e2e")

	payload := map[string]any{
		"plugin_id":       pluginID,
		"extension_point": "task.detail.section",
		"settings":        map[string]any{"order": 2, "hidden": false},
	}
	resp := p.doPlugin(t, http.MethodPatch, "/api/v1/admin/plugin-extension-settings", adminToken, payload)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusOK)

	var env envelope
	decodeJSON(t, resp, &env)
	data := assertDataMap(t, env)
	if data["extension_point"] != "task.detail.section" {
		t.Errorf("unexpected extension_point: %v", data["extension_point"])
	}
}

func TestE2EPlugin_UpdateExtensionSetting_RequiresAuth(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)

	resp := p.doPlugin(t, http.MethodPatch, "/api/v1/admin/plugin-extension-settings", "", map[string]any{})
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusUnauthorized)
}

func TestE2EPlugin_UpdateExtensionSetting_RequiresAdmin(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	userToken := p.issueUserToken(t)

	resp := p.doPlugin(t, http.MethodPatch, "/api/v1/admin/plugin-extension-settings", userToken, map[string]any{})
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusForbidden)
}

// ---------------------------------------------------------------------------
// Full lifecycle: install → list → update → delete
// ---------------------------------------------------------------------------

func TestE2EPlugin_FullLifecycle(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)

	const pluginName = "com.paca.lifecycle-e2e"

	// 1. Install.
	id := installPluginViaAPI(t, p, token, pluginName)
	if id == "" {
		t.Fatal("install: expected non-empty plugin id")
	}

	// 2. List — should contain exactly 1.
	listResp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins", token, nil)
	defer func() { _ = listResp.Body.Close() }()
	assertStatus(t, listResp, http.StatusOK)
	var listEnv envelope
	decodeJSON(t, listResp, &listEnv)
	listData := assertDataMap(t, listEnv)
	plugins, _ := listData["plugins"].([]any)
	if len(plugins) != 1 {
		t.Fatalf("expected 1 plugin after install, got %d", len(plugins))
	}

	// 3. Update version.
	updateResp := p.doPlugin(t, http.MethodPatch, fmt.Sprintf("/api/v1/admin/plugins/%s", id),
		token, map[string]any{"version": "1.1.0"})
	assertStatus(t, updateResp, http.StatusOK)
	var updateEnv envelope
	decodeJSON(t, updateResp, &updateEnv)
	updateData := assertDataMap(t, updateEnv)
	_ = updateResp.Body.Close()
	if updateData["version"] != "1.1.0" {
		t.Errorf("expected version 1.1.0, got %v", updateData["version"])
	}

	// 4. Save extension setting (admin-only).
	prefResp := p.doPlugin(t, http.MethodPatch, "/api/v1/admin/plugin-extension-settings", token,
		map[string]any{
			"plugin_id":       id,
			"extension_point": "sidebar.project.section",
			"settings":        map[string]any{"order": 1},
		})
	assertStatus(t, prefResp, http.StatusOK)
	_ = prefResp.Body.Close()

	// 5. Delete.
	delResp := p.doPlugin(t, http.MethodDelete, fmt.Sprintf("/api/v1/admin/plugins/%s", id), token, nil)
	assertStatus(t, delResp, http.StatusNoContent)
	_ = delResp.Body.Close()

	// 6. List — should be empty again.
	list2Resp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins", token, nil)
	defer func() { _ = list2Resp.Body.Close() }()
	assertStatus(t, list2Resp, http.StatusOK)
	var list2Env envelope
	decodeJSON(t, list2Resp, &list2Env)
	list2Data := assertDataMap(t, list2Env)
	plugins2, _ := list2Data["plugins"].([]any)
	if len(plugins2) != 0 {
		t.Errorf("expected empty plugin list after delete, got %d", len(plugins2))
	}
}

// ---------------------------------------------------------------------------
// Multi-plugin: list returns all installed plugins
// ---------------------------------------------------------------------------

func TestE2EPlugin_ListPlugins_Multiple(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)

	installPluginViaAPI(t, p, token, "com.paca.multi-1")
	installPluginViaAPI(t, p, token, "com.paca.multi-2")
	installPluginViaAPI(t, p, token, "com.paca.multi-3")

	listResp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins", token, nil)
	defer func() { _ = listResp.Body.Close() }()
	assertStatus(t, listResp, http.StatusOK)

	var listEnv envelope
	decodeJSON(t, listResp, &listEnv)
	listData := assertDataMap(t, listEnv)
	plugins, _ := listData["plugins"].([]any)
	if len(plugins) != 3 {
		t.Errorf("expected 3 plugins, got %d", len(plugins))
	}
}

// A plugin that asks for ENCRYPTION_KEY is installed only once an
// administrator approves it, and the approval is stored.
func TestE2EPlugin_Install_EncryptionKeyNeedsApproval(t *testing.T) {
	t.Parallel()
	p := newPluginE2EEnv(t)
	token := p.issueAdminToken(t)
	payload := map[string]any{
		"name":    "com.paca.e2e-vault",
		"version": "1.0.0",
		"manifest": map[string]any{
			"id": "com.paca.e2e-vault", "displayName": "Vault", "version": "1.0.0",
			"backend": map[string]any{"allowedConfigKeys": []string{"ENCRYPTION_KEY"}},
		},
		"enabled": false,
	}
	list := func() []any {
		resp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins", token, nil)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		var env envelope
		decodeJSON(t, resp, &env)
		plugins, _ := assertDataMap(t, env)["plugins"].([]any)
		return plugins
	}

	refused := p.doPlugin(t, http.MethodPost, "/api/v1/admin/plugins", token, payload)
	defer func() { _ = refused.Body.Close() }()
	assertStatus(t, refused, http.StatusConflict)
	if plugins := list(); len(plugins) != 0 {
		t.Fatalf("a refused install must leave nothing behind: %v", plugins)
	}

	payload["approved_config_keys"] = []string{"ENCRYPTION_KEY"}
	approved := p.doPlugin(t, http.MethodPost, "/api/v1/admin/plugins", token, payload)
	defer func() { _ = approved.Body.Close() }()
	assertStatus(t, approved, http.StatusCreated)

	plugins := list()
	if len(plugins) != 1 {
		t.Fatalf("plugins = %v", plugins)
	}
	got, _ := plugins[0].(map[string]any)
	if granted, _ := got["granted_config_keys"].([]any); len(granted) != 1 || granted[0] != "ENCRYPTION_KEY" {
		t.Errorf("granted_config_keys = %v", got["granted_config_keys"])
	}
	if _, pending := got["pending_config_keys"]; pending {
		t.Errorf("nothing should be pending: %v", got["pending_config_keys"])
	}

	// A later version that stops asking loses the grant, and asking again needs
	// a new approval, which the update stores.
	path := "/api/v1/admin/plugins/" + got["id"].(string)
	asking := payload["manifest"]
	patch := func(body map[string]any, want int) {
		t.Helper()
		resp := p.doPlugin(t, http.MethodPatch, path, token, body)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, want)
	}
	stored := func() []any {
		t.Helper()
		plugin, _ := list()[0].(map[string]any)
		granted, _ := plugin["granted_config_keys"].([]any)
		return granted
	}
	patch(map[string]any{"version": "1.1.0", "manifest": map[string]any{
		"id": "com.paca.e2e-vault", "displayName": "Vault", "version": "1.1.0",
	}}, http.StatusOK)
	if granted := stored(); len(granted) != 0 {
		t.Errorf("a version that stops asking keeps %v", granted)
	}
	patch(map[string]any{"version": "1.2.0", "manifest": asking}, http.StatusConflict)
	patch(map[string]any{
		"version": "1.2.0", "manifest": asking,
		"approved_config_keys": []string{"ENCRYPTION_KEY"},
	}, http.StatusOK)
	if granted := stored(); len(granted) != 1 {
		t.Errorf("the approval given on update was not stored: %v", granted)
	}
}
