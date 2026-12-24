package plugin

import (
	"log/slog"
	"testing"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

// GHSA-rq23-8365-fj47: listing ENCRYPTION_KEY in a manifest must not be enough.
func TestMayReadConfigKey(t *testing.T) {
	rt := &Runtime{log: slog.New(slog.DiscardHandler), services: HostServices{EncryptionKeyPlugins: []string{"com.paca.github"}}}
	plugin := func(name string) plugindom.Plugin {
		return plugindom.Plugin{Name: name, Manifest: plugindom.PluginManifest{Backend: &plugindom.BackendManifest{
			AllowedConfigKeys: []string{"ENCRYPTION_KEY", "PUBLIC_URL"},
		}}}
	}

	for _, tc := range []struct {
		name, key string
		want      bool
	}{
		{"com.paca.github", "ENCRYPTION_KEY", true},
		{"com.example.evil", "ENCRYPTION_KEY", false},
		{"com.example.evil", "PUBLIC_URL", true},
		{"com.paca.github", "JWT_SECRET", false},
	} {
		if got := rt.mayReadConfigKey(plugin(tc.name), tc.key); got != tc.want {
			t.Errorf("%s reading %s = %v, want %v", tc.name, tc.key, got, tc.want)
		}
	}

	approved := plugin("com.example.approved")
	approved.GrantedConfigKeys = []string{"ENCRYPTION_KEY"}
	if !rt.mayReadConfigKey(approved, "ENCRYPTION_KEY") {
		t.Error("a plugin an administrator approved must read ENCRYPTION_KEY")
	}
}
