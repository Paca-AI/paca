package e2e_test

import (
	"net/http"
	"strings"
	"testing"

	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

// GHSA-q6g7 HIGH-08: a plugin route is served from the app's own origin and the
// plugin picks the Content-Type and body, so the host must keep a browser from
// running whatever comes back.
func TestE2E_PluginProxy_ResponsesAreNotActiveContent(t *testing.T) {
	p := newPluginRuntimeE2EEnv(t, pluginrt.DefaultResourceLimits())
	admin := p.issueAdminToken(t)
	const name = "com.paca.e2e-active-content"
	p.installAndLoad(t, admin, name, []map[string]any{
		{"method": "GET", "path": "/page", "middlewares": []any{}},
		{"method": "GET", "path": "/script", "middlewares": []any{}},
		{"method": "GET", "path": "/hello", "middlewares": []any{}},
	}, true)

	get := func(path string) http.Header {
		resp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins/"+name+path, "", nil)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		csp := resp.Header.Get("Content-Security-Policy")
		if !strings.HasPrefix(csp, "sandbox;") || !strings.Contains(csp, "default-src 'none'") {
			t.Errorf("%s: Content-Security-Policy = %q, want a sandbox that loads nothing", path, csp)
		}
		if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q, want nosniff", path, got)
		}
		return resp.Header
	}

	if got := get("/page").Get("Service-Worker-Allowed"); got != "" {
		t.Errorf("Service-Worker-Allowed = %q, want it dropped", got)
	}
	if got := get("/script").Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Errorf("script Content-Type = %q, want text/plain", got)
	}
	// Ordinary JSON responses keep their type.
	if got := get("/hello").Get("Content-Type"); got != "application/json" {
		t.Errorf("JSON Content-Type = %q, want application/json", got)
	}
}

// GHSA-q6g7 HIGH-08: the web app and the MCP server both import() the manifest's
// remoteEntryUrl, so a manifest naming anything but a plugin bundle is refused.
func TestE2E_PluginInstall_RejectsUnsafeRemoteEntryURL(t *testing.T) {
	p := newPluginRuntimeE2EEnv(t, pluginrt.DefaultResourceLimits())
	admin := p.issueAdminToken(t)

	install := func(name string, extra map[string]any) int {
		manifest := map[string]any{"id": name, "displayName": name, "version": "1.0.0"}
		for k, v := range extra {
			manifest[k] = v
		}
		resp := p.doPlugin(t, http.MethodPost, "/api/v1/admin/plugins", admin,
			map[string]any{"name": name, "version": "1.0.0", "manifest": manifest, "enabled": true})
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode
	}

	cases := map[string]map[string]any{
		"proxy":    {"frontend": map[string]any{"remoteEntryUrl": "/api/v1/plugins/com.paca.x/entry.js"}},
		"data":     {"frontend": map[string]any{"remoteEntryUrl": "data:text/javascript,alert(1)"}},
		"mcpfile":  {"mcp": map[string]any{"remoteEntryUrl": "file:///tmp/mcp.js"}},
		"mcpplain": {"mcp": map[string]any{"remoteEntryUrl": "http://evil.example.com/mcp.js"}},
	}
	for label, extra := range cases {
		if got := install("com.paca.bad-"+label, extra); got != http.StatusBadRequest {
			t.Errorf("%s: install status = %d, want 400", label, got)
		}
	}

	if got := install("com.paca.good", map[string]any{
		"frontend": map[string]any{"remoteEntryUrl": "/plugins/com.paca.good/assets/remoteEntry.js"},
		"mcp":      map[string]any{"remoteEntryUrl": "/plugins-mcp/com.paca.good/mcp.js"},
	}); got != http.StatusCreated {
		t.Errorf("bundled URLs: install status = %d, want 201", got)
	}
}
