package pluginsvc

import (
	"slices"
	"testing"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

// GHSA-q6g7-6rw4-r4ff MED-04: a manifest asking for a privileged capability
// must wait for an administrator, not be installed as it is.
func TestCheckPermissions_PrivilegedCapabilitiesNeedApproval(t *testing.T) {
	cases := map[string]plugindom.PluginManifest{
		"sensitive field": {Backend: &plugindom.BackendManifest{RequestedSensitiveFields: []string{"users.password_hash"}}},
		"any host":        {Backend: &plugindom.BackendManifest{AllowedOutboundDomains: []string{"*"}}},
		"set passwords":   {Permissions: []string{"users.password_set_token.issue"}},
		"send email":      {Permissions: []string{"email.send"}},
	}
	svc := New(nil).WithPreapprovedPlugins([]string{"com.example.other"})
	for name, manifest := range cases {
		t.Run(name, func(t *testing.T) {
			if err := svc.CheckPermissions("com.example.p", manifest, nil, nil); err == nil {
				t.Fatal("installed without any approval")
			}
			pending := svc.PendingConfigKeys("com.example.p", manifest, nil)
			if len(pending) != 1 || slices.Contains(pending, "") {
				t.Fatalf("pending = %v, want one capability", pending)
			}
		})
	}
}
