package sso

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	ssodom "github.com/Paca-AI/api/internal/domain/sso"
	"github.com/Paca-AI/api/internal/platform/netguard"
)

func privateHosts(entries ...string) *netguard.PrivateHosts {
	hosts, _ := NewPrivateHosts(entries)
	return hosts
}

// countingServer answers 204 and counts the requests that reached it.
func countingServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func get(t *testing.T, client *http.Client, url string) error {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func TestCreateProvider_RefusesUnlistedPrivateIssuer(t *testing.T) {
	srv, hits := countingServer(t)
	svc, _, _ := newTestService(t, newFakeUsers())
	svc.WithPrivateHosts(nil)

	_, err := svc.CreateProvider(context.Background(), ssodom.ProviderInput{
		Slug: "corp", DisplayName: "Corp", IssuerURL: srv.URL, ClientID: "c", Enabled: true,
	})
	if !errors.Is(err, ssodom.ErrDiscoveryFailed) || !strings.Contains(err.Error(), "SSO_PRIVATE_HOSTS") {
		t.Fatalf("err = %v, want ErrDiscoveryFailed naming SSO_PRIVATE_HOSTS", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("the unlisted loopback issuer received %d requests", hits.Load())
	}
}

func TestProviderHTTPClient_PrivateAddresses(t *testing.T) {
	client := providerHTTPClient(nil)
	// None of these needs to be listening: the dial is refused before connecting.
	for _, addr := range []string{
		"127.0.0.1:9", "[::1]:9", "localhost:9", "10.1.2.3", "172.16.0.1", "192.168.1.1",
		"100.64.0.1", "100.100.100.200", "0.0.0.0", "0.1.2.3", "[fd00::1]", "[fd00:ec2::254]",
		"169.254.169.254", "[fe80::1]", "[::ffff:10.0.0.1]", "[64:ff9b::a9fe:a9fe]", "224.0.0.1",
	} {
		if err := get(t, client, "http://"+addr); !errors.Is(err, netguard.ErrBlockedAddress) {
			t.Errorf("GET %s: err = %v, want a blocked address", addr, err)
		}
	}
}

func TestPrivateHosts_Listed(t *testing.T) {
	hosts, rejected := NewPrivateHosts([]string{
		"keycloak.internal", "127.0.0.1", "[fd00::0:1]", "100.64.0.1", "169.254.169.254", "0.0.0.0",
		"http://idp.internal", "idp.internal:8080", "*.internal",
	})
	if len(rejected) != 3 {
		t.Fatalf("rejected = %v, want the URL, host:port and wildcard", rejected)
	}
	for host, ip := range map[string]string{
		"keycloak.internal": "10.1.2.3",
		"127.0.0.1":         "127.0.0.1",
		"fd00::1":           "fd00::1",
		"100.64.0.1":        "100.64.0.1",
	} {
		if hosts.Blocks(host, net.ParseIP(ip)) {
			t.Errorf("listed %s resolving to %s is blocked", host, ip)
		}
	}
	for host, ip := range map[string]string{
		"keycloak.internal": "169.254.169.254",
		"169.254.169.254":   "169.254.169.254",
		"0.0.0.0":           "0.0.0.0",
		"other.internal":    "10.1.2.3",
	} {
		if !hosts.Blocks(host, net.ParseIP(ip)) {
			t.Errorf("%s resolving to %s is allowed", host, ip)
		}
	}
}

func TestProviderHTTPClient_RedirectFromListedHostIsChecked(t *testing.T) {
	target, hits := countingServer(t)
	// "localhost" is not listed, only the address the first request names.
	unlisted := strings.Replace(target.URL, "127.0.0.1", "localhost", 1)
	redirector := httptest.NewServer(http.RedirectHandler(unlisted, http.StatusFound))
	t.Cleanup(redirector.Close)

	err := get(t, providerHTTPClient(privateHosts("127.0.0.1")), redirector.URL)
	if !errors.Is(err, netguard.ErrBlockedAddress) || hits.Load() != 0 {
		t.Fatalf("err = %v, hits = %d, want the redirect refused", err, hits.Load())
	}
}

func TestWarnUnreachableProviders(t *testing.T) {
	srv, _ := countingServer(t)
	for _, listed := range []bool{false, true} {
		var logs bytes.Buffer
		svc, repo, _ := newTestService(t, newFakeUsers())
		svc.log = slog.New(slog.NewTextHandler(&logs, nil))
		if !listed {
			svc.WithPrivateHosts(nil)
		}
		if err := repo.CreateProvider(context.Background(), &ssodom.Provider{Slug: "corp", IssuerURL: srv.URL, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		svc.WarnUnreachableProviders(context.Background())
		if warned := strings.Contains(logs.String(), "SSO_PRIVATE_HOSTS"); warned == listed {
			t.Errorf("listed = %v, logs = %q", listed, logs.String())
		}
	}
}
