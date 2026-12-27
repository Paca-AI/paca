package plugindom

import "testing"

func TestPluginManifestValidate_RemoteEntryURL(t *testing.T) {
	allowed := []string{
		"", // no bundle
		"/plugins/com.paca.bdd/assets/remoteEntry.js",
		"/plugins/com.paca.bdd/assets/remoteEntry.js?v=2",
		"https://cdn.example.com/my-plugin/0.1.0/remoteEntry.js",
		"http://localhost:5173/assets/remoteEntry.js",
		"http://127.0.0.1:5174/remoteEntry.js",
		"http://[::1]:5174/remoteEntry.js",
		"http://paca.example.lan/plugins/com.paca.bdd/assets/remoteEntry.js",
	}
	refused := []string{
		"data:text/javascript,alert(1)",
		"blob:https://paca.example.com/1234",
		"javascript:alert(1)",
		"file:///tmp/remoteEntry.js",
		"remoteEntry.js",
		"//evil.example.com/plugins/x.js",
		"///evil.example.com/plugins/x.js",
		`/\evil.example.com/plugins/x.js`,
		"/\t/evil.example.com/plugins/x.js",
		"https:evil.example.com/x.js",
		"https:///x.js",
		"https://user:pw@cdn.example.com/x.js",
		"http://evil.example.com/x.js",
		"http://localhost.evil.example.com/x.js",
		"/api/v1/plugins/com.paca.bdd/entry.js",
		"/storage/bucket/upload.js",
		"/plugins-mcp/com.paca.bdd/mcp.js",
		"/plugins/../api/v1/plugins/x/entry.js",
		"/plugins/%2e%2e/api/v1/plugins/x/entry.js",
		"/plugins/..%2Fapi/v1/plugins/x/entry.js",
		"/plugins//x.js",
	}
	manifest := func(url string) PluginManifest {
		return PluginManifest{ID: "com.paca.bdd", Frontend: &FrontendManifest{RemoteEntryURL: url}}
	}
	for _, url := range allowed {
		if err := manifest(url).Validate(); err != nil {
			t.Errorf("Validate(%q) = %v, want it allowed", url, err)
		}
	}
	for _, url := range refused {
		if err := manifest(url).Validate(); err == nil {
			t.Errorf("Validate(%q) = nil, want it refused", url)
		}
	}

	// The MCP bundle has its own folder, and file:// is refused there too.
	for url, ok := range map[string]bool{
		"/plugins-mcp/com.paca.bdd/mcp.js":            true,
		"https://cdn.example.com/mcp.js":              true,
		"http://localhost:5174/mcp.js":                true,
		"/plugins/com.paca.bdd/assets/remoteEntry.js": false,
		"file:///tmp/mcp.js":                          false,
		"data:text/javascript,export%20default%20{}":  false,
	} {
		err := PluginManifest{ID: "com.paca.bdd", MCP: &MCPManifest{RemoteEntryURL: url}}.Validate()
		if (err == nil) != ok {
			t.Errorf("mcp Validate(%q) = %v, want allowed=%v", url, err, ok)
		}
	}
}
