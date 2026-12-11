package plugin

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tetratelabs/wazero/api"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

// loadFetchPluginWithCallLimit loads the fetch fixture like loadFetchPlugin,
// with its own MaxCallDuration, behind an HTTP client that answers at once.
func loadFetchPluginWithCallLimit(t *testing.T, limit time.Duration) *Runtime {
	t.Helper()
	wasmBytes, err := os.ReadFile(buildFetchFixture(t))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	dir := t.TempDir()
	pluginDir := filepath.Join(dir, fetchPluginName)
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "backend.wasm"), wasmBytes, 0o644); err != nil {
		t.Fatalf("write wasm: %v", err)
	}
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok")), Header: http.Header{}, Request: r}, nil
	})}
	limits := DefaultResourceLimits()
	limits.MaxCallDuration = limit
	rt := NewRuntime(newLocalStore(StoreConfig{WASMDir: dir}), HostServices{HTTPClient: client}, limits,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	p := plugindom.Plugin{
		Name:     fetchPluginName,
		Enabled:  true,
		Manifest: plugindom.PluginManifest{Backend: &plugindom.BackendManifest{AllowedOutboundDomains: []string{fetchTestHost}}},
	}
	if err := rt.Load(context.Background(), p); err != nil {
		t.Fatalf("load fixture plugin: %v", err)
	}
	t.Cleanup(func() { rt.Unload(context.Background(), fetchPluginName) })
	return rt
}

func fetchThroughRuntime(t *testing.T, rt *Runtime) fetchEnvelope {
	t.Helper()
	req, _ := json.Marshal(map[string]any{"method": "GET", "url": "https://" + fetchTestHost + "/x"})
	out, err := rt.callExport(context.Background(), fetchPluginName, "Fetch", req)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	var env fetchEnvelope
	if err := json.Unmarshal(out, &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return env
}

// A call that never leaves WASM is ended at MaxCallDuration instead of running
// on, and the instance wazero closed with it is replaced, so the next call
// into the plugin works.
func TestRuntime_RunawayCallIsTerminatedAndInstanceReplaced(t *testing.T) {
	rt := loadFetchPluginWithCallLimit(t, 300*time.Millisecond)
	inst := instanceFor(rt, fetchPluginName)
	original := firstInstance(inst)

	start := time.Now()
	if _, err := rt.callExport(context.Background(), fetchPluginName, "Spin", []byte("x")); err == nil {
		t.Fatal("Spin returned without error; want the deadline to terminate it")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("runaway call ran %v, want about the 300ms MaxCallDuration", elapsed)
	}
	if !original.IsClosed() {
		t.Fatal("terminated instance is still open")
	}

	if env := fetchThroughRuntime(t, rt); env.Status != http.StatusOK {
		t.Fatalf("call after the runaway one: %+v", env)
	}
	replaced := firstInstance(inst)
	if replaced == original || replaced.IsClosed() {
		t.Fatal("the terminated instance was not replaced with a fresh one")
	}
}

// While a plugin call spins inside WASM, the host Go runtime must keep
// working: a garbage collection (which has to stop the world) completes.
// Without WithCloseOnContextDone the generated machine code is never
// preempted and runtime.GC() waits for the call; the process looks frozen.
func TestRuntime_RunawayCallDoesNotStallTheGoRuntime(t *testing.T) {
	rt := loadFetchPluginWithCallLimit(t, 4*time.Second)

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = rt.callExport(context.Background(), fetchPluginName, "Spin", []byte("x"))
	}()
	time.Sleep(200 * time.Millisecond) // let the call enter its loop

	gcDone := make(chan time.Duration, 1)
	go func() {
		s := time.Now()
		runtime.GC()
		gcDone <- time.Since(s)
	}()
	select {
	case d := <-gcDone:
		if d > time.Second {
			t.Errorf("runtime.GC took %v while a plugin call was spinning", d)
		}
	case <-done:
		t.Fatal("GC only completed after the plugin call ended: the runtime was stalled")
	case <-time.After(3 * time.Second):
		t.Fatal("runtime.GC still blocked 3s into a spinning plugin call")
	}
	<-done
}

// The payload write runs the plugin's own paca_malloc. A plugin whose
// allocator loops must be terminated at MaxCallDuration like a looping export,
// and the next call must work on a fresh instance (whose allocator is sane).
func TestRuntime_RunawayAllocatorIsTerminatedAndInstanceReplaced(t *testing.T) {
	rt := loadFetchPluginWithCallLimit(t, 300*time.Millisecond)
	if _, err := rt.callExport(context.Background(), fetchPluginName, "ArmSpinningMalloc", []byte("x")); err != nil {
		t.Fatalf("arm: %v", err)
	}
	armed := firstInstance(instanceFor(rt, fetchPluginName))

	start := time.Now()
	req, _ := json.Marshal(map[string]any{"method": "GET", "url": "https://" + fetchTestHost + "/x"})
	if _, err := rt.callExport(context.Background(), fetchPluginName, "Fetch", req); err == nil {
		t.Fatal("a call whose payload write loops returned without error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("looping allocator ran %v, want about the 300ms MaxCallDuration", elapsed)
	}
	if !armed.IsClosed() {
		t.Fatal("the instance whose allocator looped is still open")
	}
	if env := fetchThroughRuntime(t, rt); env.Status != http.StatusOK {
		t.Fatalf("call after the looping write: %+v", env)
	}
}

// firstInstance is the (only, at the default concurrency) module in a loaded
// plugin's pool, read under the lock that guards replacement.
func firstInstance(inst *pluginInstance) api.Module {
	inst.modsMu.Lock()
	defer inst.modsMu.Unlock()
	return inst.mods[0]
}
