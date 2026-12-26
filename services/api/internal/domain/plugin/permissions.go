package plugindom

import "slices"

// ConfigKeyEncryption is the platform's encryption key, which decrypts stored
// secrets. A plugin gets it only when its manifest asks for it (in
// backend.allowedConfigKeys) and an administrator approves.
const ConfigKeyEncryption = "ENCRYPTION_KEY"

// RestrictedConfigKeys returns the config keys the manifest asks for that need
// an administrator's approval.
func (m PluginManifest) RestrictedConfigKeys() []string {
	if m.Backend == nil || !slices.Contains(m.Backend.AllowedConfigKeys, ConfigKeyEncryption) {
		return nil
	}
	return []string{ConfigKeyEncryption}
}

// ResolveConfigKeys splits the keys the manifest needs approval for into those
// approved, now or earlier, and those still waiting. A key the manifest no
// longer asks for is dropped.
func (m PluginManifest) ResolveConfigKeys(granted, approved []string) (grant, pending []string) {
	for _, key := range m.RestrictedConfigKeys() {
		if slices.Contains(granted, key) || slices.Contains(approved, key) {
			grant = append(grant, key)
		} else {
			pending = append(pending, key)
		}
	}
	return grant, pending
}
