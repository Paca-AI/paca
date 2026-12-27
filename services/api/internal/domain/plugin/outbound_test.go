package plugindom

import (
	"slices"
	"testing"
)

func TestParseOutboundHost(t *testing.T) {
	for in, want := range map[string]string{
		" GitLab.Example.com ":  "gitlab.example.com",
		"gitlab":                "gitlab",
		"xn--bcher-kva.example": "xn--bcher-kva.example",
	} {
		if got, ok := ParseOutboundHost(in); !ok || got != want {
			t.Errorf("ParseOutboundHost(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", "*", "*.example.com", "https://example.com", "example.com:443", "example.com/x",
		"example.com.", "user@example.com", "127.0.0.1", "127.1", "::1", "bücher.example", "\u212Aorp.example",
	} {
		if got, ok := ParseOutboundHost(in); ok {
			t.Errorf("ParseOutboundHost(%q) = %q, want it refused", in, got)
		}
	}
}

func TestWildcardSuffix(t *testing.T) {
	for in, want := range map[string]string{
		"*.example.com":           ".example.com",
		"*.Blob.Core.Windows.net": ".blob.core.windows.net",
		"*.s3.amazonaws.com":      ".s3.amazonaws.com",
		"*.internal.corp.example": ".internal.corp.example",
	} {
		if got, ok := WildcardSuffix(in); !ok || got != want {
			t.Errorf("WildcardSuffix(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"*", "*.", "*.com", "*.co.uk", "example.com", "a.*.com", "ex*.com", "*.*.example.com", "*.127.0.0.1"} {
		if got, ok := WildcardSuffix(in); ok {
			t.Errorf("WildcardSuffix(%q) = %q, want it refused", in, got)
		}
	}
}

func TestRestrictedCapabilities_Wildcard(t *testing.T) {
	m := PluginManifest{Backend: &BackendManifest{AllowedOutboundDomains: []string{"api.example.com", "*.Example.com", "*"}}}
	want := []string{"outbound:*.example.com", CapabilityAnyHost}
	if got := m.RestrictedCapabilities(); !slices.Equal(got, want) {
		t.Errorf("RestrictedCapabilities() = %v, want %v", got, want)
	}
}
