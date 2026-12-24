package plugin

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

const hostArgsPluginName = "test.hostargs"

// loadHostArgsPlugin builds testdata/hostargsplugin, a guest that calls host
// functions with the pointer and length a request asks for, and loads it.
func loadHostArgsPlugin(t *testing.T) *Runtime {
	t.Helper()

	dir := t.TempDir()
	pluginDir := filepath.Join(dir, hostArgsPluginName)
	if err := os.MkdirAll(pluginDir, 0o750); err != nil {
		t.Fatalf("mkdir fixture plugin dir: %v", err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "build", "-buildmode=c-shared",
		"-o", filepath.Join(pluginDir, "backend.wasm"), "./testdata/hostargsplugin")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build hostargs fixture: %v: %s", err, output)
	}

	rt := NewRuntime(newLocalStore(StoreConfig{WASMDir: dir}), HostServices{},
		DefaultResourceLimits(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx := context.Background()
	if err := rt.Load(ctx, plugindom.Plugin{
		Name:     hostArgsPluginName,
		Enabled:  true,
		Manifest: plugindom.PluginManifest{Backend: &plugindom.BackendManifest{}},
	}); err != nil {
		t.Fatalf("load fixture plugin: %v", err)
	}
	t.Cleanup(func() { rt.Unload(ctx, hostArgsPluginName) })
	return rt
}

func callHostArgs(t *testing.T, rt *Runtime, query map[string]string) ([]byte, error) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"query": query})
	if err != nil {
		t.Fatal(err)
	}
	return rt.HandleRequest(context.Background(), hostArgsPluginName, payload)
}

// Guest pointers and lengths are 64-bit on the host side while WASM memory is
// 32-bit. A value that does not fit must be refused, not truncated for the
// bounds check and then used at full width.
func TestReadFromMemory_RejectsValuesOutsideWASMMemory(t *testing.T) {
	rt := loadHostArgsPlugin(t)
	mod := rt.plugins[hostArgsPluginName].mods[0]
	size := uint64(mod.Memory().Size())

	for name, arg := range map[string]struct{ ptr, length uint64 }{
		"length truncates to 0":   {0, 1 << 32},
		"length truncates to 8":   {0, 1<<32 + 8},
		"length above makeslice":  {0, 1 << 63},
		"length all ones":         {0, ^uint64(0)},
		"length beyond memory":    {0, size + 1},
		"pointer truncates to 16": {1<<32 + 16, 8},
		"pointer all ones":        {^uint64(0), 8},
		"end beyond memory":       {size - 4, 8},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := readFromMemory(mod, arg.ptr, arg.length)
			if err == nil {
				t.Fatalf("readFromMemory(%d, %d) returned %d bytes, want an error", arg.ptr, arg.length, len(out))
			}
		})
	}

	if out, err := readFromMemory(mod, size-8, 8); err != nil || len(out) != 8 {
		t.Fatalf("read of the last 8 bytes: got %d bytes, err %v", len(out), err)
	}
}

// A guest passing an impossible length must get a normal return from the host
// function. 1<<47 is below the makeslice limit but cannot be allocated, which
// Go treats as fatal: before the fix it killed the whole process.
func TestHostFunctions_OversizedLength_DoesNotCrashHost(t *testing.T) {
	rt := loadHostArgsPlugin(t)

	for _, fn := range []string{"log", "db_exec", "permission_check"} {
		for _, length := range []string{"9223372036854775808", "140737488355328", "4294967296"} {
			if _, err := callHostArgs(t, rt, map[string]string{"fn": fn, "ptr": "0", "len": length}); err != nil {
				t.Errorf("%s with len %s: %v", fn, length, err)
			}
		}
	}
}

// db_exec reports a failed statement by allocating in the guest. A guest whose
// allocator fails must not turn that into a host panic.
func TestDBExec_GuestAllocationFails_DoesNotPanic(t *testing.T) {
	rt := loadHostArgsPlugin(t)

	resp, err := callHostArgs(t, rt, map[string]string{"fn": "db_exec", "malloc": "fail"})
	if err != nil {
		t.Fatalf("db_exec with a failing guest allocator: %v", err)
	}
	if len(resp) == 0 {
		t.Fatal("expected a response from the guest")
	}
}
