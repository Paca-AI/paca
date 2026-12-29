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
	"sync/atomic"
	"testing"
	"time"

	"github.com/Paca-AI/api/internal/platform/netguard"
	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

// An installed plugin's paca.fetch follows redirects between the hosts its
// manifest declares, and nowhere else.
func TestE2EPluginRuntime_Fetch_RedirectStaysInsideAllowlist(t *testing.T) {
	t.Parallel()

	// Public IP literals pass the address checks without a DNS lookup; the
	// client below sends every connection to this server.
	const declared, also, undeclared = "93.184.216.34", "93.184.216.35", "93.184.216.36"
	var leaked atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if to := r.URL.Query().Get("to"); to != "" {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		if r.Host == undeclared {
			leaked.Add(1)
		}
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
	p.outboundDomains = []string{declared, also}
	token := p.issueAdminToken(t)

	const name = "com.paca.rt-fetch-redirect"
	p.installAndLoadWASM(t, token, name, buildHostArgsPluginFixture(t), []map[string]any{
		publicRoute(http.MethodGet, "/call"),
	}, true)

	fetch := func(location string) (status int, body, errText string) {
		t.Helper()
		target := "https://" + declared + "/start?to=" + url.QueryEscape(location)
		resp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins/"+name+"/call?fn=fetch&url="+url.QueryEscape(target), "", nil)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		var envelope struct {
			Status int    `json:"status"`
			Body   string `json:"body"`
			Error  string `json:"error"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
			t.Fatalf("decode fetch envelope: %v", err)
		}
		return envelope.Status, envelope.Body, envelope.Error
	}

	status, body, errText := fetch("https://" + also + "/next")
	if status != http.StatusOK || body != "reached "+also {
		t.Fatalf("redirect between declared hosts: status=%d body=%q error=%q", status, body, errText)
	}

	for _, location := range []string{
		"https://" + undeclared + "/collect",
		"http://" + declared + "/downgraded",
	} {
		status, body, errText := fetch(location)
		if status != 0 || !strings.Contains(errText, "not permitted by plugin manifest") {
			t.Errorf("redirect to %s: status=%d body=%q error=%q, want a refusal", location, status, body, errText)
		}
	}
	if n := leaked.Load(); n != 0 {
		t.Errorf("the undeclared host was requested %d times", n)
	}
}
