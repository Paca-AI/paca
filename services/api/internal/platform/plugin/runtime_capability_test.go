package plugin

import (
	"slices"
	"testing"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

// GHSA-q6g7-6rw4-r4ff MED-04: the runtime gives a privileged capability only
// to a plugin whose record holds the approval, whatever its manifest says.
func TestPrivilegedCapabilitiesNeedTheGrant(t *testing.T) {
	declared := plugindom.Plugin{
		Name: "com.example.p",
		Manifest: plugindom.PluginManifest{
			Permissions: []string{plugindom.PermissionSendEmail, plugindom.PermissionPasswordSetToken},
			Backend: &plugindom.BackendManifest{
				RequestedSensitiveFields: []string{"users.password_hash"},
				AllowedOutboundDomains:   []string{"api.example.com", " * "},
			},
		},
	}
	approved := declared
	approved.GrantedConfigKeys = declared.Manifest.RestrictedCapabilities()

	for _, permission := range declared.Manifest.Permissions {
		if hasApprovedPermission(declared, permission) {
			t.Errorf("%s usable without approval", permission)
		}
		if !hasApprovedPermission(approved, permission) {
			t.Errorf("%s not usable once approved", permission)
		}
	}
	if isRequestedSensitiveField(declared, "", "users", "password_hash") {
		t.Error("users.password_hash readable without approval")
	}
	if !isRequestedSensitiveField(approved, "", "users", "password_hash") {
		t.Error("users.password_hash not readable once approved")
	}
	if got := outboundDomains(declared); !slices.Equal(got, []string{"api.example.com"}) {
		t.Errorf("unapproved fetch allowlist = %q, want the named host only", got)
	}
	if got := outboundDomains(approved); !manifestAllowsAnyHost(got) {
		t.Errorf("approved fetch allowlist = %q, want any host", got)
	}
}
