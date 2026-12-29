package e2e_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Paca-AI/api/internal/platform/netguard"
	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

// A plugin reaches hosts its manifest does not name one by one in two ways: a
// wildcard an administrator approved at install, and a host approved later,
// which the plugin asked for or the administrator added.
func TestE2EPluginRuntime_OutboundHosts(t *testing.T) {
	// The names have to resolve to public addresses for paca.fetch to accept
	// them; the dialer below then connects to the local server instead.
	const (
		wild      = "www.example.com"
		apex      = "example.com"
		requested = "www.example.org"
		added     = "example.net"
	)
	for _, host := range []string{wild, apex, requested, added} {
		if _, err := net.DefaultResolver.LookupIPAddr(context.Background(), host); err != nil {
			t.Skipf("no DNS for %s: %v", host, err)
		}
	}

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "reached "+r.Host)
	}))
	t.Cleanup(upstream.Close)

	client := netguard.NewPluginFetchClient(10*time.Second, nil)
	transport := client.Transport.(*http.Transport)
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // test server uses a self-signed certificate
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
	}

	p := newPluginRuntimeE2EEnv(t, pluginrt.DefaultResourceLimits(), func(s *pluginrt.HostServices) {
		s.HTTPClient = client
	})
	p.outboundDomains = []string{"*.example.com"}
	token := p.issueAdminToken(t)

	const name = "com.paca.rt-outbound-hosts"
	wasm := buildHostArgsPluginFixture(t)

	// The wildcard needs approval, and the refusal says which.
	refused := p.doPlugin(t, http.MethodPost, "/api/v1/admin/plugins", token, map[string]any{
		"name": name, "version": "1.0.0", "enabled": true,
		"manifest": map[string]any{
			"id": name, "displayName": name, "version": "1.0.0",
			"backend": map[string]any{"wasm": "backend.wasm", "allowedOutboundDomains": p.outboundDomains},
		},
	})
	body, _ := io.ReadAll(refused.Body)
	_ = refused.Body.Close()
	if !strings.Contains(string(body), "PLUGIN_PERMISSION_APPROVAL_REQUIRED") || !strings.Contains(string(body), "outbound:*.example.com") {
		t.Fatalf("install without approving the wildcard: status=%d body=%s", refused.StatusCode, body)
	}

	p.approvedKeys = []string{"outbound:*.example.com"}
	pluginID := p.installAndLoadWASM(t, token, name, wasm, []map[string]any{
		publicRoute(http.MethodGet, "/call"),
	}, true)

	call := func(query url.Values) (envelope struct {
		Status any    `json:"status"`
		Body   string `json:"body"`
		Error  string `json:"error"`
	}) {
		t.Helper()
		resp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins/"+name+"/call?"+query.Encode(), "", nil)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
			t.Fatalf("decode envelope: %v", err)
		}
		return envelope
	}
	fetch := func(host string) (body, errText string) {
		t.Helper()
		got := call(url.Values{"fn": {"fetch"}, "url": {"https://" + host + "/"}})
		return got.Body, got.Error
	}
	reachable := func(host string, want bool) {
		t.Helper()
		body, errText := fetch(host)
		if want && body != "reached "+host {
			t.Errorf("fetch %s: body=%q error=%q, want it reached", host, body, errText)
		}
		if !want && !strings.Contains(errText, "not permitted by plugin manifest") {
			t.Errorf("fetch %s: body=%q error=%q, want a refusal", host, body, errText)
		}
	}
	request := func(host string) any {
		t.Helper()
		got := call(url.Values{"fn": {"outbound_host_request"}, "host": {host}})
		if got.Error != "" {
			return got.Error
		}
		return got.Status
	}
	admin := func(method, path string, want int) string {
		t.Helper()
		resp := p.doPlugin(t, method, "/api/v1/admin/plugins/"+path, token, nil)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, want)
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}

	reachable(wild, true)
	reachable(apex, false) // a wildcard covers subdomains only
	reachable(requested, false)

	if got := request(wild); got != "approved" {
		t.Errorf("request for a host the manifest covers: %v, want approved", got)
	}
	if got := request(requested); got != "pending" {
		t.Fatalf("request: %v, want pending", got)
	}
	if got, _ := request("https://" + requested).(string); !strings.Contains(got, "not a host name") {
		t.Errorf("request with a URL: %q, want it refused", got)
	}
	reachable(requested, false) // asking grants nothing

	list := admin(http.MethodGet, "outbound-hosts", http.StatusOK)
	for _, want := range []string{`"host":"` + requested + `"`, `"status":"pending"`, `"plugin_name":"` + name + `"`, `"reason":"for the test"`} {
		if !strings.Contains(list, want) {
			t.Errorf("list %s lacks %s", list, want)
		}
	}
	if strings.Contains(list, `"host":"`+wild+`"`) {
		t.Errorf("a host the manifest covers was recorded: %s", list)
	}

	user := p.issueUserToken(t, "outbound-hosts-user")
	path := "/api/v1/admin/plugins/" + pluginID + "/outbound-hosts/" + requested
	resp := p.doPlugin(t, http.MethodPut, path, user, nil)
	assertStatus(t, resp, http.StatusForbidden)
	_ = resp.Body.Close()
	reachable(requested, false)

	admin(http.MethodPut, pluginID+"/outbound-hosts/"+requested, http.StatusOK)
	reachable(requested, true)
	if got := request(requested); got != "approved" {
		t.Errorf("request after approval: %v, want approved", got)
	}

	// An administrator can also add a host the plugin never asked for.
	admin(http.MethodPut, pluginID+"/outbound-hosts/"+added, http.StatusOK)
	reachable(added, true)

	admin(http.MethodPut, pluginID+"/outbound-hosts/127.0.0.1", http.StatusBadRequest)
	admin(http.MethodPut, pluginID+"/outbound-hosts/*.example.org", http.StatusBadRequest)

	admin(http.MethodDelete, pluginID+"/outbound-hosts/"+requested, http.StatusOK)
	reachable(requested, false)
	admin(http.MethodDelete, pluginID+"/outbound-hosts/"+requested, http.StatusNotFound)

	// Uninstalling drops the approvals with the plugin.
	resp = p.doPlugin(t, http.MethodDelete, "/api/v1/admin/plugins/"+pluginID, token, nil)
	_ = resp.Body.Close()
	if list := admin(http.MethodGet, "outbound-hosts", http.StatusOK); strings.Contains(list, added) {
		t.Errorf("approvals survived the uninstall: %s", list)
	}
}
