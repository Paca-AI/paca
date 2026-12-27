package e2e_test

// GHSA-q6g7-6rw4-r4ff MED-11: paca.send_email dials the host and port a plugin
// names, so it must be limited to mail submission ports.

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

// buildSMTPPluginFixture compiles the runtime package's smtpplugin.
func buildSMTPPluginFixture(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "smtp.wasm")
	cmd := exec.CommandContext(context.Background(), "go", "build", "-buildmode=c-shared", "-o", out,
		"../../internal/platform/plugin/testdata/smtpplugin")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build smtpplugin fixture: %v: %s", err, output)
	}
	return out
}

func TestE2EPluginRuntime_SendEmail_OnlyMailPorts(t *testing.T) {
	t.Parallel()
	p := newPluginRuntimeE2EEnv(t, pluginrt.DefaultResourceLimits())
	token := p.issueAdminToken(t)

	const name = "com.paca.rt-smtp"
	p.installAndLoadWASM(t, token, name, buildSMTPPluginFixture(t), []map[string]any{
		publicRoute(http.MethodGet, "/send"),
	}, true)

	// Reload it with email.send declared and approved.
	plugins, err := p.pluginService.ListPlugins(p.env.ctx)
	if err != nil {
		t.Fatalf("list plugins: %v", err)
	}
	for _, pl := range plugins {
		if pl.Name != name {
			continue
		}
		p.runtime.Unload(p.env.ctx, name)
		loaded := *pl
		loaded.Manifest.Permissions = []string{"email.send"}
		loaded.GrantedConfigKeys = []string{"email.send"}
		if err := p.runtime.Load(p.env.ctx, loaded); err != nil {
			t.Fatalf("load plugin: %v", err)
		}
	}

	send := func(t *testing.T, query string) string {
		t.Helper()
		resp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins/"+name+"/send?"+query, "", nil)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		return string(body)
	}

	// 203.0.113.1 is documentation space: public to the SSRF guard, but
	// nothing answers there.
	for _, port := range []string{"22", "80", "443", "6379", "65536", "-1"} {
		got := send(t, "host=203.0.113.1&port="+port)
		if !strings.Contains(got, "is not an allowed SMTP port") {
			t.Errorf("port %s: want a refusal before dialing, got %s", port, got)
		}
	}

	// A mail port gets as far as the SSRF guard.
	got := send(t, "host=127.0.0.1&port=587")
	if !strings.Contains(got, "private/internal") {
		t.Errorf("port 587: want the dial to be attempted, got %s", got)
	}
}
