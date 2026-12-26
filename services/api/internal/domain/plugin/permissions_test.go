package plugindom

import (
	"slices"
	"testing"
)

func TestResolveConfigKeys(t *testing.T) {
	asks := PluginManifest{Backend: &BackendManifest{AllowedConfigKeys: []string{"PUBLIC_URL", ConfigKeyEncryption}}}
	key := []string{ConfigKeyEncryption}
	for name, tc := range map[string]struct {
		manifest          PluginManifest
		granted, approved []string
		grant, pending    []string
	}{
		"asking is not enough":          {manifest: asks, pending: key},
		"approved now":                  {manifest: asks, approved: key, grant: key},
		"approved earlier":              {manifest: asks, granted: key, grant: key},
		"unrelated approval":            {manifest: asks, approved: []string{"JWT_SECRET"}, pending: key},
		"not requested is never stored": {manifest: PluginManifest{}, granted: key, approved: key},
	} {
		grant, pending := tc.manifest.ResolveConfigKeys(tc.granted, tc.approved)
		if !slices.Equal(grant, tc.grant) || !slices.Equal(pending, tc.pending) {
			t.Errorf("%s: grant %v pending %v, want %v and %v", name, grant, pending, tc.grant, tc.pending)
		}
	}
}
