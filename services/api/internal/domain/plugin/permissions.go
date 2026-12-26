package plugindom

import (
	"slices"
	"strings"
)

// The privileged capabilities an administrator has to approve before a plugin
// gets them. A manifest only asks; the runtime gives a capability to a plugin
// whose record holds the approval (Plugin.GrantedConfigKeys, which keeps the
// name it had when the encryption key was the only one).
const (
	// ConfigKeyEncryption is the platform's encryption key, which decrypts
	// stored secrets (backend.allowedConfigKeys).
	ConfigKeyEncryption = "ENCRYPTION_KEY"
	// PermissionPasswordSetToken lets a plugin mint a token that sets a
	// user's password (permissions).
	PermissionPasswordSetToken = "users.password_set_token.issue"
	// PermissionSendEmail lets a plugin send mail through any server it names
	// (permissions).
	PermissionSendEmail = "email.send"
	// CapabilityAnyHost lets paca.fetch call every public host
	// (the "*" entry of backend.allowedOutboundDomains).
	CapabilityAnyHost = "outbound:*"
	// sensitiveFieldPrefix precedes an entry of
	// backend.requestedSensitiveFields.
	sensitiveFieldPrefix = "sensitive_field:"
)

// SensitiveFieldCapability names the access to one secret column that belongs
// to the core ("table.column") or another plugin ("pluginID:table.column").
func SensitiveFieldCapability(field string) string {
	return sensitiveFieldPrefix + strings.ToLower(field)
}

// RestrictedCapabilities returns the capabilities the manifest asks for that
// need an administrator's approval.
func (m PluginManifest) RestrictedCapabilities() []string {
	var out []string
	add := func(capability string) {
		if !slices.Contains(out, capability) {
			out = append(out, capability)
		}
	}
	if b := m.Backend; b != nil {
		if slices.Contains(b.AllowedConfigKeys, ConfigKeyEncryption) {
			add(ConfigKeyEncryption)
		}
		for _, field := range b.RequestedSensitiveFields {
			add(SensitiveFieldCapability(field))
		}
		for _, domain := range b.AllowedOutboundDomains {
			switch {
			case strings.TrimSpace(domain) == "*":
				add(CapabilityAnyHost)
			case strings.HasPrefix(strings.TrimSpace(domain), "*."):
				add(WildcardCapability(domain))
			}
		}
	}
	for _, perm := range m.Permissions {
		if perm == PermissionPasswordSetToken || perm == PermissionSendEmail {
			add(perm)
		}
	}
	return out
}

// ResolveCapabilities splits the capabilities the manifest needs approval for
// into those approved, now or earlier, and those still waiting. One the
// manifest no longer asks for is dropped.
func (m PluginManifest) ResolveCapabilities(granted, approved []string) (grant, pending []string) {
	for _, capability := range m.RestrictedCapabilities() {
		if slices.Contains(granted, capability) || slices.Contains(approved, capability) {
			grant = append(grant, capability)
		} else {
			pending = append(pending, capability)
		}
	}
	return grant, pending
}
