package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

// gatedTransport answers every request only once gate is closed, and records
// how many requests were in flight at the same time.
type gatedTransport struct {
	gate     chan struct{}
	inFlight atomic.Int32
	peak     atomic.Int32
	started  chan struct{} // receives one value per request that reached the transport
}

func newGatedTransport() *gatedTransport {
	return &gatedTransport{gate: make(chan struct{}), started: make(chan struct{}, 64)}
}

func (g *gatedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	n := g.inFlight.Add(1)
	defer g.inFlight.Add(-1)
	for {
		p := g.peak.Load()
		if n <= p || g.peak.CompareAndSwap(p, n) {
			break
		}
	}
	g.started <- struct{}{}
	select {
	case <-g.gate:
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader("ok")),
		Header:     http.Header{},
		Request:    r,
	}, nil
}

// waitStarted blocks until n requests have reached the transport.
func (g *gatedTransport) waitStarted(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-g.started:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of %d fetches reached the transport", i, n)
		}
	}
}

// loadPooledFetchPlugin loads the fetch fixture with the given manifest
// concurrency and runtime instance cap, behind transport.
func loadPooledFetchPlugin(t *testing.T, concurrency, maxInstances int, transport http.RoundTripper, tune ...func(*ResourceLimits)) *Runtime {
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
	limits := DefaultResourceLimits()
	limits.MaxInstances = maxInstances
	for _, f := range tune {
		f(&limits)
	}
	rt := NewRuntime(newLocalStore(StoreConfig{WASMDir: dir}),
		HostServices{HTTPClient: &http.Client{Transport: transport}},
		limits, slog.New(slog.NewTextHandler(io.Discard, nil)))
	p := plugindom.Plugin{
		Name:    fetchPluginName,
		Enabled: true,
		Manifest: plugindom.PluginManifest{
			Backend: &plugindom.BackendManifest{
				AllowedOutboundDomains: []string{fetchTestHost},
				Concurrency:            concurrency,
			},
		},
	}
	if err := rt.Load(context.Background(), p); err != nil {
		t.Fatalf("load fixture plugin: %v", err)
	}
	return rt
}

// callPooledFetch runs one fetch through the runtime's normal dispatch path
// (callExport), the path HandleRequest, RunAction and EvaluateCondition use.
func callPooledFetch(ctx context.Context, rt *Runtime) (fetchEnvelope, error) {
	req, _ := json.Marshal(map[string]any{"method": "GET", "url": "https://" + fetchTestHost + "/x"})
	out, err := rt.callExport(ctx, fetchPluginName, "Fetch", req)
	if err != nil {
		return fetchEnvelope{}, err
	}
	var env fetchEnvelope
	if err := json.Unmarshal(out, &env); err != nil {
		return fetchEnvelope{}, err
	}
	return env, nil
}

// fanOut starts n fetches and returns a func that waits for them and reports
// each one's error.
func fanOut(rt *Runtime, n int) func() []error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			env, err := callPooledFetch(context.Background(), rt)
			if err == nil && env.Status != http.StatusOK {
				err = errors.New("fetch status " + env.Error)
			}
			errs[i] = err
		}()
	}
	return func() []error { wg.Wait(); return errs }
}

// The point of the pool: calls into one plugin overlap while each waits on
// paca.fetch, instead of queueing behind a single instance.
func TestPool_CallsOverlapWhileWaitingOnFetch(t *testing.T) {
	g := newGatedTransport()
	rt := loadPooledFetchPlugin(t, 4, 4, g)
	t.Cleanup(func() { rt.Unload(context.Background(), fetchPluginName) })

	wait := fanOut(rt, 4)
	g.waitStarted(t, 4) // all four are inside fetch at once
	close(g.gate)
	for i, err := range wait() {
		if err != nil {
			t.Errorf("call %d: %v", i, err)
		}
	}
	if got := g.peak.Load(); got != 4 {
		t.Errorf("peak concurrent fetches = %d, want 4", got)
	}
	if got := len(instanceFor(rt, fetchPluginName).mods); got != 4 {
		t.Errorf("instances = %d, want 4", got)
	}
}

// Without a concurrency opt-in a plugin keeps the old one-call-at-a-time
// behaviour.
func TestPool_DefaultIsOneInstance(t *testing.T) {
	g := newGatedTransport()
	close(g.gate) // answer immediately
	rt := loadPooledFetchPlugin(t, 0, 4, g)
	t.Cleanup(func() { rt.Unload(context.Background(), fetchPluginName) })

	for i, err := range fanOut(rt, 8)() {
		if err != nil {
			t.Errorf("call %d: %v", i, err)
		}
	}
	if got := g.peak.Load(); got != 1 {
		t.Errorf("peak concurrent fetches = %d, want 1", got)
	}
	if got := len(instanceFor(rt, fetchPluginName).mods); got != 1 {
		t.Errorf("instances = %d, want 1", got)
	}
}

// The operator's PLUGINS_MAX_INSTANCES wins over a manifest asking for more.
func TestPool_ManifestConcurrencyIsCappedByRuntime(t *testing.T) {
	g := newGatedTransport()
	rt := loadPooledFetchPlugin(t, 8, 2, g)
	t.Cleanup(func() { rt.Unload(context.Background(), fetchPluginName) })

	if got := len(instanceFor(rt, fetchPluginName).mods); got != 2 {
		t.Fatalf("instances = %d, want 2", got)
	}
	wait := fanOut(rt, 4)
	g.waitStarted(t, 2)
	close(g.gate)
	for i, err := range wait() {
		if err != nil {
			t.Errorf("call %d: %v", i, err)
		}
	}
	if got := g.peak.Load(); got != 2 {
		t.Errorf("peak concurrent fetches = %d, want 2", got)
	}
}

