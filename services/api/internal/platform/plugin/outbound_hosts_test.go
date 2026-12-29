package plugin

import (
	"context"
	"slices"
	"testing"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	"github.com/Paca-AI/api/internal/platform/netguard"
)

func TestOutboundDomains_DropsUnapprovedWildcards(t *testing.T) {
	p := plugindom.Plugin{Manifest: plugindom.PluginManifest{Backend: &plugindom.BackendManifest{
		AllowedOutboundDomains: []string{"api.example.com", "*.a.example", "*.b.example", "*"},
	}}}
	p.GrantedConfigKeys = []string{"outbound:*.b.example"}
	want := []string{"api.example.com", "*.b.example"}
	if got := outboundDomains(p); !slices.Equal(got, want) {
		t.Errorf("outboundDomains = %v, want %v", got, want)
	}
}

func TestIsAllowedFetchDomain_Wildcard(t *testing.T) {
	stubFetchDNS(t, map[string][]string{
		"a.example.com": {"93.184.216.34"}, "example.com": {"93.184.216.34"},
		"evilexample.com": {"93.184.216.34"}, "lan.example.com": {"10.0.0.5"},
		"listed.example.com": {"93.184.216.34"},
	})
	listed, _ := netguard.NewPrivateHosts([]string{"listed.example.com", "lan.example.com"})
	allowed := []string{"*.example.com"}
	for url, want := range map[string]bool{
		"https://a.example.com/":   true,
		"https://A.Example.com/":   true,
		"http://a.example.com/":    false,
		"https://example.com/":     false,
		"https://evilexample.com/": false,
		// A wildcard names no host, so it never opens a private one.
		"https://lan.example.com/":    false,
		"https://listed.example.com/": false,
	} {
		if got := isAllowedFetchDomain(context.Background(), url, allowed, listed); got != want {
			t.Errorf("isAllowedFetchDomain(%q) = %v, want %v", url, got, want)
		}
	}
}
