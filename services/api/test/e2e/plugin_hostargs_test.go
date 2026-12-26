package e2e_test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

// buildHostArgsPluginFixture compiles the runtime package's hostargsplugin, a
// guest that passes the request's query values to host functions unchanged.
func buildHostArgsPluginFixture(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "hostargs.wasm")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-buildmode=c-shared", "-o", out,
		"../../internal/platform/plugin/testdata/hostargsplugin")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build hostargsplugin fixture: %v: %s", err, output)
	}
	return out
}

// A plugin that hands a host function an impossible length, or whose
// allocator fails, must not take the API down with it.
func TestE2EPluginRuntime_HostFunctions_BadArguments_APIStaysUp(t *testing.T) {
	t.Parallel()
	p := newPluginRuntimeE2EEnv(t, pluginrt.DefaultResourceLimits())
	token := p.issueAdminToken(t)

	const name = "com.paca.rt-hostargs"
	p.installAndLoadWASM(t, token, name, buildHostArgsPluginFixture(t), []map[string]any{
		publicRoute(http.MethodGet, "/call"),
	}, true)

	for _, query := range []string{
		"fn=log&ptr=0&len=140737488355328", // 1<<47: a fatal allocation before the fix
		"fn=log&ptr=0&len=9223372036854775808",
		"fn=db_exec&ptr=0&len=4294967296",
		"fn=permission_check&ptr=0&len=140737488355328",
		"fn=db_exec&malloc=fail",
	} {
		resp := p.doPlugin(t, http.MethodGet, "/api/v1/plugins/"+name+"/call?"+query, "", nil)
		assertStatus(t, resp, http.StatusOK)
		_ = resp.Body.Close()
	}
}