// A caller whose context ends while every instance is busy gives up instead
// of queueing indefinitely (the old sync.Mutex ignored the context).
func TestPool_WaitForInstanceHonoursContext(t *testing.T) {
	g := newGatedTransport()
	rt := loadPooledFetchPlugin(t, 1, 4, g)
	t.Cleanup(func() { rt.Unload(context.Background(), fetchPluginName) })

	wait := fanOut(rt, 1)
	g.waitStarted(t, 1) // the only instance is now busy

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := callPooledFetch(ctx, rt)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("waiter returned after %v, want about 100ms", elapsed)
	}

	close(g.gate)
	if err := wait()[0]; err != nil {
		t.Errorf("busy call: %v", err)
	}
}

// Unload lets an in-flight call finish, then wakes callers still waiting for
// an instance instead of leaving them blocked forever.
func TestPool_UnloadDrainsInFlightAndWakesWaiters(t *testing.T) {
	g := newGatedTransport()
	rt := loadPooledFetchPlugin(t, 1, 4, g)

	busy := fanOut(rt, 1)
	g.waitStarted(t, 1)

	inst := instanceFor(rt, fetchPluginName)
	waiterErr := make(chan error, 1)
	go func() {
		// The waiter's own lookup already happened; it waits inside acquire.
		_, release, err := inst.acquire(context.Background())
		if err == nil {
			release()
		}
		waiterErr <- err
	}()

	unloaded := make(chan struct{})
	go func() {
		rt.Unload(context.Background(), fetchPluginName)
		close(unloaded)
	}()

	select {
	case err := <-waiterErr:
		if err == nil || !strings.Contains(err.Error(), "not loaded") {
			t.Fatalf("waiter err = %v, want \"not loaded\"", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiter still blocked after Unload began")
	}

	select {
	case <-unloaded:
		t.Fatal("Unload returned while a call was still in flight")
	case <-time.After(50 * time.Millisecond):
	}
	close(g.gate)
	if err := busy()[0]; err != nil {
		t.Errorf("in-flight call: %v", err)
	}
	select {
	case <-unloaded:
	case <-time.After(5 * time.Second):
		t.Fatal("Unload did not finish after the in-flight call returned")
	}
}

// A call terminated at MaxCallDuration closes only its own instance. The pool
// replaces it, so the plugin keeps its full concurrency afterwards.
func TestPool_TerminatedInstanceIsReplacedWithoutShrinkingThePool(t *testing.T) {
	g := newGatedTransport()
	rt := loadPooledFetchPlugin(t, 2, 4, g, func(l *ResourceLimits) { l.MaxCallDuration = 500 * time.Millisecond })
	t.Cleanup(func() { rt.Unload(context.Background(), fetchPluginName) })

	if _, err := rt.callExport(context.Background(), fetchPluginName, "Spin", []byte("x")); err == nil {
		t.Fatal("Spin returned without error; want the deadline to terminate it")
	}
	inst := instanceFor(rt, fetchPluginName)
	inst.modsMu.Lock()
	closed := 0
	for _, m := range inst.mods {
		if m.IsClosed() {
			closed++
		}
	}
	inst.modsMu.Unlock()
	if closed != 1 {
		t.Fatalf("closed instances after one runaway call = %d, want 1", closed)
	}

	// Both slots work again: two fetches are inside paca.fetch at the same time.
	wait := fanOut(rt, 2)
	g.waitStarted(t, 2)
	close(g.gate)
	for i, err := range wait() {
		if err != nil {
			t.Errorf("call %d: %v", i, err)
		}
	}
	if got := g.peak.Load(); got != 2 {
		t.Errorf("peak concurrent fetches after the replacement = %d, want 2", got)
	}
	inst.modsMu.Lock()
	defer inst.modsMu.Unlock()
	for i, m := range inst.mods {
		if m.IsClosed() {
			t.Errorf("instance %d still closed after it was handed out again", i)
		}
	}
}

// Unload drains in-flight calls without holding the runtime lock: lookups on
// other plugins (and a host function that takes r.mu.RLock inside the very
// call being drained, such as paca.event_emit) must not wait for the drain.
func TestPool_UnloadDoesNotHoldTheRuntimeLockWhileDraining(t *testing.T) {
	g := newGatedTransport()
	rt := loadPooledFetchPlugin(t, 2, 4, g)

	busy := fanOut(rt, 1)
	g.waitStarted(t, 1)

	inst := instanceFor(rt, fetchPluginName)
	unloaded := make(chan struct{})
	go func() {
		rt.Unload(context.Background(), fetchPluginName)
		close(unloaded)
	}()
	// Unload closes done right before it drains, and the drain cannot finish
	// while the gated call is in flight: once done is closed, Unload is inside
	// the drain (and, before this fix, still held r.mu there). No sleep, so
	// the check below cannot pass merely because Unload had not started yet.
	select {
	case <-inst.done:
	case <-time.After(5 * time.Second):
		t.Fatal("Unload did not start draining")
	}
	select {
	case <-unloaded:
		t.Fatal("Unload returned while a call was still in flight")
	default:
	}

	looked := make(chan struct{})
	go func() {
		_ = rt.PluginRoutes(fetchPluginName) // takes r.mu.RLock
		close(looked)
	}()
	select {
	case <-looked:
	case <-time.After(2 * time.Second):
		t.Fatal("a runtime lookup blocked behind Unload's drain")
	}

	close(g.gate)
	if err := busy()[0]; err != nil {
		t.Errorf("in-flight call: %v", err)
	}
	select {
	case <-unloaded:
	case <-time.After(5 * time.Second):
		t.Fatal("Unload did not finish after the in-flight call returned")
	}
}
