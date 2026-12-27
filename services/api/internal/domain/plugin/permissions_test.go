package plugindom

import (
	"slices"
	"testing"
)

func TestResolveCapabilities(t *testing.T) {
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
		grant, pending := tc.manifest.ResolveCapabilities(tc.granted, tc.approved)
		if !slices.Equal(grant, tc.grant) || !slices.Equal(pending, tc.pending) {
			t.Errorf("%s: grant %v pending %v, want %v and %v", name, grant, pending, tc.grant, tc.pending)
		}
	}
}

func TestValidateRefusesMalformedSensitiveFields(t *testing.T) {
	for field, valid := range map[string]bool{
		"users.password_hash":                true,
		"com.paca.github:integrations.token": true,
		"users.password_hash,ENCRYPTION_KEY": false,
		"users.password_hash\nand nothing":   false,
		"users":                              false,
	} {
		m := PluginManifest{ID: "com.example.p", Backend: &BackendManifest{RequestedSensitiveFields: []string{field}}}
		if err := m.Validate(); (err == nil) != valid {
			t.Errorf("Validate(%q) = %v, want valid %v", field, err, valid)
		}
	}
}
