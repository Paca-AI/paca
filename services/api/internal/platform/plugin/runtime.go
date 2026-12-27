package plugin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/platform/cache"
	"github.com/Paca-AI/api/internal/platform/netguard"
)

// ErrPayloadTooLarge is wrapped into the error callExport returns when a
// payload exceeds MaxRequestBodyBytes, so HTTP transport code can map it to
// a proper "payload too large" response instead of a generic internal error.
var ErrPayloadTooLarge = errors.New("plugin: payload exceeds limit")

// ResourceLimits controls per-plugin execution constraints.
type ResourceLimits struct {
	// MaxCallDuration is the maximum time allowed for a single plugin function
	// call.  Defaults to 5 seconds.
	MaxCallDuration time.Duration
	// MaxMemoryPages is the maximum number of 64-KiB WASM linear-memory pages
	// a plugin module may allocate.  0 means "use wazero default".
	MaxMemoryPages uint32
	// MaxRequestBodyBytes is the maximum size of a payload that the host will
	// attempt to write into a plugin's linear memory: an inbound HTTP request
	// body (as handed to HandleRequest, after JSON envelope encoding) or an
	// event payload (as handed to dispatchEvent).  Plugin allocators are
	// simple bump allocators with no bounds checking of their own; handing
	// them a payload larger than the module's memory advances their internal
	// cursor past the end of memory before the host's write fails, which
	// would otherwise leave the plugin instance permanently unable to serve
	// any further request.  0 means "no limit".
	MaxRequestBodyBytes int64
	// MaxInstances caps how many WASM instances a plugin may run at once
	// (its manifest's backend.concurrency). Every instance can grow to
	// MaxMemoryPages, so the worst-case WASM memory of one plugin is
	// MaxInstances × MaxMemoryPages × 64 KiB. Host-side fetch bodies parked
	// for chunked reads do not grow with it: they stay within
	// maxFetchChunkHandles × maxFetchResponseBodySize per plugin (see
	// newFetchChunkStore).  0 or 1 means one instance.
	MaxInstances int
	// MaxCacheBytes and MaxCacheKeys cap what one plugin keeps in the shared
	// cache (paca.cache_set) at a time.  0 means "no limit".
	MaxCacheBytes int64
	MaxCacheKeys  int
	// MaxStorageBytes caps what one plugin keeps through paca.storage_set.
	// It does not cover the tables of the plugin's own schema.  0 means "no
	// limit".
	MaxStorageBytes int64
	// LogLinesPerSecond caps the lines one plugin may write with paca.log.
	// 0 means "no limit".
	LogLinesPerSecond int
}

// DefaultResourceLimits returns conservative defaults for plugin execution.
func DefaultResourceLimits() ResourceLimits {
	return ResourceLimits{
		MaxCallDuration:     5 * time.Second,
		MaxMemoryPages:      1024,            // 64 MiB
		MaxRequestBodyBytes: 1 * 1024 * 1024, // 1 MiB — keep in sync with plugin-sdk-go's mallocBuffer size
		MaxInstances:        4,
		MaxCacheBytes:       64 * 1024 * 1024,
		MaxCacheKeys:        10_000,
		MaxStorageBytes:     100 * 1024 * 1024,
		LogLinesPerSecond:   100,
	}
}

// HostServices provides concrete implementations of the host-side services
// that the WASM host-function bridge delegates to.
type HostServices struct {
	// DB is the underlying *sql.DB for plugin-scoped queries.
	DB *sql.DB
	// Log is the structured logger for plugin-emitted log messages.
	Log *slog.Logger
	// Publisher exposes event emission to plugins.
	Publisher EventPublisher
	// Config contains host-side config values exposed to plugins via
	// paca.config_get when explicitly allowlisted in plugin manifest.
	Config map[string]string
	// EncryptionKeyPlugins names the plugins config_get may give
	// ENCRYPTION_KEY to. A manifest listing the key is not enough: the plugin
	// author writes the manifest, and the key decrypts every stored secret
	// (GHSA-rq23-8365-fj47).
	EncryptionKeyPlugins []string
	// HTTPClient is used by the paca.http_request host function.
	HTTPClient *http.Client
	// FetchPrivateHosts lists the hostnames paca.fetch may reach on a private
	// address when a plugin's manifest names them explicitly. Nil means none.
	// HTTPClient's dialer must be built from the same set, or the dial refuses
	// what the check here accepted.
	FetchPrivateHosts *netguard.PrivateHosts
	// AllowedOutboundDomains is the allowlist for paca.http_request outbound
	// calls.  When empty, all outbound HTTP is blocked.
	AllowedOutboundDomains []string
	// Authorizer is the IAM authorizer behind the paca.permission_check host
	// function, which takes an IAM action (built-in or plugin-declared,
	// "<domain>:<verb>"). May be nil, in which case permission_check always
	// returns false. Satisfied by *iam.Authorizer.
	Authorizer iam.Checker
	// Cache backs the paca.cache_get/cache_set/cache_delete host functions
	// with the host's shared Valkey/Redis instance. May be nil, in which case
	// cache_get always misses and cache_set/cache_delete are no-ops — a
	// plugin's Cache is meant for recomputable data, so a missing cache
	// backend degrades to "always recompute" rather than failing calls.
	Cache *cache.Store
	// SettingsReader backs the paca.settings_get host function with the
	// workspace's public branding (the same data GET /branding exposes). May
	// be nil, in which case settings_get always returns an error.
	SettingsReader SettingsReader
	// PasswordSetTokenIssuer backs the paca.password_set_token_issue host
	// function. May be nil, in which case password_set_token_issue always
	// returns an error.
	PasswordSetTokenIssuer PasswordSetTokenIssuer
	// SMTPPorts are the ports paca.send_email may dial. Empty means
	// defaultSMTPPorts.
	SMTPPorts []int
}

// SettingsReader resolves the workspace's current public branding for the
// paca.settings_get host function.
type SettingsReader interface {
	GetBranding(ctx context.Context) (BrandingSnapshot, error)
}

// SettingsReaderFunc adapts a plain function to SettingsReader, so bootstrap
// wiring can close over its existing settings/avatar services without a
// dedicated adapter type or extra imports.
type SettingsReaderFunc func(ctx context.Context) (BrandingSnapshot, error)

// GetBranding calls f.
func (f SettingsReaderFunc) GetBranding(ctx context.Context) (BrandingSnapshot, error) {
	return f(ctx)
}

// BrandingSnapshot is the JSON shape returned to a plugin calling
// paca.settings_get — deliberately the same field set as the public
// GET /branding response. Empty fields mean the admin hasn't customized that
// value; callers should fall back to their own defaults.
type BrandingSnapshot struct {
	LogoURL           string `json:"logo_url"`
	BrandName         string `json:"brand_name"`
	PrimaryColorLight string `json:"primary_color_light"`
	PrimaryColorDark  string `json:"primary_color_dark"`
}

// EventPublisher abstracts the messaging.Publisher to avoid a circular import.
type EventPublisher interface {
	Publish(ctx context.Context, channel string, payload any) error
	Append(ctx context.Context, stream, eventType string, payload any) error
	AppendFlat(ctx context.Context, stream string, fields map[string]any) error
}

// pluginInstance wraps a compiled wazero module for a single installed plugin.
// errPluginUnloaded is wrapped into the error acquire returns when the plugin
// was unloaded while a caller waited for an instance: retrying cannot help.
var errPluginUnloaded = errors.New("plugin not loaded")

// pluginInstance wraps the wazero module instance(s) of a single installed
// plugin.
//
// A plugin runs as one or more independent instances of the same compiled
// module (see BackendManifest.Concurrency). A call into an instance is never
// interleaved with another call into that instance — two concurrent malloc
// calls would race on the plugin's bump-allocator cursor — so each call checks
// one instance out of pool for its whole write+call+reset cycle, which also
// covers the time the plugin spends waiting on paca.fetch. With one instance
// this is the single-lock behaviour; with N, up to N calls run at once and the
// rest wait, abandoning the wait when their context ends.
type pluginInstance struct {
	plugin plugindom.Plugin
	mod    api.Module // first instance; for a hand-built instance (pool nil) the only one, guarded by mu
	rt     wazero.Runtime
	mu     sync.Mutex // serialises calls into mod when pool is nil

	pool chan api.Module // idle instances; nil for a hand-built instance (tests)
	mods []api.Module    // every instance, for Shutdown and Close; guarded by modsMu
	done chan struct{}   // closed once the plugin is unloaded

	// spawn builds a fresh, initialised instance of the compiled module. A
	// call that overruns MaxCallDuration (or whose caller goes away) is
	// terminated by wazero, which closes the module; the instance is replaced
	// through spawn before it is handed out again. nil for a hand-built
	// instance (tests).
	spawn  func() (api.Module, error)
	modsMu sync.Mutex
}

// ready makes sure inst.mod is usable, replacing a module wazero closed after
// terminating a call. Only for a hand-built instance (pool nil); the caller
// holds inst.mu.
func (inst *pluginInstance) ready() error {
	if inst.spawn == nil || !inst.mod.IsClosed() {
		return nil
	}
	mod, err := inst.spawn()
	if err != nil {
		return fmt.Errorf("plugin %q: replacing a terminated instance: %w", inst.plugin.Name, err)
	}
	inst.mod = mod
	return nil
}

// acquire checks an idle instance out, waiting for one to be released if all
// are busy. The wait ends early with ctx's error, so a caller that has already
// given up (an HTTP client gone, a deadline passed) does not keep queueing for
// an instance it would no longer use. A module wazero closed after
// terminating a call is replaced before it is handed out. The returned release
// func must be called exactly once.
func (inst *pluginInstance) acquire(ctx context.Context) (api.Module, func(), error) {
	if inst.pool == nil {
		inst.mu.Lock()
		if err := inst.ready(); err != nil {
			inst.mu.Unlock()
			return nil, nil, err
		}
		return inst.mod, inst.mu.Unlock, nil
	}
	var m api.Module
	select {
	case m = <-inst.pool:
	case <-inst.done:
		return nil, nil, fmt.Errorf("plugin %q: %w", inst.plugin.Name, errPluginUnloaded)
	case <-ctx.Done():
		return nil, nil, fmt.Errorf("plugin %q: waiting for a free instance: %w", inst.plugin.Name, ctx.Err())
	}
	// select picks at random among ready cases, so a call can win an instance
	// that an unload is about to drain; hand it straight back instead of
	// starting work on a plugin that is going away.
	select {
	case <-inst.done:
		inst.pool <- m
		return nil, nil, fmt.Errorf("plugin %q: %w", inst.plugin.Name, errPluginUnloaded)
	default:
	}
	if m.IsClosed() && inst.spawn != nil {
		fresh, err := inst.spawn()
		if err != nil {
			// Keep the slot (the next caller retries the replacement) rather
			// than shrinking the pool until a reload.
			inst.pool <- m
			return nil, nil, fmt.Errorf("plugin %q: replacing a terminated instance: %w", inst.plugin.Name, err)
		}
		inst.replace(m, fresh)
		m = fresh
	}
	return m, func() { inst.pool <- m }, nil
}

// replace swaps a terminated instance for its replacement in mods.
func (inst *pluginInstance) replace(old, fresh api.Module) {
	inst.modsMu.Lock()
	defer inst.modsMu.Unlock()
	for i, m := range inst.mods {
		if m == old {
			inst.mods[i] = fresh
			return
		}
	}
}

// instanceCount is how many WASM instances Load starts for p: the manifest's
// backend.concurrency, at least 1 and at most limits.MaxInstances.
func instanceCount(p plugindom.Plugin, limits ResourceLimits) int {
	n := 1
	if p.Manifest.Backend != nil && p.Manifest.Backend.Concurrency > 1 {
		n = p.Manifest.Backend.Concurrency
	}
	if limit := max(limits.MaxInstances, 1); n > limit {
		n = limit
	}
	return n
}

// compilationCache, when set, lets runtimes share compiled modules. Only the
// tests set it: they load the same fixtures over and over.
var compilationCache wazero.CompilationCache

// Runtime manages the lifecycle of all installed plugin WASM modules.
type Runtime struct {
	store    Store
	limits   ResourceLimits
	services HostServices
	log      *slog.Logger

	mu      sync.RWMutex
	plugins map[string]*pluginInstance // keyed by plugin.Name

	// automationIndex maps a plugin-contributed automation node type
	// (already reverse-DNS namespaced, so globally unique) to the plugin
	// name that owns it, populated at Load time and pruned at Unload time.
	// Consulted by the automation engine's dispatch switches (action
	// executor, condition evaluator, trigger-topic matcher) as a fallback
	// after their built-in cases.
	automationIndex map[string]automationIndexEntry
}

type automationKind int

const (
	automationKindTrigger automationKind = iota
	automationKindCondition
	automationKindAction
)

type automationIndexEntry struct {
	pluginName string
	kind       automationKind
	manifest   plugindom.AutomationNodeManifest
}

// Keep fetch response cap aligned with existing plugin artifact per-file limit.
const maxFetchResponseBodySize = 50 * 1024 * 1024 // 50 MiB

var allowedFetchMethods = map[string]struct{}{
	http.MethodGet:     {},
	http.MethodPost:    {},
	http.MethodPut:     {},
	http.MethodPatch:   {},
	http.MethodDelete:  {},
	http.MethodHead:    {},
	http.MethodOptions: {},
}

var disallowedFetchHeaders = map[string]struct{}{
	"connection":          {},
	"proxy-connection":    {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"transfer-encoding":   {},
	"upgrade":             {},
	"host":                {},
	"content-length":      {},
}

// NewRuntime creates a Runtime wired to the given store and host services.
func NewRuntime(store Store, services HostServices, limits ResourceLimits, log *slog.Logger) *Runtime {
	return &Runtime{
		store:           store,
		limits:          limits,
		services:        services,
		log:             log,
		plugins:         make(map[string]*pluginInstance),
		automationIndex: make(map[string]automationIndexEntry),
	}
}

// MaxRequestBodyBytes returns the configured request-payload size limit so
// HTTP transport code can reject oversized bodies before they ever reach a
// plugin's WASM memory.  0 means "no limit".
func (r *Runtime) MaxRequestBodyBytes() int64 {
	return r.limits.MaxRequestBodyBytes
}

// MaxHTTPBodyBytes returns the largest raw HTTP request body that is
// guaranteed to still fit under MaxRequestBodyBytes once base64-encoded and
// wrapped in the JSON envelope passed to a plugin's HandleRequest export.
// knownOverheadBytes is the exact marshaled size of that envelope with an
// empty body (method, path, query, headers, ids, and the JSON field syntax
// itself) for this specific request — callers must measure it per-request
// rather than guessing, since headers/query/path size varies a lot in
// practice. Base64 inflates the body by ~4/3, so the result is strictly
// smaller than MaxRequestBodyBytes-knownOverheadBytes.
//
// Returns 0 when the configured limit is disabled (<=0) — the only case
// where 0 means "no limit". Returns -1 when knownOverheadBytes alone already
// consumes the whole limit, meaning no body — not even an empty one — can
// fit; callers must reject the request outright rather than treating -1 as
// "no limit".
func (r *Runtime) MaxHTTPBodyBytes(knownOverheadBytes int64) int64 {
	max := r.limits.MaxRequestBodyBytes
	if max <= 0 {
		return 0
	}
	remaining := max - knownOverheadBytes
	if remaining <= 0 {
		return -1
	}
	return remaining * 3 / 4
}

// LoadAll instantiates wazero modules for every enabled plugin in the list.
// It is called once on startup after plugin records are loaded from the DB.
func (r *Runtime) LoadAll(ctx context.Context, plugins []*plugindom.Plugin) error {
	for _, p := range plugins {
		if !p.Enabled {
			continue
		}
		if err := r.Load(ctx, *p); err != nil {
			r.log.Error("plugin: failed to load", "name", p.Name, "error", err)
			// Non-fatal: log and continue loading other plugins.
		}
	}
	return nil
}

// UsesLegacyPermissions reports whether the installed package declares the retired permission middleware.
func (r *Runtime) UsesLegacyPermissions(ctx context.Context, name string) bool {
	if r == nil || r.store == nil {
		return false
	}
	raw, err := r.store.LoadPluginJSON(ctx, name)
	if err != nil {
		return false
	}
	return plugindom.ManifestJSONUsesRequirePermissions(raw)
}

// Load compiles and instantiates a single plugin module. If a module with the same
// name is already loaded it is unloaded first.
func (r *Runtime) Load(ctx context.Context, p plugindom.Plugin) error {
	if p.Manifest.Backend == nil {
		r.Unload(ctx, p.Name)
		r.log.Info("plugin has no backend; nothing to load", "name", p.Name, "version", p.Version)
		return nil
	}
	wasmBytes, err := r.store.LoadWASM(ctx, p.Name)
	if err != nil {
		return fmt.Errorf("runtime load %q: %w", p.Name, err)
	}

	// Build a fresh wazero runtime for this plugin with memory limits.
	//
	// WithCloseOnContextDone makes MaxCallDuration (and a cancelled caller)
	// actually end a call that is executing inside WASM. Without it the
	// deadline is only noticed by host functions, so a plugin looping or
	// collecting garbage in its own memory runs on unbounded. Worse, wazero's
	// generated machine code is never preempted by the Go runtime (see
	// "async Goroutine preemption" in wazero's RATIONALE.md), so such a call
	// can hold up the runtime's stop-the-world phases and freeze the whole
	// API, health endpoint included, until the call returns. With the option
	// on, wazero inserts periodic checks that leave native code: they enforce
	// the deadline and give the scheduler a point to preempt. A terminated
	// call closes its module; the next call replaces it (pluginInstance.ready).
	rtCfg := wazero.NewRuntimeConfig().WithCloseOnContextDone(true)
	if r.limits.MaxMemoryPages > 0 {
		rtCfg = rtCfg.WithMemoryLimitPages(r.limits.MaxMemoryPages)
	}
	if compilationCache != nil {
		rtCfg = rtCfg.WithCompilationCache(compilationCache)
	}
	wasmRT := wazero.NewRuntimeWithConfig(ctx, rtCfg)

	// Instantiate WASI to support common I/O syscalls used by SDK helpers.
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, wasmRT); err != nil {
		_ = wasmRT.Close(ctx)
		return fmt.Errorf("runtime load %q: wasi: %w", p.Name, err)
	}

	// Register the paca host module with all host function bridges.
	if err := r.registerHostModule(ctx, wasmRT, p); err != nil {
		_ = wasmRT.Close(ctx)
		return fmt.Errorf("runtime load %q: host module: %w", p.Name, err)
	}

	// Compile + instantiate the plugin module.
	compiled, err := wasmRT.CompileModule(ctx, wasmBytes)
	if err != nil {
		_ = wasmRT.Close(ctx)
		return fmt.Errorf("runtime load %q: compile: %w", p.Name, err)
	}
	// For WASI reactor builds, _initialize must be called before exported
	// functions (moduleConfig sets it as the start function, and also wires the
	// real clock and a real random source).
	// spawn instantiates the compiled module and runs its Init: for each of
	// the plugin's instances here and again whenever wazero closed an instance
	// after terminating a call. It uses its own context, never a caller's, so
	// a replacement is not torn down by the request that needed it. wazero
	// refuses two live modules of the same name in one runtime, so every
	// instance after the first gets a "#<n>" suffix; host functions identify
	// the plugin through their closure and the per-call context, never
	// through the module name, so the suffix is invisible to them.
	var generation atomic.Int64
	spawn := func() (api.Module, error) {
		name := p.Name
		if g := generation.Add(1) - 1; g > 0 {
			name = fmt.Sprintf("%s#%d", p.Name, g)
		}
		// Instantiation runs the module's start function (_initialize, i.e.
		// the plugin's package init code), so it gets the same bound as a call.
		instCtx, cancelInst := context.WithTimeout(context.Background(), r.limits.MaxCallDuration)
		mod, err := wasmRT.InstantiateModule(instCtx, compiled, moduleConfig(name))
		cancelInst()
		if err != nil {
			return nil, fmt.Errorf("instantiate: %w", err)
		}
		// Call Init if exported.
		if fn := mod.ExportedFunction("Init"); fn != nil {
			callCtx, cancel := context.WithTimeout(context.Background(), r.limits.MaxCallDuration)
			results, callErr := fn.Call(callCtx)
			cancel()
			if callErr != nil {
				_ = mod.Close(context.Background())
				return nil, fmt.Errorf("calling Init: %w", callErr)
			}
			if len(results) > 0 && results[0] != 0 {
				_ = mod.Close(context.Background())
				return nil, fmt.Errorf("calling Init: returned status %d", results[0])
			}
		}
		return mod, nil
	}
	n := instanceCount(p, r.limits)
	mods := make([]api.Module, 0, n)
	for i := 0; i < n; i++ {
		mod, err := spawn()
		if err != nil {
			for _, m := range mods {
				_ = m.Close(ctx)
			}
			_ = wasmRT.Close(ctx)
			return fmt.Errorf("runtime load %q: %w", p.Name, err)
		}
		mods = append(mods, mod)
	}

	inst := &pluginInstance{
		plugin: p, mod: mods[0], rt: wasmRT,
		mods: mods, pool: make(chan api.Module, n), done: make(chan struct{}),
	}
	for _, m := range mods {
		inst.pool <- m
	}
	inst.spawn = func() (api.Module, error) {
		mod, err := spawn()
		if err != nil {
			r.log.Error("plugin: replacing terminated instance failed", "name", p.Name, "error", err)
			return nil, err
		}
		r.log.Warn("plugin: replaced an instance closed after a call overran its deadline or was cancelled", "name", p.Name)
		return mod, nil
	}

	// Swap the entry under the runtime lock, but drain and shut the previous
	// instances down outside it (see unloadInstance).
	r.mu.Lock()
	existing := r.plugins[p.Name]
	r.plugins[p.Name] = inst
	r.registerAutomationNodesLocked(p)
	r.mu.Unlock()
	if existing != nil {
		r.unloadInstance(ctx, existing)
	}

	r.log.Info("plugin loaded", "name", p.Name, "version", p.Version, "instances", n)
	return nil
}

// registerAutomationNodesLocked adds p's manifest.Automation entries to the
// automation index. Caller must hold r.mu.
func (r *Runtime) registerAutomationNodesLocked(p plugindom.Plugin) {
	auto := p.Manifest.Automation
	if auto == nil {
		return
	}
	for _, t := range auto.Triggers {
		r.automationIndex[t.Type] = automationIndexEntry{pluginName: p.Name, kind: automationKindTrigger, manifest: t}
	}
	for _, c := range auto.Conditions {
		r.automationIndex[c.Type] = automationIndexEntry{pluginName: p.Name, kind: automationKindCondition, manifest: c}
	}
	for _, act := range auto.Actions {
		r.automationIndex[act.Type] = automationIndexEntry{pluginName: p.Name, kind: automationKindAction, manifest: act}
	}
}

// unregisterAutomationNodesLocked removes every automation index entry
// belonging to pluginName. Caller must hold r.mu.
func (r *Runtime) unregisterAutomationNodesLocked(pluginName string) {
	for nodeType, entry := range r.automationIndex {
		if entry.pluginName == pluginName {
			delete(r.automationIndex, nodeType)
		}
	}
}

// Unload shuts down and removes the plugin with the given name.
func (r *Runtime) Unload(ctx context.Context, name string) {
	r.mu.Lock()
	inst, ok := r.plugins[name]
	if ok {
		delete(r.plugins, name)
		r.unregisterAutomationNodesLocked(name)
	}
	r.mu.Unlock()
	if ok {
		r.unloadInstance(ctx, inst)
	}
}

// unloadInstance shuts every instance of a plugin down after its in-flight
// calls finish. The caller must not hold r.mu: an in-flight call can be inside
// a host function that takes r.mu.RLock (paca.event_emit looks up trigger
// topics), so draining under the write lock would wait on a call that waits on
// the lock. The plugin is already out of r.plugins, so no new call finds it.
func (r *Runtime) unloadInstance(ctx context.Context, inst *pluginInstance) {
	shutdown := func(m api.Module) {
		if fn := m.ExportedFunction("Shutdown"); fn != nil {
			shutCtx, cancel := context.WithTimeout(ctx, r.limits.MaxCallDuration)
			_, _ = fn.Call(shutCtx)
			cancel()
		}
		_ = m.Close(ctx)
	}
	if inst.pool == nil {
		inst.mu.Lock()
		defer inst.mu.Unlock()
		shutdown(inst.mod)
		_ = inst.rt.Close(ctx)
		return
	}
	// Refuse new calls (and wake callers waiting in acquire), then take every
	// instance out of the pool before shutting it down, so an in-flight call
	// finishes first (each call is bounded by MaxCallDuration) and no call can
	// start on a closed module.
	close(inst.done)
	inst.modsMu.Lock()
	count := len(inst.mods)
	inst.modsMu.Unlock()
	for i := 0; i < count; i++ {
		shutdown(<-inst.pool)
	}
	_ = inst.rt.Close(ctx)
}

// HandleRequest dispatches an HTTP request payload to the named plugin's
// HandleRequest export, returning the serialised response bytes.
func (r *Runtime) HandleRequest(ctx context.Context, pluginName string, reqPayload []byte) ([]byte, error) {
	return r.callExport(ctx, pluginName, "HandleRequest", reqPayload)
}

// EvaluateCondition dispatches a plugin-contributed automation Condition
// node's evaluation to the named plugin's EvaluateCondition export. payload
// is the node's config plus enough task context for the plugin to decide;
// the plugin returns JSON such as {"matched": true}. Uses the exact same
// calling convention as HandleRequest — same memory protocol, same
// per-instance mutex, same timeout, same allocator reset — so a
// plugin-contributed Condition node inherits the same trust/resource
// boundary as everything else a plugin already does.
func (r *Runtime) EvaluateCondition(ctx context.Context, pluginName string, payload []byte) ([]byte, error) {
	return r.callExport(ctx, pluginName, "EvaluateCondition", payload)
}

// RunAction dispatches a plugin-contributed automation Action node's
// execution to the named plugin's RunAction export. payload is the node's
// config plus enough task context (and a stable idempotency key — the
// automation_run_step id — since a plugin action isn't automatically
// idempotent the way built-in actions are); the plugin returns JSON such as
// {"applied": true} or {"applied": false, "error": "..."}. Same calling
// convention as HandleRequest.
func (r *Runtime) RunAction(ctx context.Context, pluginName string, payload []byte) ([]byte, error) {
	return r.callExport(ctx, pluginName, "RunAction", payload)
}

// callExport is the shared dispatch used by HandleRequest, EvaluateCondition,
// and RunAction: write payload into the plugin's linear memory, call the
// named export with (ptr, len), decode its packed (ptr<<32)|len result, read
// the response back out, and best-effort reset the plugin's bump allocator.
func (r *Runtime) callExport(ctx context.Context, pluginName, exportName string, payload []byte) ([]byte, error) {
	r.mu.RLock()
	inst, ok := r.plugins[pluginName]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("plugin %q not loaded", pluginName)
	}

	if maxBytes := r.limits.MaxRequestBodyBytes; maxBytes > 0 && int64(len(payload)) > maxBytes {
		return nil, fmt.Errorf("%w: plugin %q: %s payload of %d bytes exceeds limit of %d bytes", ErrPayloadTooLarge, pluginName, exportName, len(payload), maxBytes)
	}

	// Hold one instance for the entire interaction, including the initial
	// write. wazero module calls are not safe to interleave: two concurrent
	// malloc calls into the same instance can race on the plugin's
	// bump-allocator cursor the same way an oversized payload does below.
	mod, release, err := inst.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	fn := mod.ExportedFunction(exportName)
	if fn == nil {
		return nil, fmt.Errorf("plugin %q: %s not exported", pluginName, exportName)
	}

	// Always give the plugin's allocator a chance to reset, even if a step
	// below fails. A plugin's malloc export is a bump allocator with no
	// bounds checking: it advances its internal cursor unconditionally, so a
	// write that the host rejects as out-of-bounds still leaves that cursor
	// corrupted. Without this reset, every later call computes addresses
	// from the corrupted cursor and fails too, permanently "poisoning" the
	// instance after a single oversized request.
	defer func() {
		resetFn := mod.ExportedFunction("ResetAllocator")
		if resetFn == nil {
			return
		}
		resetCtx, cancel := context.WithTimeout(context.Background(), r.limits.MaxCallDuration)
		_, _ = resetFn.Call(resetCtx) // Best-effort; ignore errors
		cancel()
	}()

	// One MaxCallDuration budget covers everything that runs plugin code for
	// this call: the payload write (it calls the plugin's own paca_malloc)
	// and the export itself. Started before the write, so a looping allocator
	// is terminated like a looping handler.
	callCtx, cancel := context.WithTimeout(ctx, r.limits.MaxCallDuration)
	defer cancel()

	// Write the request payload into the plugin's linear memory.
	ptrLen, err := writeToMemory(callCtx, mod, payload)
	if err != nil {
		return nil, fmt.Errorf("plugin %q: write %s payload: %w", pluginName, exportName, err)
	}

	results, callErr := fn.Call(callCtx, ptrLen[0], ptrLen[1])

	if callErr != nil {
		return nil, fmt.Errorf("plugin %q: %s: %w", pluginName, exportName, callErr)
	}
	if len(results) < 1 {
		return nil, fmt.Errorf("plugin %q: %s returned wrong number of values", pluginName, exportName)
	}

	combined := results[0]
	outPtr := uint64(combined) >> 32
	outLen := uint64(combined) & 0xFFFFFFFF
	resp, readErr := readFromMemory(mod, outPtr, outLen)
	if readErr != nil {
		return nil, readErr
	}

	return resp, nil
}

// EmitEvent serialises the event payload and dispatches it to every loaded
// plugin that has subscribed to the topic. Event payloads only ever carry
// non-sensitive, denormalized data (IDs, names, etc.) — a value like a
// password-set token that would let the holder act as another user is never
// included here; see paca.password_set_token_issue (registerPasswordSetTokenFunction)
// for how a plugin instead fetches that kind of value on demand, gated by
// its own manifest permission, only once it has decided it needs it.
func (r *Runtime) EmitEvent(ctx context.Context, topic string, payload any) {
	_ = r.DeliverEvent(ctx, topic, payload, nil)
}

// DeliverEvent is EmitEvent that reports how each plugin's handling went. When
// only is non-empty the event goes to just the named plugins — how a retry
// reaches the plugins that failed without re-running the ones that did not.
// The result has one entry per plugin the event was dispatched to.
func (r *Runtime) DeliverEvent(ctx context.Context, topic string, payload any, only []string) []plugindom.EventDelivery {
	data, err := json.Marshal(payload)
	if err != nil {
		r.log.Error("plugin: marshal event payload", "topic", topic, "error", err)
		return nil
	}

	r.mu.RLock()
	instances := make([]*pluginInstance, 0, len(r.plugins))
	for _, inst := range r.plugins {
		// Frontend-only plugins have no backend section and no subscriptions.
		if inst.plugin.Manifest.Backend == nil {
			continue
		}
		if len(only) > 0 && !slices.Contains(only, inst.plugin.Name) {
			continue
		}
		for _, sub := range inst.plugin.Manifest.Backend.EventSubscriptions {
			if sub == topic {
				instances = append(instances, inst)
				break
			}
		}
	}
	r.mu.RUnlock()

	deliveries := make([]plugindom.EventDelivery, 0, len(instances))
	for _, inst := range instances {
		d := plugindom.EventDelivery{Plugin: inst.plugin.Name}
		if retryable, err := r.dispatchEvent(ctx, inst, topic, data); err != nil {
			d.Err, d.Retryable = err, retryable
		}
		deliveries = append(deliveries, d)
	}
	return deliveries
}

// dispatchEvent invokes a single plugin instance's HandleEvent export. It
// holds the instance lock for the full write+call+reset cycle, mirroring
// HandleRequest: concurrent calls into the same module must not interleave
// malloc invocations, and the allocator must be reset on every exit path so
// a write the host rejects as out-of-bounds cannot leave the plugin's bump
// allocator cursor permanently corrupted.
//
// The error it returns is only what the host can see (see sendOutcomes): a
// payload the host refused to hand over, or an outbound email that failed to
// send. A plugin that fails in some other way returns nothing from HandleEvent
// and is reported as having handled the event, exactly as before. retryable
// says whether running the event again could do better.
func (r *Runtime) dispatchEvent(ctx context.Context, inst *pluginInstance, topic string, data []byte) (retryable bool, err error) {

	if maxBytes := r.limits.MaxRequestBodyBytes; maxBytes > 0 && int64(len(data)) > maxBytes {
		r.log.Warn("plugin: event payload exceeds size limit, dropping",
			"name", inst.plugin.Name, "topic", topic, "size", len(data), "limit", maxBytes)
		return false, fmt.Errorf("event payload of %d bytes exceeds the %d byte limit", len(data), maxBytes)
	}

	mod, release, aerr := inst.acquire(ctx)
	if aerr != nil {
		r.log.Error("plugin: dispatch event", "name", inst.plugin.Name, "topic", topic, "error", aerr)
		// Waiting ran out or the replacement failed (a retry can do better),
		// or the plugin was unloaded (it cannot).
		return !errors.Is(aerr, errPluginUnloaded), aerr
	}
	defer release()
	fn := mod.ExportedFunction("HandleEvent")
	if fn == nil {
		return false, nil
	}
	defer func() {
		resetFn := mod.ExportedFunction("ResetAllocator")
		if resetFn == nil {
			return
		}
		resetCtx, cancel := context.WithTimeout(context.Background(), r.limits.MaxCallDuration)
		_, _ = resetFn.Call(resetCtx) // Best-effort; ignore errors
		cancel()
	}()

	// One MaxCallDuration budget for the two payload writes (they run the
	// plugin's own paca_malloc) and HandleEvent, started before the first
	// write so a looping allocator is terminated too.
	callCtx, outcomes := withSendOutcomes(ctx)
	callCtx, cancel := context.WithTimeout(callCtx, r.limits.MaxCallDuration)
	defer cancel()

	ptrLen, werr := writeToMemory(callCtx, mod, data)
	if werr != nil {
		r.log.Error("plugin: write event payload", "name", inst.plugin.Name, "error", werr)
		return false, werr
	}
	topicPtrLen, werr := writeToMemory(callCtx, mod, []byte(topic))
	if werr != nil {
		r.log.Error("plugin: write topic", "name", inst.plugin.Name, "error", werr)
		return false, werr
	}

	_, _ = fn.Call(callCtx, topicPtrLen[0], topicPtrLen[1], ptrLen[0], ptrLen[1])
	return outcomes.result()
}

// PluginRoutes returns the Gin-compatible route definitions for the named plugin.
// Returns nil when the plugin is not loaded or has no backend routes.
func (r *Runtime) PluginRoutes(name string) []plugindom.PluginRoute {
	r.mu.RLock()
	defer r.mu.RUnlock()
	inst, ok := r.plugins[name]
	if !ok || inst.plugin.Manifest.Backend == nil {
		return nil
	}
	return inst.plugin.Manifest.Backend.Routes
}

// AutomationNodeTypes returns every plugin-contributed automation node type
// currently loaded, grouped by kind — the node palette's data source for
// merging plugin nodes alongside the built-in ones.
func (r *Runtime) AutomationNodeTypes() (triggers, conditions, actions []plugindom.AutomationNodeManifest) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, entry := range r.automationIndex {
		switch entry.kind {
		case automationKindTrigger:
			triggers = append(triggers, entry.manifest)
		case automationKindCondition:
			conditions = append(conditions, entry.manifest)
		case automationKindAction:
			actions = append(actions, entry.manifest)
		}
	}
	return triggers, conditions, actions
}

// IsPluginTrigger reports whether nodeType is a plugin-registered Trigger
// type. Satisfies automationdom.PluginNodeResolver.
func (r *Runtime) IsPluginTrigger(nodeType string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.automationIndex[nodeType]
	return ok && entry.kind == automationKindTrigger
}

// IsPluginCondition reports whether nodeType is a plugin-registered
// Condition type. Satisfies automationdom.PluginNodeResolver.
func (r *Runtime) IsPluginCondition(nodeType string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.automationIndex[nodeType]
	return ok && entry.kind == automationKindCondition
}

// IsPluginAction reports whether nodeType is a plugin-registered Action
// type. Satisfies automationdom.PluginNodeResolver.
func (r *Runtime) IsPluginAction(nodeType string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.automationIndex[nodeType]
	return ok && entry.kind == automationKindAction
}

// IsTasklessTrigger reports whether nodeType is a plugin-registered Trigger
// whose manifest declares that its events carry no task. Satisfies
// automationdom.PluginNodeResolver.
func (r *Runtime) IsTasklessTrigger(nodeType string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.automationIndex[nodeType]
	return ok && entry.kind == automationKindTrigger && entry.manifest.Taskless
}

// ResolveAutomationCondition returns the plugin name that owns nodeType, if
// any plugin registered it as a Condition node — consulted by the automation
// engine's condition leaf evaluator as a fallback after its built-in fields.
func (r *Runtime) ResolveAutomationCondition(nodeType string) (pluginName string, ok bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, found := r.automationIndex[nodeType]
	if !found || entry.kind != automationKindCondition {
		return "", false
	}
	return entry.pluginName, true
}

// ResolveAutomationAction returns the plugin name that owns nodeType, if any
// plugin registered it as an Action node — consulted by the automation
// engine's action executor as a fallback after its built-in switch.
func (r *Runtime) ResolveAutomationAction(nodeType string) (pluginName string, ok bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, found := r.automationIndex[nodeType]
	if !found || entry.kind != automationKindAction {
		return "", false
	}
	return entry.pluginName, true
}

// TriggersForTopic returns every plugin-contributed Trigger node whose
// declared EventTopic matches topic — consulted when a plugin-sourced event
// arrives, to find which automations should be considered for a matching
// run, exactly like a built-in trigger's topic-based matching.
func (r *Runtime) TriggersForTopic(topic string) []plugindom.AutomationNodeManifest {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []plugindom.AutomationNodeManifest
	for _, entry := range r.automationIndex {
		if entry.kind == automationKindTrigger && entry.manifest.EventTopic == topic {
			out = append(out, entry.manifest)
		}
	}
	return out
}

// LoadedNames returns the names of all currently loaded plugins.
func (r *Runtime) LoadedNames() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.plugins))
	for name := range r.plugins {
		names = append(names, name)
	}
	return names
}

// -------------------------------------------------------------------------
// Host module — paca namespace
// -------------------------------------------------------------------------

// registerHostModule builds the "paca" host module that exports all host
// functions available to plugin WASM modules.
func (r *Runtime) registerHostModule(ctx context.Context, rt wazero.Runtime, p plugindom.Plugin) error {
	builder := rt.NewHostModuleBuilder("paca")

	logs := newPluginLogger(r.log, p.Name, r.limits.LogLinesPerSecond)

	// --- DB host functions (PLUG-BE-04) ------------------------------------
	r.registerDBFunctions(builder, p, logs)

	// --- Cache host functions (Valkey/Redis-backed, TTL) --------------------
	r.registerCacheFunctions(builder, p, logs)

	// --- Core read-only functions (PLUG-BE-05) -----------------------------
	r.registerCoreFunctions(builder, p)

	// --- HTTP host functions (PLUG-BE-06) ----------------------------------
	r.registerHTTPFunctions(builder, p)

	// --- Outbound fetch host function (PLUG-BE-08) -------------------------
	r.registerFetchFunction(builder, p)

	// --- Event and utility functions (PLUG-BE-07) --------------------------
	r.registerEventFunctions(builder, p, logs)

	// --- Workspace branding read-only function -------------------------------
	r.registerSettingsFunction(builder, p)

	// --- Outbound SMTP send function (permission-gated) ---------------------
	r.registerEmailFunction(builder, p)

	// --- Password-set token issuance (permission-gated) ----------------------
	r.registerPasswordSetTokenFunction(builder, p)

	_, err := builder.Instantiate(ctx)
	return err
}

// -------------------------------------------------------------------------
// PLUG-BE-04: DB host functions
// -------------------------------------------------------------------------

// dbQueryResult is the JSON shape returned to the plugin for query results.
type dbQueryResult struct {
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
}

// registerDBFunctions adds paca.db_query, paca.db_query2, paca.db_exec,
// paca.storage_get, paca.storage_set, paca.storage_delete to the host
// module builder.
//
// SET LOCAL search_path only changes how *unqualified* identifiers resolve.
// PostgreSQL always honors an explicit schema-qualified reference (e.g.
// "public.users") regardless of search_path, and an unqualified reference
// falls through to public too once the plugin's own schema doesn't have a
// matching table — so search_path enforces no isolation by itself. The
// actual boundary is column redaction on read (sensitiveColumnsForQuery),
// and for writes the rule that a statement may modify only the plugin's own
// schema (checkWriteTargets). checkWriteAllowed additionally keeps a write
// from reading a sensitive table into the plugin's schema, where redaction
// would no longer apply. There is no project_id or tenant validation
// of plugin-authored SQL — a previous version of this comment claimed one
// existed; it never did (GHSA-g6mx-8g92-w9v5). Callers that need real
// project scoping should use the fixed, host-written queries in
// registerCoreFunctions instead of raw SQL.
func (r *Runtime) registerDBFunctions(b wazero.HostModuleBuilder, p plugindom.Plugin, logs *pluginLogger) {
	schema := schemaName(p.Name)

	// paca.db_query(sqlPtr, sqlLen, paramsPtr, paramsLen, resultPtrPtr, resultLenPtr)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			sqlStr, err := readString(m, stack[0], stack[1])
			if err != nil {
				r.log.Error("paca.db_query: read sql", "plugin", p.Name, "error", err)
				return
			}
			paramsJSON, err := readString(m, stack[2], stack[3])
			if err != nil {
				r.log.Error("paca.db_query: read params", "plugin", p.Name, "error", err)
				return
			}

			result, err := r.execQuery(ctx, p, schema, sqlStr, paramsJSON)
			if err != nil {
				r.log.Error("paca.db_query: exec", "plugin", p.Name, "error", err)
				return
			}
			resultPtrLen := writeJSONResult(ctx, m, result)
			m.Memory().WriteUint32Le(uint32(stack[4]), uint32(resultPtrLen[0]))
			m.Memory().WriteUint32Le(uint32(stack[5]), uint32(resultPtrLen[1]))
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64},
			nil).
		Export("db_query")

	// paca.db_query2(sqlPtr, sqlLen, paramsPtr, paramsLen, resultPtrPtr, resultLenPtr, errPtrPtr, errLenPtr)
	// Same as db_query but also reports execution errors back to the plugin.
	// db_query's signature has no error channel, so a query that fails to
	// execute (e.g. references a column that doesn't exist) silently looks
	// like a zero-row success to the plugin — see the `return` with no
	// output write in the error branch above. Exposed as a separate export
	// rather than changing db_query in place: WASM import/export signatures
	// are matched exactly at instantiation time, so widening db_query would
	// break every already-compiled plugin binary that still imports the old
	// 6-arg form. New/rebuilt plugins should call this one instead.
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			sqlStr, err := readString(m, stack[0], stack[1])
			if err != nil {
				r.log.Error("paca.db_query2: read sql", "plugin", p.Name, "error", err)
				return
			}
			paramsJSON, err := readString(m, stack[2], stack[3])
			if err != nil {
				r.log.Error("paca.db_query2: read params", "plugin", p.Name, "error", err)
				return
			}

			result, err := r.execQuery(ctx, p, schema, sqlStr, paramsJSON)
			if err != nil {
				errPtrLen, writeErr := writeToMemory(ctx, m, []byte(err.Error()))
				if writeErr != nil {
					r.log.Error("paca.db_query2: write error", "plugin", p.Name, "error", writeErr)
					errPtrLen = []uint64{0, 0}
				}
				m.Memory().WriteUint32Le(uint32(stack[4]), 0)
				m.Memory().WriteUint32Le(uint32(stack[5]), 0)
				m.Memory().WriteUint32Le(uint32(stack[6]), uint32(errPtrLen[0]))
				m.Memory().WriteUint32Le(uint32(stack[7]), uint32(errPtrLen[1]))
				return
			}
			resultPtrLen, size, werr := writeJSONResultChecked(ctx, m, result)
			if werr != nil {
				// Report through errPtr/errLen: a zero-length result with no
				// error would be indistinguishable from a zero-row success.
				errPtrLen, _ := writeToMemory(ctx, m, []byte(responseTooLargeMessage("db_query", size, remedyLessData)))
				if errPtrLen == nil {
					errPtrLen = []uint64{0, 0}
				}
				m.Memory().WriteUint32Le(uint32(stack[4]), 0)
				m.Memory().WriteUint32Le(uint32(stack[5]), 0)
				m.Memory().WriteUint32Le(uint32(stack[6]), uint32(errPtrLen[0]))
				m.Memory().WriteUint32Le(uint32(stack[7]), uint32(errPtrLen[1]))
				return
			}
			m.Memory().WriteUint32Le(uint32(stack[4]), uint32(resultPtrLen[0]))
			m.Memory().WriteUint32Le(uint32(stack[5]), uint32(resultPtrLen[1]))
			m.Memory().WriteUint32Le(uint32(stack[6]), 0)
			m.Memory().WriteUint32Le(uint32(stack[7]), 0)
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64},
			nil).
		Export("db_query2")

	// paca.db_exec(sqlPtr, sqlLen, paramsPtr, paramsLen, rowsAffectedPtr, errPtrPtr, errLenPtr)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			sqlStr, err := readString(m, stack[0], stack[1])
			if err != nil {
				return
			}
			paramsJSON, err := readString(m, stack[2], stack[3])
			if err != nil {
				return
			}

			rows, err := r.execStatement(ctx, p, schema, sqlStr, paramsJSON)
			if err != nil {
				errBytes := []byte(err.Error())
				ptrLen, _ := writeToMemory(ctx, m, errBytes)
				m.Memory().WriteUint64Le(uint32(stack[4]), 0)
				m.Memory().WriteUint32Le(uint32(stack[5]), uint32(ptrLen[0]))
				m.Memory().WriteUint32Le(uint32(stack[6]), uint32(ptrLen[1]))
				return
			}
			m.Memory().WriteUint64Le(uint32(stack[4]), uint64(rows))
			m.Memory().WriteUint32Le(uint32(stack[5]), 0)
			m.Memory().WriteUint32Le(uint32(stack[6]), 0)
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64},
			nil).
		Export("db_exec")

	// paca.storage_get(keyPtr, keyLen, valuePtrPtr, valueLenPtr)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			key, err := readString(m, stack[0], stack[1])
			if err != nil {
				return
			}

			var value string
			row := r.services.DB.QueryRowContext(ctx,
				`SELECT value FROM `+schema+`.plugin_kv WHERE key = $1`, key)
			if err := row.Scan(&value); err != nil {
				if err == sql.ErrNoRows {
					m.Memory().WriteUint32Le(uint32(stack[2]), 0)
					m.Memory().WriteUint32Le(uint32(stack[3]), 0)
					return
				}
				return
			}
			ptrLen, err := writeToMemory(ctx, m, []byte(value))
			if err != nil {
				m.Memory().WriteUint32Le(uint32(stack[2]), 0)
				m.Memory().WriteUint32Le(uint32(stack[3]), 0)
				return
			}
			m.Memory().WriteUint32Le(uint32(stack[2]), uint32(ptrLen[0]))
			m.Memory().WriteUint32Le(uint32(stack[3]), uint32(ptrLen[1]))
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64},
			nil).
		Export("storage_get")

	// paca.storage_set(keyPtr, keyLen, valuePtr, valueLen) -> (ok i32)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			key, _ := readString(m, stack[0], stack[1])
			value, _ := readString(m, stack[2], stack[3])
			stored, err := r.storageSet(ctx, schema, key, value)
			if err != nil {
				r.log.Error("paca.storage_set", "plugin", p.Name, "error", err)
				stack[0] = 0
				return
			}
			if !stored {
				logs.write(ctx, slog.LevelWarn, "paca.storage_set refused: key, value or storage quota exceeded")
				stack[0] = 0
				return
			}
			stack[0] = 1
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64},
			[]api.ValueType{api.ValueTypeI32}).
		Export("storage_set")

	// paca.storage_delete(keyPtr, keyLen) -> (ok i32)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			key, _ := readString(m, stack[0], stack[1])
			_, err := r.services.DB.ExecContext(ctx,
				`DELETE FROM `+schema+`.plugin_kv WHERE key = $1`, key)
			if err != nil {
				r.log.Error("paca.storage_delete", "plugin", p.Name, "error", err)
				stack[0] = 0
				return
			}
			stack[0] = 1
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64},
			[]api.ValueType{api.ValueTypeI32}).
		Export("storage_delete")
}

// cacheKeyPrefix namespaces a plugin's cache entries within the shared
// Valkey/Redis instance so two plugins can use the same logical key (e.g.
// "view:abc123") without colliding. Unlike the DB/KV bridge, which gets
// physical isolation for free from each plugin's own Postgres schema, Cache
// has no per-plugin storage of its own — this prefix is the only thing
// standing in for that. p.Name is the caller identity fixed at host-module
// registration time (one module per plugin instance), never plugin-supplied,
// so a plugin cannot forge another plugin's prefix.
//
// The name is embedded length-prefixed ("plugin:<len>:<name>:") rather than
// as a bare "plugin:<name>:" so that decoding is unambiguous even if a
// plugin name itself contains a colon: the length tells a reader exactly
// how many bytes to consume for the name, so "plugin:3:a:b:x" (name "a:b",
// key "x") can never collide with "plugin:1:a:b:x" (name "a", key "b:x") —
// the two encode to different strings even though a naive "plugin:"+name+":"
// scheme would make them collide.
func cacheKeyPrefix(pluginName string) string {
	return "plugin:" + strconv.Itoa(len(pluginName)) + ":" + pluginName + ":"
}

// registerCacheFunctions adds paca.cache_get, paca.cache_set, and
// paca.cache_delete to the host module builder — a TTL-based cache backed by
// the host's shared Valkey/Redis instance (see HostServices.Cache), as
// opposed to storage_get/set/delete above which persist durably to the
// plugin's own Postgres schema with no expiry. Intended for recomputable
// data (e.g. expensive query results) that can tolerate being briefly stale;
// callers must treat a miss as "not cached" rather than "does not exist".
func (r *Runtime) registerCacheFunctions(b wazero.HostModuleBuilder, p plugindom.Plugin, logs *pluginLogger) {
	prefix := cacheKeyPrefix(p.Name)

	// paca.cache_get(keyPtr, keyLen, valuePtrPtr, valueLenPtr)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			key, err := readString(m, stack[0], stack[1])
			if err != nil || key == "" || r.services.Cache == nil {
				m.Memory().WriteUint32Le(uint32(stack[2]), 0)
				m.Memory().WriteUint32Le(uint32(stack[3]), 0)
				return
			}

			var value string
			hit, err := r.services.Cache.Get(ctx, prefix+key, &value)
			if err != nil {
				r.log.Error("paca.cache_get", "plugin", p.Name, "error", err)
			}
			if !hit {
				m.Memory().WriteUint32Le(uint32(stack[2]), 0)
				m.Memory().WriteUint32Le(uint32(stack[3]), 0)
				return
			}
			ptrLen, err := writeToMemory(ctx, m, []byte(value))
			if err != nil {
				m.Memory().WriteUint32Le(uint32(stack[2]), 0)
				m.Memory().WriteUint32Le(uint32(stack[3]), 0)
				return
			}
			m.Memory().WriteUint32Le(uint32(stack[2]), uint32(ptrLen[0]))
			m.Memory().WriteUint32Le(uint32(stack[3]), uint32(ptrLen[1]))
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64},
			nil).
		Export("cache_get")

	// paca.cache_set(keyPtr, keyLen, valuePtr, valueLen, ttlSeconds i32) -> (ok i32)
	// A ttlSeconds of 0, or above maxPluginCacheTTL, stores the value for
	// maxPluginCacheTTL. A value over the plugin's quota is refused. A negative
	// ttlSeconds is rejected (ok=0) rather than forwarded to Redis, which
	// would otherwise reject it as an invalid expire time.
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			key, _ := readString(m, stack[0], stack[1])
			value, _ := readString(m, stack[2], stack[3])
			ttlSeconds := int32(stack[4])
			if key == "" || r.services.Cache == nil || ttlSeconds < 0 {
				stack[0] = 0
				return
			}

			ttl := time.Duration(ttlSeconds) * time.Second
			if ttl == 0 || ttl > maxPluginCacheTTL {
				ttl = maxPluginCacheTTL
			}
			if len(key) > maxPluginKeyBytes || len(value) > maxPluginValueBytes {
				if len(key) <= maxPluginKeyBytes {
					// As with a refused quota, don't keep serving the older value.
					if err := r.services.Cache.DeleteWithinQuota(ctx, prefix, key); err != nil {
						r.log.Error("paca.cache_set", "plugin", p.Name, "error", err)
					}
				}
				logs.write(ctx, slog.LevelWarn, "paca.cache_set refused: key or value too large")
				stack[0] = 0
				return
			}
			stored, err := r.services.Cache.SetWithinQuota(ctx, prefix, key, value, ttl, r.limits.MaxCacheKeys, r.limits.MaxCacheBytes)
			if err != nil {
				r.log.Error("paca.cache_set", "plugin", p.Name, "error", err)
				stack[0] = 0
				return
			}
			if !stored {
				logs.write(ctx, slog.LevelWarn, "paca.cache_set refused: cache quota exceeded")
				stack[0] = 0
				return
			}
			stack[0] = 1
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI32},
			[]api.ValueType{api.ValueTypeI32}).
		Export("cache_set")

	// paca.cache_delete(keyPtr, keyLen) -> (ok i32)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			key, _ := readString(m, stack[0], stack[1])
			if key == "" || r.services.Cache == nil {
				stack[0] = 0
				return
			}
			if err := r.services.Cache.DeleteWithinQuota(ctx, prefix, key); err != nil {
				r.log.Error("paca.cache_delete", "plugin", p.Name, "error", err)
				stack[0] = 0
				return
			}
			stack[0] = 1
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64},
			[]api.ValueType{api.ValueTypeI32}).
		Export("cache_delete")
}

// execQuery runs a SELECT statement scoped to the plugin schema and returns a
// dbQueryResult JSON-encoded result. caller is the requesting plugin, used to
// redact sensitive columns (core, or declared by other plugins) the query
// reaches, and to gate DML-with-RETURNING writes to sensitive tables (see
// sensitiveColumnsForQuery and checkWriteAllowed).
func (r *Runtime) execQuery(ctx context.Context, caller plugindom.Plugin, schema, sqlStr, paramsJSON string) (*dbQueryResult, error) {
	// Allow SELECT and DML statements that use RETURNING.
	verb, err := validatePluginSQL(sqlStr, sqlModeQuery)
	if err != nil {
		return nil, fmt.Errorf("paca.db_query: %w", err)
	}
	isDML := verb != "select"
	if isDML {
		if err := r.checkWriteAllowed(caller, sqlStr, "paca.db_query"); err != nil {
			return nil, err
		}
	}

	// Redaction below masks result columns by output name only, so a SELECT
	// that reaches a sensitive table must keep every sensitive value under a
	// recognisable name (see checkSensitiveReadShape).
	var aliases []string
	var readCols map[string]struct{}
	if tables, cols := r.sensitiveReadTables(caller, sqlStr); len(tables) > 0 {
		readCols = cols
		aliases, err = checkSensitiveReadShape(sqlStr, cols, tables, func(table string) (map[string]struct{}, error) {
			return r.tableColumns(ctx, tables[table], table)
		})
		if err != nil {
			return nil, fmt.Errorf("paca.db_query: %w", err)
		}
	}

	var queryParams []any
	if paramsJSON != "" && paramsJSON != "null" {
		if err := json.Unmarshal([]byte(paramsJSON), &queryParams); err != nil {
			return nil, fmt.Errorf("paca.db_query: parse params: %w", err)
		}
	}

	// A SELECT can still write by calling a function, so it runs read-only.
	tx, err := r.services.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: !isDML})
	if err != nil {
		return nil, fmt.Errorf("paca.db_query: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, "SET LOCAL search_path TO "+schema+",public"); err != nil {
		return nil, fmt.Errorf("paca.db_query: set search_path: %w", err)
	}
	if isDML {
		if err := checkWriteTargets(ctx, tx, schema, sqlStr, queryParams); err != nil {
			return nil, fmt.Errorf("paca.db_query: %w", err)
		}
	}

	rows, err := tx.QueryContext(ctx, sqlStr, queryParams...)
	if err != nil {
		return nil, fmt.Errorf("paca.db_query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	colTypes, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	// The driver returns text/json/jsonb columns as []byte; encoding/json would
	// otherwise base64-encode those when marshaling the result across the WASM
	// boundary, corrupting the value for the plugin. Convert those columns to
	// string so plugins receive the raw text. Genuinely binary columns (bytea)
	// are left as []byte so they keep going through the safe base64 path.
	isTextColumn := make([]bool, len(colTypes))
	for i, ct := range colTypes {
		isTextColumn[i] = strings.ToUpper(ct.DatabaseTypeName()) != "BYTEA"
	}
	result := &dbQueryResult{Columns: cols}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		for i, v := range vals {
			if b, ok := v.([]byte); ok && isTextColumn[i] {
				vals[i] = string(b)
			}
		}
		result.Rows = append(result.Rows, vals)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("paca.db_query: commit: %w", err)
	}

	if sensitive := r.effectiveSensitiveColumns(caller, sqlStr, readCols, aliases); len(sensitive) > 0 {
		redactColumns(result.Columns, result.Rows, sensitive)
	}

	return result, nil
}

// coreSensitiveFields lists platform database columns that
// db_query/db_query2/db_exec must always treat as sensitive, regardless of
// which schema a plugin's search_path resolves them through. Nobody "owns"
// this data the way a plugin owns its own schema (declared via
// BackendManifest.SensitiveFields) — a plugin may only read or write it if
// it explicitly lists the field in its own manifest's
// RequestedSensitiveFields, which must be surfaced to admins in the plugin
// marketplace before install so the request is visible, not silently
// granted.
//
// github_integrations/github_repositories used to live here too (they
// predate the per-plugin schema model and lived in core `public`), but
// migrations/000007_remove_github_tables.sql dropped them from public and
// paca-plugin-github/backend/migrations/0001_create_github_tables.sql
// recreates them under its own plugin_data_com_paca_github schema — so
// they're now an ordinary plugin-owned-schema case, protected via that
// plugin's own BackendManifest.SensitiveFields instead of this registry.
var coreSensitiveFields = map[string][]string{
	"users":                       {"password_hash"},
	"api_keys":                    {"key_hash"},
	"agents":                      {"llm_api_key_secret", "cli_api_key_secret", "acp_bridge_token_hash", "mcp_api_key_hash"},
	"agent_mcp_servers":           {"env", "headers"},
	"agent_environment_variables": {"encrypted_value"},
	"automation_webhook_tokens":   {"token_hash"},
	"environments":                {"secret_key_encrypted"},
	"oauth_clients":               {"secret_hash"},
	"oauth_tokens":                {"signature", "session_data", "form_data"},
	"oidc_providers":              {"client_secret"},
	"password_set_tokens":         {"token_hash"},
	"projects":                    {"jev_api_key_secret"},
	"push_vapid_keys":             {"private_key"},
	"user_mfa":                    {"secret_enc"},
}

// alwaysBlockedWriteTables lists core tables that define identity and
// authorization — who a user is, what a role or project membership grants,
// how a password gets reset — which no plugin may ever write to, no matter
// what it declares in RequestedSensitiveFields. coreSensitiveFields above
// governs secret *values* and can be unlocked column by column; these
// tables are different in kind, because the write itself is the attack:
// "INSERT INTO role_attachments ..." or
// "INSERT INTO project_members ..." hands the writer a different
// principal's privileges rather than exposing a value, and for a
// single-sensitive-column table (users, api_keys) requesting that one
// column would otherwise unlock unrestricted writes to the whole table
// under the coreSensitiveFields model. checkWriteAllowed rejects any DML
// statement referencing one of these outright, before it ever consults
// RequestedSensitiveFields. Reads are unaffected: SELECTing role/membership
// metadata (e.g. for paca.members_list-style dashboards) is still governed
// by coreSensitiveFields as before — these tables have no sensitive value
// column to redact, so an ordinary SELECT already returns everything.
var alwaysBlockedWriteTables = map[string]struct{}{
	"roles":                 {},
	"role_attachments":      {},
	"project_members":       {},
	"project_groups":        {},
	"project_group_members": {},
	"users":                 {},
	"accounts":              {},
	"api_keys":              {},
	"password_set_tokens":   {},
	// Sign-in: a row here is a way into someone's account, or decides how
	// accounts are signed in to (GHSA-75qh-5vr2-p56q).
	"auth_security_settings": {},
	"oauth_clients":          {},
	"oauth_tokens":           {},
	"oidc_providers":         {},
	"push_vapid_keys":        {},
	"user_identities":        {},
	"user_mfa":               {},
	"user_passkeys":          {},
	// Holds what an administrator approved for each plugin: a plugin that
	// could write it would grant itself the encryption key.
	"plugins": {},
}

// isAlwaysBlockedWriteTable reports whether ref resolves to a core table in
// alwaysBlockedWriteTables: unqualified, or explicitly "public"-qualified —
// the same resolution sensitiveTableColumns applies for reads. A reference
// explicitly qualified with any other schema name (including a plugin's own)
// never matches, the same fail-safe-toward-core-only rule used there.
func isAlwaysBlockedWriteTable(ref tableRef) bool {
	if ref.schema != "" && !strings.EqualFold(ref.schema, "public") {
		return false
	}
	_, blocked := alwaysBlockedWriteTables[ref.table]
	return blocked
}

// stripSQLComments replaces SQL line comments (-- ...) and PostgreSQL nested
// block comments (/* ... /* ... */ ... */) with a single space, while skipping
// single-quoted, E'...' escaped, and dollar-quoted string literals (replaced
// with ”) and preserving double-quoted identifiers verbatim. That prevents
// both comment-between-tokens tricks ("FROM/*x*/users"), nested block comment
// escapes ("FROM /* /* */ x */ users"), and comment markers inside string or
// identifier literals ("SELECT '--', password_hash FROM users") from defeating
// read redaction or write blocking.
func stripSQLComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	n := len(s)
	for i := 0; i < n; {
		c := s[i]
		switch {
		case c == '-' && i+1 < n && s[i+1] == '-':
			b.WriteByte(' ')
			i = skipSQLLineComment(s, i)
		case c == '/' && i+1 < n && s[i+1] == '*':
			depth := 1
			i += 2
			for i < n && depth > 0 {
				switch {
				case s[i] == '/' && i+1 < n && s[i+1] == '*':
					depth++
					i += 2
				case s[i] == '*' && i+1 < n && s[i+1] == '/':
					depth--
					i += 2
				default:
					i++
				}
			}
			b.WriteByte(' ')
		case (c == 'e' || c == 'E') && i+1 < n && s[i+1] == '\'' && (i == 0 || !isSQLIdentPart(s[i-1])):
			end, err := skipQuoted(s, i+1, '\'', true)
			b.WriteString("''")
			if err != nil {
				i = n
			} else {
				i = end
			}
		case c == '\'':
			end, err := skipQuoted(s, i, '\'', false)
			b.WriteString("''")
			if err != nil {
				i = n
			} else {
				i = end
			}
		case c == '"':
			end, err := skipQuoted(s, i, '"', false)
			if err != nil {
				b.WriteString(s[i:])
				i = n
			} else {
				b.WriteString(s[i:end])
				i = end
			}
		case c == '$':
			j := i + 1
			if j < n && s[j] >= '0' && s[j] <= '9' {
				b.WriteByte(c)
				i++
				continue
			}
			for j < n && isSQLIdentPart(s[j]) && s[j] != '$' {
				j++
			}
			if j < n && s[j] == '$' {
				tag := s[i : j+1]
				idx := strings.Index(s[j+1:], tag)
				b.WriteString("''")
				if idx < 0 {
					i = n
				} else {
					i = j + 1 + idx + len(tag)
				}
				continue
			}
			b.WriteByte(c)
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// isSQLIdentToken reports whether t is an unquoted or double-quoted SQL
// identifier token produced by lexSQL.
func isSQLIdentToken(t sqlToken) bool {
	return t.kind == sqlTokWord || t.kind == sqlTokQuotedIdent
}

// isFromListTerminator reports whether t terminates a FROM or USING table list
// when encountered at top-level delimiter depth. Only PostgreSQL reserved
// keywords that cannot be used as unquoted table aliases are listed here.
func isFromListTerminator(t sqlToken) bool {
	if t.kind == sqlTokSemicolon {
		return true
	}
	if t.kind != sqlTokWord {
		return false
	}
	switch t.text {
	case "where", "group", "order", "having", "limit", "offset",
		"returning", "union", "except", "intersect", "window",
		"fetch", "for", "into":
		return true
	default:
		return false
	}
}

// isOnlyModifier reports whether toks[i] is PostgreSQL's ONLY inheritance
// modifier (either "ONLY table" or "ONLY (table)") rather than a literal table
// or schema named "only".
func isOnlyModifier(toks []sqlToken, i int) bool {
	if i >= len(toks) || toks[i].kind != sqlTokWord || toks[i].text != "only" {
		return false
	}
	if i+1 >= len(toks) {
		return false
	}
	next := toks[i+1]
	if next.kind == sqlTokOther && next.text == "(" {
		return true
	}
	if !isSQLIdentToken(next) {
		return false
	}
	if next.kind == sqlTokQuotedIdent {
		return true
	}
	if isFromListTerminator(next) {
		return false
	}
	switch next.text {
	case "as", "set", "join", "on", "using", "inner", "left", "right", "full", "outer", "cross", "natural":
		return false
	}
	return true
}

// tableRef is a (possibly schema-qualified) table reference extracted from
// SQL text. Schema is empty when the reference is unqualified.
type tableRef struct {
	schema string
	table  string
}

// newTableRef builds a tableRef from up to three identifier segments:
// unqualified (first), schema-qualified (first.second), or
// catalog-and-schema-qualified (first.second.third).
func newTableRef(first, second, third string) tableRef {
	if third != "" {
		return tableRef{schema: strings.ToLower(second), table: strings.ToLower(third)}
	}
	if second != "" {
		return tableRef{schema: strings.ToLower(first), table: strings.ToLower(second)}
	}
	return tableRef{table: strings.ToLower(first)}
}

// extractTableRefAt extracts a 1-, 2-, or 3-part (catalog.)?(schema.)?table
// reference starting at toks[i], skipping any leading '(' tokens and optional
// PostgreSQL ONLY modifiers (both "ONLY table" and "ONLY (table)").
func extractTableRefAt(toks []sqlToken, i int) (tableRef, bool) {
	for i < len(toks) {
		if toks[i].kind == sqlTokOther && toks[i].text == "(" {
			i++
			continue
		}
		if isOnlyModifier(toks, i) {
			i++
			continue
		}
		break
	}
	if i >= len(toks) || !isSQLIdentToken(toks[i]) {
		return tableRef{}, false
	}
	first := toks[i].text
	i++
	var second, third string
	if i+1 < len(toks) && toks[i].kind == sqlTokOther && toks[i].text == "." && isSQLIdentToken(toks[i+1]) {
		second = toks[i+1].text
		i += 2
		if i+1 < len(toks) && toks[i].kind == sqlTokOther && toks[i].text == "." && isSQLIdentToken(toks[i+1]) {
			third = toks[i+1].text
		}
	}
	return newTableRef(first, second, third), true
}

// scanFromUsingList scans a FROM or USING table list starting at toks[start]
// in a delimiter-depth-aware pass, extracting the leading table reference
// after every top-level comma until the clause ends (at a top-level clause
// terminator, semicolon, or closing parenthesis that exits the enclosing
// subquery/group). Unlike a flat regex, this keeps scanning past joined or
// parenthesized items so comma-separated tables after "(a JOIN b ON ...)" or
// "a JOIN b ON ..." are not dropped.
func scanFromUsingList(toks []sqlToken, start int) []tableRef {
	var refs []tableRef
	parenDepth := 0
	bracketDepth := 0
	for i := start; i < len(toks); i++ {
		t := toks[i]
		if t.kind == sqlTokOther {
			switch t.text {
			case "(":
				parenDepth++
				continue
			case ")":
				if parenDepth == 0 {
					return refs
				}
				parenDepth--
				continue
			case "[":
				bracketDepth++
				continue
			case "]":
				if bracketDepth > 0 {
					bracketDepth--
				}
				continue
			case ",":
				if parenDepth == 0 && bracketDepth == 0 {
					if ref, ok := extractTableRefAt(toks, i+1); ok {
						refs = append(refs, ref)
					}
				}
				continue
			}
		}
		if parenDepth == 0 && bracketDepth == 0 && isFromListTerminator(t) {
			return refs
		}
	}
	return refs
}

// parenGroupHasJoinOrOnly reports whether the balanced "(...)" group starting
// at toks[openIdx] contains a JOIN or ONLY keyword, distinguishing a
// parenthesized table reference (e.g. "DELETE ... USING (a JOIN b ON true)")
// from a JOIN ... USING (col1, col2) column list.
func parenGroupHasJoinOrOnly(toks []sqlToken, openIdx int) bool {
	if openIdx >= len(toks) || toks[openIdx].kind != sqlTokOther || toks[openIdx].text != "(" {
		return false
	}
	depth := 0
	for i := openIdx; i < len(toks); i++ {
		t := toks[i]
		if t.kind == sqlTokOther {
			switch t.text {
			case "(":
				depth++
			case ")":
				depth--
				if depth == 0 {
					return false
				}
			}
			continue
		}
		if t.kind == sqlTokWord && (t.text == "join" || t.text == "only") {
			return true
		}
	}
	return false
}

// referencedTablesFromTokens extracts every (schema, table) reference from a
// lexed SQL token stream: every FROM/JOIN/INTO/USING target, every UPDATE
// target, every TABLE shorthand reference, and every comma-separated table in
// a FROM or USING list, regardless of where in the statement it appears.
func referencedTablesFromTokens(toks []sqlToken) []tableRef {
	var refs []tableRef
	for i, t := range toks {
		if t.kind != sqlTokWord {
			continue
		}
		switch t.text {
		case "from":
			if i > 0 && toks[i-1].kind == sqlTokWord && toks[i-1].text == "distinct" {
				continue
			}
			if ref, ok := extractTableRefAt(toks, i+1); ok {
				refs = append(refs, ref)
			}
			refs = append(refs, scanFromUsingList(toks, i+1)...)
		case "using":
			isParen := i+1 < len(toks) && toks[i+1].kind == sqlTokOther && toks[i+1].text == "("
			if !isParen || parenGroupHasJoinOrOnly(toks, i+1) {
				if ref, ok := extractTableRefAt(toks, i+1); ok {
					refs = append(refs, ref)
				}
			}
			refs = append(refs, scanFromUsingList(toks, i+1)...)
		case "join", "into", "update", "table":
			if ref, ok := extractTableRefAt(toks, i+1); ok {
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

// referencedTables extracts every (schema, table) reference in sqlStr —
// every FROM/JOIN/INTO/USING target, every UPDATE target, every TABLE
// shorthand reference, and every table in a comma-separated FROM/USING list —
// regardless of where in the statement it appears. It deliberately
// over-matches rather than trying to identify a single "primary" table,
// since a single statement (UPDATE ... FROM, DELETE ... USING,
// INSERT ... SELECT ... FROM, "FROM a, b, c") can touch more than one table
// at once; every table it touches is treated the same way by both read
// redaction and write blocking.
func referencedTables(sqlStr string) []tableRef {
	toks, err := lexSQL(sqlStr)
	if err != nil {
		return nil
	}
	return referencedTablesFromTokens(toks)
}

// sensitiveTableColumns returns the sensitive columns declared for a
// resolved (schema, table) reference and, when the table belongs to another
// plugin's own schema rather than being a core table, that plugin's name
// (owner is "" for core fields, since nobody owns those). callerSchema is
// the calling plugin's own schema: a reference into it is never sensitive,
// since a plugin always has full access to its own data.
//
// An unqualified table name (schema == "") can only ever resolve to the
// caller's own schema or the core `public` schema (search_path never
// reaches another plugin's schema without explicit qualification), so it's
// checked against the core registry directly. This means a plugin that
// happens to name one of its own tables identically to a core table (e.g.
// "users") would have that column over-redacted/write-blocked too — a
// fail-safe false positive, not a false negative.
func (r *Runtime) sensitiveTableColumns(callerSchema string, ref tableRef) (owner string, cols []string) {
	if ref.schema != "" && strings.EqualFold(ref.schema, callerSchema) {
		return "", nil
	}
	if ref.schema == "" || strings.EqualFold(ref.schema, "public") {
		return "", coreSensitiveFields[ref.table]
	}

	r.mu.RLock()
	defer r.mu.RUnlock()
	for name, inst := range r.plugins {
		if !strings.EqualFold(schemaName(name), ref.schema) {
			continue
		}
		if inst.plugin.Manifest.Backend == nil {
			return name, nil
		}
		return name, inst.plugin.Manifest.Backend.SensitiveFields[ref.table]
	}
	return "", nil
}

// isRequestedSensitiveField reports whether caller's own manifest declares
// wanting access to table.column, and an administrator approved it, where owner is "" for a core field or the
// owning plugin's ID for a field declared sensitive in that plugin's own
// SensitiveFields.
func isRequestedSensitiveField(caller plugindom.Plugin, owner, table, col string) bool {
	if caller.Manifest.Backend == nil {
		return false
	}
	var key string
	if owner == "" {
		key = table + "." + col
	} else {
		key = owner + ":" + table + "." + col
	}
	for _, f := range caller.Manifest.Backend.RequestedSensitiveFields {
		if strings.EqualFold(f, key) {
			return slices.Contains(caller.GrantedConfigKeys, plugindom.SensitiveFieldCapability(key))
		}
	}
	return false
}

// sensitiveColumnAliasRe finds "<col> AS <alias>" for a specific sensitive
// column name — built per-column since the name is interpolated into the
// pattern — so that redaction can key on the result column's alias, not
// just its un-aliased name. redactColumns only ever sees the query's output
// column names, so "SELECT password_hash AS ph FROM users" would otherwise
// return "ph" unredacted even though sensitiveColumnsForQuery correctly
// identified users.password_hash as sensitive: it never connects "ph" back
// to "password_hash" without this. Requires the explicit AS keyword — an
// implicit alias ("password_hash ph") isn't distinguishable by pattern
// match alone from "password_hash FROM ..." (FROM would parse as the
// "alias") without a real parser, so it isn't covered.
func sensitiveColumnAliasRe(col string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(col) + `\s+as\s+"?([A-Za-z_][A-Za-z0-9_]*)"?`)
}

// sensitiveColumnsForQuery returns the set of lowercased column names that
// must be redacted in the result of sqlStr run by caller: for every
// FROM/JOIN table the query references, any sensitive column declared for
// it (core, or another plugin's own SensitiveFields) that caller hasn't
// explicitly requested access to via its own RequestedSensitiveFields —
// plus any "AS alias" the query renames that column to, so the alias is
// redacted in the result under its own name too (see sensitiveColumnAliasRe).
func (r *Runtime) sensitiveColumnsForQuery(caller plugindom.Plugin, sqlStr string) map[string]struct{} {
	callerSchema := schemaName(caller.Name)
	stripped := stripSQLComments(sqlStr)
	sensitive := make(map[string]struct{})
	for _, ref := range referencedTables(sqlStr) {
		owner, cols := r.sensitiveTableColumns(callerSchema, ref)
		for _, col := range cols {
			if isRequestedSensitiveField(caller, owner, ref.table, col) {
				continue
			}
			sensitive[strings.ToLower(col)] = struct{}{}
			for _, m := range sensitiveColumnAliasRe(col).FindAllStringSubmatch(stripped, -1) {
				sensitive[strings.ToLower(m[1])] = struct{}{}
			}
		}
	}
	return sensitive
}

// effectiveSensitiveColumns merges the regex-derived sensitive columns with
// the fallback sensitive columns and aliases discovered by sensitiveReadTables
// / checkSensitiveReadShape so redaction cannot be skipped when a query's
// table spelling was caught only by the token-scan fallback.
func (r *Runtime) effectiveSensitiveColumns(caller plugindom.Plugin, sqlStr string, readCols map[string]struct{}, aliases []string) map[string]struct{} {
	sensitive := r.sensitiveColumnsForQuery(caller, sqlStr)
	for col := range readCols {
		sensitive[strings.ToLower(col)] = struct{}{}
	}
	for _, a := range aliases {
		sensitive[strings.ToLower(a)] = struct{}{}
	}
	return sensitive
}

// checkWriteAllowed rejects an INSERT/UPDATE/DELETE statement outright when
// any table it references — its write target, or a source table pulled in
// via UPDATE ... FROM, DELETE ... USING, or INSERT ... SELECT ... FROM —
// has a declared-sensitive column (core, or another plugin's own
// SensitiveFields) that caller hasn't requested access to. A table's
// sensitive columns must *all* be individually requested for that table to
// be exempted: requesting access to one sensitive column of a table does
// not grant access to that table's other, unrequested sensitive columns.
// A table listed in alwaysBlockedWriteTables is rejected unconditionally,
// before any of that — see that var's doc for why it can't be requested.
//
// Unlike reads, sensitivity can't be masked away column-by-column for a
// write — the value could already have been copied into another column, or
// into the caller's own schema, by the time the statement finishes — so
// the whole statement is rejected before it ever reaches Postgres. A table
// with no declared sensitive columns is unaffected (out of scope, same
// boundary as read redaction). funcName is used only in the returned error
// to name the host function that rejected the call.
func (r *Runtime) checkWriteAllowed(caller plugindom.Plugin, sqlStr, funcName string) error {
	toks, err := lexSQL(sqlStr)
	if err != nil {
		return fmt.Errorf("%s: %w", funcName, err)
	}
	callerSchema := schemaName(caller.Name)
	for _, ref := range referencedTablesFromTokens(toks) {
		if isAlwaysBlockedWriteTable(ref) {
			return fmt.Errorf("%s: table %q may not be written to by plugins", funcName, ref.table)
		}
		owner, cols := r.sensitiveTableColumns(callerSchema, ref)
		for _, col := range cols {
			if isRequestedSensitiveField(caller, owner, ref.table, col) {
				continue
			}
			return fmt.Errorf("%s: table %q has sensitive fields this plugin has no access to (declare requestedSensitiveFields in plugin.json and have an administrator approve them)", funcName, ref.table)
		}
	}
	return nil
}

// redactColumns overwrites every row's value with "***" at each column index
// whose lowercased name is in sensitive.
func redactColumns(cols []string, rows [][]any, sensitive map[string]struct{}) {
	for i, col := range cols {
		if _, ok := sensitive[strings.ToLower(col)]; !ok {
			continue
		}
		for _, row := range rows {
			row[i] = "***"
		}
	}
}

// execStatement runs a single INSERT/UPDATE/DELETE statement scoped to the plugin schema.
func (r *Runtime) execStatement(ctx context.Context, caller plugindom.Plugin, schema, sqlStr, paramsJSON string) (int64, error) {
	if _, err := validatePluginSQL(sqlStr, sqlModeExec); err != nil {
		return 0, fmt.Errorf("paca.db_exec: %w", err)
	}
	if err := r.checkWriteAllowed(caller, sqlStr, "paca.db_exec"); err != nil {
		return 0, err
	}

	var queryParams []any
	if paramsJSON != "" && paramsJSON != "null" {
		if err := json.Unmarshal([]byte(paramsJSON), &queryParams); err != nil {
			return 0, fmt.Errorf("paca.db_exec: parse params: %w", err)
		}
	}

	tx, err := r.services.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("paca.db_exec: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, "SET LOCAL search_path TO "+schema+",public"); err != nil {
		return 0, fmt.Errorf("paca.db_exec: set search_path: %w", err)
	}
	if err := checkWriteTargets(ctx, tx, schema, sqlStr, queryParams); err != nil {
		return 0, fmt.Errorf("paca.db_exec: %w", err)
	}

	res, err := tx.ExecContext(ctx, sqlStr, queryParams...)
	if err != nil {
		return 0, fmt.Errorf("paca.db_exec: %w", err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("paca.db_exec: commit: %w", err)
	}
	return rowsAffected, nil
}

// -------------------------------------------------------------------------
// PLUG-BE-05: Core read-only functions
// -------------------------------------------------------------------------

// loadTaskAssigneeIDs batch-loads task_assignees for taskIDs, returning a map
// keyed by task ID (tasks with no assignees are simply absent from the map).
func (r *Runtime) loadTaskAssigneeIDs(ctx context.Context, taskIDs []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	result := make(map[uuid.UUID][]uuid.UUID, len(taskIDs))
	if len(taskIDs) == 0 {
		return result, nil
	}
	placeholders := make([]string, len(taskIDs))
	args := make([]any, len(taskIDs))
	for i, id := range taskIDs {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}
	rows, err := r.services.DB.QueryContext(ctx,
		`SELECT task_id, member_id FROM task_assignees WHERE task_id IN (`+strings.Join(placeholders, ",")+`) ORDER BY assigned_at ASC`,
		args...)
	if err != nil {
		return nil, fmt.Errorf("load task assignees: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var taskID, memberID uuid.UUID
		if err := rows.Scan(&taskID, &memberID); err != nil {
			return nil, fmt.Errorf("load task assignees: scan: %w", err)
		}
		result[taskID] = append(result[taskID], memberID)
	}
	return result, rows.Err()
}

// registerCoreFunctions adds paca.tasks_list, paca.task_get,
// paca.project_get, paca.members_list to the host module builder.
// While serving a request in a project they return that project's data only;
// otherwise the plugin names the project, as it can through db_query.
func (r *Runtime) registerCoreFunctions(b wazero.HostModuleBuilder, _ plugindom.Plugin) {
	// paca.tasks_list(projectIdPtr, projectIdLen) -> (jsonPtr, jsonLen)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			projectIDStr, _ := readString(m, stack[0], stack[1])
			projectID, err := uuid.Parse(projectIDStr)
			if err != nil {
				copy(stack, writeErrorResult(ctx, m, fmt.Errorf("paca.tasks_list: invalid project_id: %w", err)))
				return
			}
			if err := checkRequestProject(ctx, projectID); err != nil {
				copy(stack, writeErrorResult(ctx, m, fmt.Errorf("paca.tasks_list: %w", err)))
				return
			}

			rows, err := r.services.DB.QueryContext(ctx,
				`SELECT id, title, status_id, task_number FROM tasks
				 WHERE project_id = $1 AND deleted_at IS NULL
				 ORDER BY task_number DESC LIMIT 100`, projectID)
			if err != nil {
				copy(stack, writeErrorResult(ctx, m, err))
				return
			}

			type taskRow struct {
				id       uuid.UUID
				title    string
				statusID *uuid.UUID
				num      int
			}
			var taskRows []taskRow
			for rows.Next() {
				var tr taskRow
				if err := rows.Scan(&tr.id, &tr.title, &tr.statusID, &tr.num); err != nil {
					_ = rows.Close()
					copy(stack, writeErrorResult(ctx, m, err))
					return
				}
				taskRows = append(taskRows, tr)
			}
			_ = rows.Close()
			if err := rows.Err(); err != nil {
				copy(stack, writeErrorResult(ctx, m, err))
				return
			}

			taskIDs := make([]uuid.UUID, len(taskRows))
			for i, tr := range taskRows {
				taskIDs[i] = tr.id
			}
			assigneeIDs, err := r.loadTaskAssigneeIDs(ctx, taskIDs)
			if err != nil {
				copy(stack, writeErrorResult(ctx, m, err))
				return
			}

			var tasks []map[string]any
			for _, tr := range taskRows {
				tasks = append(tasks, map[string]any{
					"id": tr.id, "title": tr.title, "status_id": tr.statusID,
					"assignee_ids": assigneeIDs[tr.id], "task_number": tr.num,
				})
			}
			copy(stack, writeJSONResult(ctx, m, tasks))
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64},
			[]api.ValueType{api.ValueTypeI64, api.ValueTypeI64}).
		Export("tasks_list")

	// paca.task_get(taskIdPtr, taskIdLen) -> (jsonPtr, jsonLen)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			taskIDStr, _ := readString(m, stack[0], stack[1])
			taskID, err := uuid.Parse(taskIDStr)
			if err != nil {
				copy(stack, writeErrorResult(ctx, m, err))
				return
			}

			query := `SELECT id, project_id, title, status_id, task_number
				 FROM tasks WHERE id = $1 AND deleted_at IS NULL`
			args := []any{taskID}
			if scope := requestProject(ctx); scope != "" {
				query += ` AND project_id = $2`
				args = append(args, scope)
			}
			row := r.services.DB.QueryRowContext(ctx, query, args...)
			var (
				id, projectID uuid.UUID
				title         string
				statusID      *uuid.UUID
				num           int
			)
			if err := row.Scan(&id, &projectID, &title, &statusID, &num); err != nil {
				copy(stack, writeErrorResult(ctx, m, err))
				return
			}
			assigneeIDs, err := r.loadTaskAssigneeIDs(ctx, []uuid.UUID{id})
			if err != nil {
				copy(stack, writeErrorResult(ctx, m, err))
				return
			}
			copy(stack, writeJSONResult(ctx, m, map[string]any{
				"id": id, "project_id": projectID, "title": title,
				"status_id": statusID, "assignee_ids": assigneeIDs[id], "task_number": num,
			}))
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64},
			[]api.ValueType{api.ValueTypeI64, api.ValueTypeI64}).
		Export("task_get")

	// paca.project_get(projectIdPtr, projectIdLen) -> (jsonPtr, jsonLen)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			projectIDStr, _ := readString(m, stack[0], stack[1])
			projectID, err := uuid.Parse(projectIDStr)
			if err != nil {
				copy(stack, writeErrorResult(ctx, m, err))
				return
			}
			if err := checkRequestProject(ctx, projectID); err != nil {
				copy(stack, writeErrorResult(ctx, m, fmt.Errorf("paca.project_get: %w", err)))
				return
			}

			row := r.services.DB.QueryRowContext(ctx,
				`SELECT id, name, description, task_id_prefix FROM projects WHERE id = $1`, projectID)
			var id uuid.UUID
			var name, description, prefix string
			if err := row.Scan(&id, &name, &description, &prefix); err != nil {
				copy(stack, writeErrorResult(ctx, m, err))
				return
			}
			copy(stack, writeJSONResult(ctx, m, map[string]any{
				"id": id, "name": name, "description": description, "task_id_prefix": prefix,
			}))
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64},
			[]api.ValueType{api.ValueTypeI64, api.ValueTypeI64}).
		Export("project_get")

	// paca.members_list(projectIdPtr, projectIdLen) -> (jsonPtr, jsonLen)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			projectIDStr, _ := readString(m, stack[0], stack[1])
			projectID, err := uuid.Parse(projectIDStr)
			if err != nil {
				copy(stack, writeErrorResult(ctx, m, err))
				return
			}
			if err := checkRequestProject(ctx, projectID); err != nil {
				copy(stack, writeErrorResult(ctx, m, fmt.Errorf("paca.members_list: %w", err)))
				return
			}

			rows, err := r.services.DB.QueryContext(ctx,
				`SELECT pm.id, u.username, ac.name AS full_name,
				        COALESCE((SELECT string_agg(r.name, ', ' ORDER BY r.name)
				                    FROM roles r
				                   WHERE r.id IN (SELECT ra.role_id FROM effective_role_attachments ra
				                                   WHERE ra.project_id = pm.project_id
				                                     AND ra.account_id = pm.account_id)), '') AS role_name
				 FROM project_members pm
				 JOIN users u ON u.id = pm.account_id
				 JOIN accounts ac ON ac.id = u.id
				 WHERE pm.project_id = $1 AND pm.deleted_at IS NULL`, projectID)
			if err != nil {
				copy(stack, writeErrorResult(ctx, m, err))
				return
			}
			defer func() { _ = rows.Close() }()

			var members []map[string]any
			for rows.Next() {
				var id uuid.UUID
				var username, fullName, roleName string
				if err := rows.Scan(&id, &username, &fullName, &roleName); err != nil {
					copy(stack, writeErrorResult(ctx, m, err))
					return
				}
				members = append(members, map[string]any{
					"id": id, "username": username, "full_name": fullName, "role_name": roleName,
				})
			}
			copy(stack, writeJSONResult(ctx, m, members))
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64},
			[]api.ValueType{api.ValueTypeI64, api.ValueTypeI64}).
		Export("members_list")
}

// -------------------------------------------------------------------------
// Workspace branding read-only function
// -------------------------------------------------------------------------

// registerSettingsFunction adds paca.settings_get to the host module
// builder. Follows the same out-pointer-args convention as
// registerFetchFunction (no WASM result values; the guest passes pointers
// to where the host should write the response ptr/len).
func (r *Runtime) registerSettingsFunction(b wazero.HostModuleBuilder, _ plugindom.Plugin) {
	// paca.settings_get(resPtrPtr, resLenPtr)
	//   resPtrPtr – pointer to uint32 that receives response JSON ptr
	//   resLenPtr – pointer to uint32 that receives response JSON len
	//
	// Response JSON is a BrandingSnapshot on success, or {"error":"<msg>"} on
	// failure. No permission gate: this mirrors the public, unauthenticated
	// GET /branding endpoint, which already exposes the same data to anyone.
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			writeBack := func(ptrLen []uint64) {
				m.Memory().WriteUint32Le(uint32(stack[0]), uint32(ptrLen[0]))
				m.Memory().WriteUint32Le(uint32(stack[1]), uint32(ptrLen[1]))
			}
			if r.services.SettingsReader == nil {
				writeBack(writeJSONResult(ctx, m, map[string]string{"error": "settings_get: not configured"}))
				return
			}
			snap, err := r.services.SettingsReader.GetBranding(ctx)
			if err != nil {
				writeBack(writeJSONResult(ctx, m, map[string]string{"error": "settings_get: " + err.Error()}))
				return
			}
			ptrLen, size, werr := writeJSONResultChecked(ctx, m, snap)
			if werr != nil {
				writeBack(writeJSONResult(ctx, m, map[string]string{
					"error": responseTooLargeMessage("settings_get", size, remedyLessData),
					"code":  errCodeResponseTooLarge,
				}))
				return
			}
			writeBack(ptrLen)
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64}, nil).
		Export("settings_get")
}

// -------------------------------------------------------------------------
// PLUG-BE-06: HTTP host functions
// -------------------------------------------------------------------------

// pluginRequestKey is the context key used to pass the inbound HTTP request
// payload from the Gin handler to the host function bridge.
type pluginRequestKey struct{}

// WithPluginRequest attaches the serialised HTTP request payload to a context
// so that the host functions paca.http_request_body and
// paca.http_request_headers can retrieve it.
func WithPluginRequest(ctx context.Context, payload *HTTPRequest) context.Context {
	return context.WithValue(ctx, pluginRequestKey{}, payload)
}

// HTTPRequest is the serialised inbound request passed to
// HandleRequest and exposed via the HTTP host functions.
type HTTPRequest struct {
	Method     string            `json:"method"`
	Path       string            `json:"path"`
	Query      map[string]string `json:"query"`
	ProjectID  string            `json:"project_id"`
	CallerID   string            `json:"caller_id"`
	UserID     string            `json:"user_id"`
	CallerRole string            `json:"caller_role"`
	Headers    map[string]string `json:"headers"`
	Body       []byte            `json:"body"`

	// AccountKind is the accountdom.Kind of the caller (UserID is its account
	// id): "user", "agent" or "service_account". It stays on the host — never
	// serialised to the plugin — and exists so permission_check judges the
	// caller as the same principal the router's gates do. Empty means a user.
	AccountKind string `json:"-"`
}

// callerHolds reports whether the caller behind req may perform action, judged
// by the IAM engine the way the router's gates judge it: as the account the
// request authenticated as (a user, an agent or a service account), by that
// account's own role attachments and no one else's. The action is checked on project/<id> when the request carries a
// project (a built-in action on project/<id>, a plugin's own on
// project/<id>/plugin/<pluginID>), otherwise on the action's platform root,
// or — for a plugin's own (or any non-platform) action — on the plugin's
// platform resource plugin/<pluginID>. It fails closed: anything it cannot resolve is a "no".
func (r *Runtime) callerHolds(ctx context.Context, req *HTTPRequest, pluginID string, action iam.Action) bool {
	if req == nil || action == "" || r.services.Authorizer == nil {
		return false
	}

	var resource string
	switch {
	case req.ProjectID != "":
		pid, err := uuid.Parse(req.ProjectID)
		if err != nil {
			return false
		}
		resource = iam.ProjectResource(pid.String())
		if !iam.IsBuiltinAction(string(action)) && pluginID != "" {
			// A plugin's own action is checked on the plugin inside the project.
			resource = iam.PluginProjectResource(pid.String(), pluginID)
		}
	case iam.PlatformRootFor(string(action)) != "":
		resource = iam.PlatformRootFor(string(action))
	case pluginID != "":
		resource = "plugin/" + pluginID
	default:
		return false
	}

	accountID, err := uuid.Parse(req.UserID)
	if err != nil {
		return false
	}
	kind := req.AccountKind
	if kind == "" {
		kind = iam.PrincipalUser
	}
	principal := iam.Principal{Type: kind, ID: accountID.String()}
	granted, err := iam.AllowedAll(ctx, r.services.Authorizer, principal, resource, action)
	return err == nil && granted
}

func (r *Runtime) registerHTTPFunctions(b wazero.HostModuleBuilder, p plugindom.Plugin) {
	pluginID := p.ID.String()
	// paca.http_request_body() -> (bodyPtr, bodyLen)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			req, _ := ctx.Value(pluginRequestKey{}).(*HTTPRequest)
			if req == nil {
				stack[0], stack[1] = 0, 0
				return
			}
			ptrLen, _ := writeToMemory(ctx, m, req.Body)
			copy(stack, ptrLen)
		}), nil, []api.ValueType{api.ValueTypeI64, api.ValueTypeI64}).
		Export("http_request_body")

	// paca.http_request_headers() -> (jsonPtr, jsonLen)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			req, _ := ctx.Value(pluginRequestKey{}).(*HTTPRequest)
			if req == nil {
				stack[0], stack[1] = 0, 0
				return
			}
			copy(stack, writeJSONResult(ctx, m, req.Headers))
		}), nil, []api.ValueType{api.ValueTypeI64, api.ValueTypeI64}).
		Export("http_request_headers")

	// paca.http_caller_identity() -> (jsonPtr, jsonLen)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			req, _ := ctx.Value(pluginRequestKey{}).(*HTTPRequest)
			if req == nil {
				stack[0], stack[1] = 0, 0
				return
			}
			copy(stack, writeJSONResult(ctx, m, map[string]string{
				"caller_id":   req.CallerID,
				"user_id":     req.UserID,
				"caller_role": req.CallerRole,
				"project_id":  req.ProjectID,
			}))
		}), nil, []api.ValueType{api.ValueTypeI64, api.ValueTypeI64}).
		Export("http_caller_identity")

	// paca.http_respond(statusCode i32, bodyPtr, bodyLen) — no-op; response is
	// returned from HandleRequest by the SDK wrapper.
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(_ context.Context, _ api.Module, _ []uint64) {
		}), []api.ValueType{api.ValueTypeI32, api.ValueTypeI64, api.ValueTypeI64}, nil).
		Export("http_respond")

	// paca.permission_check(actionPtr, actionLen) -> (ok i32)
	//
	// Checks whether the current caller (from the request context set by
	// WithPluginRequest) may perform the given IAM action ("<domain>:<verb>",
	// built-in or plugin-declared), decided by the IAM engine exactly like
	// requireActions route middleware: on project/<id> when the request
	// carries a project_id, otherwise on the action's platform root or the
	// plugin's own resource plugin/<id>. An agent-API-key request is judged
	// as the agent itself — see callerHolds.
	//
	// This lets plugin backend code enforce finer-grained authorization
	// than the single all-or-nothing requireActions route gate allows —
	// e.g. "is caller the record's author OR may the caller
	// time_logging:manage_all" — without a second host round-trip per check.
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			action, _ := readString(m, stack[0], stack[1])
			req, _ := ctx.Value(pluginRequestKey{}).(*HTTPRequest)
			if r.callerHolds(ctx, req, pluginID, iam.Action(action)) {
				stack[0] = 1
				return
			}
			stack[0] = 0
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64}, []api.ValueType{api.ValueTypeI32}).
		Export("permission_check")
}

// -------------------------------------------------------------------------
// PLUG-BE-07: Event and utility functions
// -------------------------------------------------------------------------

func (r *Runtime) registerEventFunctions(b wazero.HostModuleBuilder, p plugindom.Plugin, logs *pluginLogger) {
	// paca.event_emit(topicPtr, topicLen, payloadPtr, payloadLen) -> (ok i32)
	// Refused (ok = 0) for a topic that is not the plugin's own, and for a
	// payload naming another project than the request's — see hostscope.go.
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			topic, _ := readString(m, stack[0], stack[1])
			payload, _ := readString(m, stack[2], stack[3])

			if r.services.Publisher != nil {
				var v any
				_ = json.Unmarshal([]byte(payload), &v)
				if v == nil {
					v = map[string]any{}
				}
				if !mayEmitTopic(p.Name, topic) {
					r.log.Warn("paca.event_emit: topic is not the plugin's own", "plugin", p.Name, "topic", topic)
					stack[0] = 0
					return
				}
				if err := checkPayloadProject(ctx, v); err != nil {
					r.log.Warn("paca.event_emit", "plugin", p.Name, "topic", topic, "error", err)
					stack[0] = 0
					return
				}
				if err := r.services.Publisher.Publish(ctx, "paca.events", map[string]any{
					"type":    topic,
					"source":  p.Name,
					"payload": v,
				}); err != nil {
					r.log.Error("paca.event_emit", "plugin", p.Name, "error", err)
					stack[0] = 0
					return
				}
				// Also durably queue this event for the automation engine,
				// but only when some loaded plugin actually declared a
				// Trigger for this topic — TriggersForTopic is the exact
				// same lookup worker.AutomationConsumer uses when it reads
				// this entry back, so a plugin emitting an event nobody
				// automates on never touches this stream.
				if len(r.TriggersForTopic(topic)) > 0 {
					if err := r.services.Publisher.Append(ctx, events.StreamPluginTriggerEvents, topic, v); err != nil {
						r.log.Error("paca.event_emit: append to automation trigger stream", "plugin", p.Name, "topic", topic, "error", err)
					}
				}
			}
			stack[0] = 1
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64},
			[]api.ValueType{api.ValueTypeI32}).
		Export("event_emit")

	// paca.event_subscribe — no-op; subscriptions are declared in plugin.json.
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(_ context.Context, _ api.Module, stack []uint64) {
			stack[0] = 1
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64},
			[]api.ValueType{api.ValueTypeI32}).
		Export("event_subscribe")

	// paca.activity_record(payloadPtr i64, payloadLen i64) -> ok i32
	// Appends a task-activity event to the paca.activities stream so the
	// ActivityConsumer worker can persist it to PostgreSQL.
	// Payload JSON shape:
	//   {"task_id":"uuid","activity_type":"task.checklist.created","content":{...}}
	// actor_id and project_id are derived from the request context to prevent
	// spoofing; plugin-supplied values for those fields are ignored.
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			raw, _ := readString(m, stack[0], stack[1])
			var inp struct {
				TaskID       string `json:"task_id"`
				ActivityType string `json:"activity_type"`
				Content      any    `json:"content"`
			}
			if err := json.Unmarshal([]byte(raw), &inp); err != nil || inp.TaskID == "" || inp.ActivityType == "" {
				r.log.Warn("paca.activity_record: invalid payload", "plugin", p.Name)
				stack[0] = 0
				return
			}

			// Validate task_id is a well-formed UUID.
			taskID, err := uuid.Parse(inp.TaskID)
			if err != nil {
				r.log.Warn("paca.activity_record: invalid task_id", "plugin", p.Name, "task_id", inp.TaskID)
				stack[0] = 0
				return
			}

			if !mayRecordActivity(p.Name, inp.ActivityType) {
				r.log.Warn("paca.activity_record: activity type is not the plugin's to record",
					"plugin", p.Name, "activity_type", inp.ActivityType)
				stack[0] = 0
				return
			}

			// Derive actor_id and project_id from the authenticated request
			// context.  These must not be trusted from the plugin payload to
			// prevent actor impersonation or cross-project writes.
			var actorID, projectIDStr string
			if req, ok := ctx.Value(pluginRequestKey{}).(*HTTPRequest); ok {
				actorID = req.UserID
				projectIDStr = req.ProjectID
			}

			if projectIDStr == "" {
				r.log.Warn("paca.activity_record: missing project context", "plugin", p.Name)
				stack[0] = 0
				return
			}
			projectID, err := uuid.Parse(projectIDStr)
			if err != nil {
				r.log.Warn("paca.activity_record: invalid project_id in context", "plugin", p.Name)
				stack[0] = 0
				return
			}

			// Require a non-empty actor_id so every activity has an
			// attributable author; an empty UserID indicates the request
			// is unauthenticated or the claim is missing.
			if actorID == "" {
				r.log.Warn("paca.activity_record: missing actor in context", "plugin", p.Name)
				stack[0] = 0
				return
			}

			// Verify the task belongs to the project derived from the request
			// context before writing to the activity stream.
			if r.services.DB == nil {
				r.log.Warn("paca.activity_record: DB not available", "plugin", p.Name)
				stack[0] = 0
				return
			}
			var exists bool
			if err := r.services.DB.QueryRowContext(ctx,
				`SELECT EXISTS(SELECT 1 FROM tasks WHERE id = $1 AND project_id = $2 AND deleted_at IS NULL)`,
				taskID, projectID).Scan(&exists); err != nil {
				r.log.Error("paca.activity_record: DB query failed",
					"plugin", p.Name, "task_id", taskID, "project_id", projectID, "error", err)
				stack[0] = 0
				return
			}
			if !exists {
				r.log.Warn("paca.activity_record: task not found in project",
					"plugin", p.Name, "task_id", taskID, "project_id", projectID)
				stack[0] = 0
				return
			}

			contentBytes, _ := json.Marshal(inp.Content)
			now := time.Now().UTC()
			activityID := uuid.New().String()
			payload := map[string]any{
				"id":            activityID,
				"task_id":       taskID.String(),
				"project_id":    projectID.String(),
				"activity_type": inp.ActivityType,
				"content":       string(contentBytes),
				"created_at":    now.Format(time.RFC3339Nano),
				"updated_at":    now.Format(time.RFC3339Nano),
			}
			payload["actor_id"] = actorID
			if r.services.Publisher != nil {
				var actorUUID *uuid.UUID
				if id, err := uuid.Parse(actorID); err == nil {
					actorUUID = &id
				}
				// Through the shared fanout like every other activity. A
				// plugin's own record is kept off the plugin event stream so a
				// plugin reacting to activity can't re-trigger itself.
				events.FanoutTo(ctx, r.services.Publisher, events.Event{
					Topic:            inp.ActivityType,
					Payload:          payload,
					ProjectID:        projectID,
					EntityType:       events.EntityTask,
					EntityID:         &taskID,
					ActorID:          actorUUID,
					Origin:           events.OriginUser,
					SkipPluginEvents: true,
				})
			}
			stack[0] = 1
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64},
			[]api.ValueType{api.ValueTypeI32}).
		Export("activity_record")

	// paca.log(level i32, msgPtr, msgLen)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			level := slog.LevelError
			switch int(stack[0]) {
			case 0:
				level = slog.LevelDebug
			case 1:
				level = slog.LevelInfo
			case 2:
				level = slog.LevelWarn
			}
			msg, _ := readString(m, stack[1], stack[2])
			logs.write(ctx, level, msg)
		}), []api.ValueType{api.ValueTypeI32, api.ValueTypeI64, api.ValueTypeI64}, nil).
		Export("log")

	// paca.config_get(keyPtr, keyLen, valuePtrPtr, valueLenPtr)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			key, err := readString(m, stack[0], stack[1])
			if err != nil || key == "" {
				m.Memory().WriteUint32Le(uint32(stack[2]), 0)
				m.Memory().WriteUint32Le(uint32(stack[3]), 0)
				return
			}
			if !r.mayReadConfigKey(p, key) {
				m.Memory().WriteUint32Le(uint32(stack[2]), 0)
				m.Memory().WriteUint32Le(uint32(stack[3]), 0)
				return
			}
			val, ok := r.services.Config[key]
			if !ok || val == "" {
				m.Memory().WriteUint32Le(uint32(stack[2]), 0)
				m.Memory().WriteUint32Le(uint32(stack[3]), 0)
				return
			}
			ptrLen, werr := writeToMemory(ctx, m, []byte(val))
			if werr != nil {
				m.Memory().WriteUint32Le(uint32(stack[2]), 0)
				m.Memory().WriteUint32Le(uint32(stack[3]), 0)
				return
			}
			m.Memory().WriteUint32Le(uint32(stack[2]), uint32(ptrLen[0]))
			m.Memory().WriteUint32Le(uint32(stack[3]), uint32(ptrLen[1]))
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64},
			nil).
		Export("config_get")
}

// mayReadConfigKey reports whether p's manifest asks for key and, for the
// platform encryption key, whether the operator also lets p have it.
func (r *Runtime) mayReadConfigKey(p plugindom.Plugin, key string) bool {
	if !isAllowedConfigKey(key, p.Manifest.Backend) {
		return false
	}
	if key != plugindom.ConfigKeyEncryption ||
		slices.Contains(p.GrantedConfigKeys, key) ||
		slices.Contains(r.services.EncryptionKeyPlugins, p.Name) {
		return true
	}
	r.log.Warn("paca.config_get: ENCRYPTION_KEY refused; an administrator has not approved it for this plugin", "plugin", p.Name)
	return false
}

func isAllowedConfigKey(key string, backend *plugindom.BackendManifest) bool {
	if backend == nil || len(backend.AllowedConfigKeys) == 0 {
		return false
	}
	for _, allowed := range backend.AllowedConfigKeys {
		if allowed == key {
			return true
		}
	}
	return false
}

// -------------------------------------------------------------------------
// Outbound fetch host function (PLUG-BE-08)
// -------------------------------------------------------------------------

// registerFetchFunction registers the paca.fetch host function that allows
// plugins to make outbound HTTP requests to domains listed in their manifest.
func (r *Runtime) registerFetchFunction(b wazero.HostModuleBuilder, p plugindom.Plugin) {
	// One store serves every instance of the plugin, so it holds as many
	// parked bodies per instance as a single instance would.
	chunks := newFetchChunkStore(maxFetchChunkHandles * instanceCount(p, r.limits))
	// paca.fetch(reqPtr, reqLen, resPtrPtr, resLenPtr)
	//   reqPtr/reqLen   – JSON-encoded fetchHostRequest in WASM memory
	//   resPtrPtr       – pointer to uint32 that receives response JSON ptr
	//   resLenPtr       – pointer to uint32 that receives response JSON len
	//
	// Response JSON: {"status":200,"body":"..."} on success, or
	//                {"status":0,"error":"<msg>"}   on transport error.
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			writeBack := func(ptrLen []uint64) {
				m.Memory().WriteUint32Le(uint32(stack[2]), uint32(ptrLen[0]))
				m.Memory().WriteUint32Le(uint32(stack[3]), uint32(ptrLen[1]))
			}
			writeErr := func(msg string) {
				type errResp struct {
					Status int    `json:"status"`
					Error  string `json:"error"`
				}
				writeBack(writeJSONResult(ctx, m, errResp{Status: 0, Error: msg}))
			}

			reqBytes, err := readFromMemory(m, stack[0], stack[1])
			if err != nil {
				writeErr("fetch: read request: " + err.Error())
				return
			}

			var req struct {
				Method  string            `json:"method"`
				URL     string            `json:"url"`
				Headers map[string]string `json:"headers"`
				Body    string            `json:"body"`
				// Chunked opts in to receiving a body_handle instead of a
				// response_too_large error when the response does not fit.
				Chunked bool `json:"chunked"`
				// BodyHandle/Offset/Limit read a parked body (see
				// fetch_chunks.go); URL and Method are unused then.
				BodyHandle string `json:"body_handle"`
				Offset     int    `json:"offset"`
				Limit      int    `json:"limit"`
			}
			if err := json.Unmarshal(reqBytes, &req); err != nil {
				writeErr("fetch: decode request: " + err.Error())
				return
			}

			if req.BodyHandle != "" {
				chunk, total, done, cerr := chunks.read(req.BodyHandle, req.Offset, req.Limit)
				if cerr != nil {
					writeErr(cerr.Error())
					return
				}
				type chunkResp struct {
					Chunk []byte `json:"chunk"` // base64 on the wire
					Size  int    `json:"body_size"`
					Done  bool   `json:"done"`
				}
				ptrLen, size, werr := writeJSONResultChecked(ctx, m, chunkResp{Chunk: chunk, Size: total, Done: done})
				if werr != nil {
					// The chunk did not fit; the handle is still parked, so the
					// guest can retry with a smaller limit.
					type tooLargeResp struct {
						Status int    `json:"status"`
						Error  string `json:"error"`
						Code   string `json:"code"`
					}
					writeBack(writeJSONResult(ctx, m, tooLargeResp{
						Error: responseTooLargeMessage("fetch", size, remedySmallerChunk),
						Code:  errCodeResponseTooLarge,
					}))
					return
				}
				if done {
					chunks.release(req.BodyHandle)
				}
				writeBack(ptrLen)
				return
			}

			// Validate the target domain against the plugin's allowlist.
			if !isAllowedFetchDomain(ctx, req.URL, outboundDomains(p), r.services.FetchPrivateHosts) {
				writeErr("fetch: domain not permitted by plugin manifest")
				return
			}

			// Execute the request via the shared HTTP client.
			httpClient := r.services.HTTPClient
			if httpClient == nil {
				httpClient = &http.Client{Timeout: 30 * time.Second}
			}
			httpClient = withFetchRedirectGuard(httpClient, outboundDomains(p), r.services.FetchPrivateHosts)

			var bodyReader io.Reader
			if req.Body != "" {
				bodyReader = strings.NewReader(req.Body)
			}

			method, ok := normalizeFetchMethod(req.Method)
			if !ok {
				writeErr("fetch: unsupported method")
				return
			}

			// The dialer is shared by all plugins; this tells it which private
			// hosts this plugin's manifest names, so "*" never unlocks them.
			dialCtx := netguard.WithAllowedPrivateHosts(ctx, manifestPrivateHosts(p.Manifest.Backend.AllowedOutboundDomains))
			httpReq, err := http.NewRequestWithContext(dialCtx, method, req.URL, bodyReader)
			if err != nil {
				writeErr("fetch: build request: " + err.Error())
				return
			}
			for k, v := range req.Headers {
				if !isAllowedFetchHeader(k) {
					continue
				}
				httpReq.Header.Set(k, v)
			}

			resp, err := httpClient.Do(httpReq)
			if err != nil {
				var refused *redirectRefusedError
				if errors.As(err, &refused) {
					err = refused
				}
				writeErr("fetch: " + err.Error())
				return
			}
			defer func() {
				_ = resp.Body.Close()
			}()

			// Read one extra byte so we can detect and reject oversized payloads.
			respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchResponseBodySize+1))
			if err != nil {
				writeErr("fetch: read response body: " + err.Error())
				return
			}
			if len(respBody) > maxFetchResponseBodySize {
				writeErr(fmt.Sprintf("fetch: response body exceeds limit of %d bytes", maxFetchResponseBodySize))
				return
			}

			type successResp struct {
				Status  int               `json:"status"`
				Body    string            `json:"body"`
				Headers map[string]string `json:"headers"`
			}
			// Flatten response headers to first-value map.
			hdrs := make(map[string]string, len(resp.Header))
			for k, vv := range resp.Header {
				if len(vv) > 0 {
					hdrs[k] = vv[0]
				}
			}
			ptrLen, size, werr := writeJSONResultChecked(ctx, m, successResp{
				Status:  resp.StatusCode,
				Body:    string(respBody),
				Headers: hdrs,
			})
			if werr != nil && req.Chunked {
				// Park the body host-side and hand back a handle; the guest
				// pulls it in arena-sized pieces.
				type chunkedResp struct {
					Status     int               `json:"status"`
					Headers    map[string]string `json:"headers"`
					BodyHandle string            `json:"body_handle"`
					BodySize   int               `json:"body_size"`
				}
				handle, parked := chunks.put(respBody)
				if !parked {
					// The plugin's parked bodies already use the whole byte
					// budget; refuse rather than drop one a call is reading.
					writeErr("fetch: too many chunked bodies are being read for this plugin; retry shortly")
					return
				}
				meta, _, merr := writeJSONResultChecked(ctx, m, chunkedResp{
					Status: resp.StatusCode, Headers: hdrs, BodyHandle: handle, BodySize: len(respBody),
				})
				if merr == nil {
					writeBack(meta)
					return
				}
				chunks.release(handle) // even the metadata did not fit
			}
			if werr != nil {
				// The envelope (JSON-escaped body + headers) did not fit in the
				// plugin's arena. Deliver a small error envelope so the guest
				// sees why, rather than an empty response.
				type tooLargeResp struct {
					Status int    `json:"status"`
					Error  string `json:"error"`
					Code   string `json:"code"`
				}
				// An SDK that opted in already has the escape hatch, so only the
				// one that did not is pointed at it.
				remedy := remedyChunked
				if req.Chunked {
					remedy = remedyHeaders
				}
				writeBack(writeJSONResult(ctx, m, tooLargeResp{
					Error: responseTooLargeMessage("fetch", size, remedy),
					Code:  errCodeResponseTooLarge,
				}))
				return
			}
			writeBack(ptrLen)
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64},
			nil).
		Export("fetch")
}

// isAllowedFetchDomain reports whether rawURL's host is in the allowlist.
// An empty allowlist means no outbound requests are permitted. A literal "*"
// entry allows any HTTPS host (used by plugins like webhook integrations that
// must call user-supplied URLs); the scheme, hostname, and private/internal IP
// checks below still apply in that case.
//
// A host in privateHosts may also resolve to a private network address, but
// only if the manifest names it: "*" accepts arbitrary, often user-supplied
// URLs, so it must not open a door to the operator's internal hosts.
func isAllowedFetchDomain(ctx context.Context, rawURL string, allowed []string, privateHosts *netguard.PrivateHosts) bool {
	if len(allowed) == 0 {
		return false
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}

	if !strings.EqualFold(parsed.Scheme, "https") {
		return false
	}

	// Compare and resolve the name the transport will dial, not the raw one.
	host, err := netguard.CanonicalHost(parsed.Hostname()) // Hostname strips the port
	if err != nil || host == "" {
		return false
	}

	namedInManifest := manifestNamesHost(allowed, host)
	if !namedInManifest && !manifestAllowsAnyHost(allowed) {
		return false
	}
	if !namedInManifest {
		// A listed host is refused whatever it resolves to now: a later dial
		// could see a private address (rebinding), and a pooled connection
		// opened for a plugin that names the host is reused without dialing.
		if privateHosts.Contains(host) {
			return false
		}
		privateHosts = nil
	}

	ips, err := fetchLookupIPAddr(ctx, host)
	if err != nil {
		return false
	}

	for _, ipAddr := range ips {
		if privateHosts.Blocks(host, ipAddr.IP) {
			return false
		}
	}

	return true
}

// fetchLookupIPAddr is a seam for tests, which need hostnames that resolve to
// private addresses.
var fetchLookupIPAddr = net.DefaultResolver.LookupIPAddr

// outboundDomains is the fetch allowlist p may use: its manifest's, without
// "*" unless an administrator approved calling any host.
func outboundDomains(p plugindom.Plugin) []string {
	if p.Manifest.Backend == nil {
		return nil
	}
	allowed := p.Manifest.Backend.AllowedOutboundDomains
	if slices.Contains(p.GrantedConfigKeys, plugindom.CapabilityAnyHost) {
		return allowed
	}
	return slices.DeleteFunc(slices.Clone(allowed), func(a string) bool { return strings.TrimSpace(a) == "*" })
}

// manifestNamesHost reports whether allowed names host. host must already be
// canonical (netguard.CanonicalHost); manifest entries are canonicalized here,
// and an entry with no canonical form names nothing.
func manifestNamesHost(allowed []string, host string) bool {
	for _, a := range allowed {
		entry, err := netguard.CanonicalHost(strings.TrimSpace(a))
		if err == nil && entry == host {
			return true
		}
	}
	return false
}

// manifestPrivateHosts returns the hosts the manifest names, canonicalized, as
// the set the dialer checks per request. "*" and IP literals name no host.
func manifestPrivateHosts(allowed []string) *netguard.PrivateHosts {
	names := make([]string, 0, len(allowed))
	for _, a := range allowed {
		if name, err := netguard.CanonicalHost(strings.TrimSpace(a)); err == nil {
			names = append(names, name)
		}
	}
	hosts, _ := netguard.NewPrivateHosts(names)
	return hosts
}

func manifestAllowsAnyHost(allowed []string) bool {
	for _, a := range allowed {
		if strings.TrimSpace(a) == "*" {
			return true
		}
	}
	return false
}

func normalizeFetchMethod(raw string) (string, bool) {
	method := strings.ToUpper(strings.TrimSpace(raw))
	if method == "" {
		method = http.MethodGet
	}
	_, ok := allowedFetchMethods[method]
	return method, ok
}

func isAllowedFetchHeader(name string) bool {
	normalized := strings.ToLower(strings.TrimSpace(name))
	if normalized == "" {
		return false
	}
	_, blocked := disallowedFetchHeaders[normalized]
	return !blocked
}

// -------------------------------------------------------------------------
// Memory helpers
// -------------------------------------------------------------------------

// writeToMemory allocates space in the WASM module's linear memory and writes
// data into it.  Returns [ptr, len] as uint64 values. The pair is always two
// long, and {0, 0} on error, so a host function can report it to the guest
// without checking the error first.
func writeToMemory(ctx context.Context, m api.Module, data []byte) ([]uint64, error) {
	if len(data) == 0 {
		return []uint64{0, 0}, nil
	}
	// Exported as paca_malloc, not malloc: TinyGo-built plugins already
	// export "malloc"/"free" from their own bundled wasi-libc allocator, so
	// plugin-sdk-go's exports use a name that can't collide with those.
	malloc := m.ExportedFunction("paca_malloc")
	if malloc == nil {
		// Fall back to the pre-rename export so plugins built against the
		// previous SDK keep working until they're rebuilt.
		malloc = m.ExportedFunction("malloc")
	}
	if malloc == nil {
		return []uint64{0, 0}, fmt.Errorf("plugin: paca_malloc or malloc not exported")
	}
	results, err := malloc.Call(ctx, uint64(len(data)))
	if err != nil || len(results) == 0 {
		return []uint64{0, 0}, fmt.Errorf("plugin: malloc failed: %w", err)
	}
	ptr := results[0]
	if ptr == 0 {
		return []uint64{0, 0}, fmt.Errorf("plugin: malloc returned 0 (buffer exhausted)")
	}
	if !m.Memory().Write(uint32(ptr), data) {
		return []uint64{0, 0}, fmt.Errorf("plugin: memory write out of bounds")
	}
	return []uint64{ptr, uint64(len(data))}, nil
}

// readFromMemory reads len bytes from the module's linear memory at ptr.
//
// ptr and length come from the guest as 64-bit values while WASM memory is
// 32-bit. A value that does not fit is refused before it is narrowed: checking
// uint32(length) and then allocating length let a guest crash the process.
func readFromMemory(m api.Module, ptr, length uint64) ([]byte, error) {
	if length == 0 {
		return nil, nil
	}
	if ptr > math.MaxUint32 || length > math.MaxUint32 {
		return nil, fmt.Errorf("plugin: memory read out of bounds (ptr=%d, len=%d)", ptr, length)
	}
	data, ok := m.Memory().Read(uint32(ptr), uint32(length))
	if !ok {
		return nil, fmt.Errorf("plugin: memory read out of bounds (ptr=%d, len=%d)", ptr, length)
	}
	out := make([]byte, len(data))
	copy(out, data)
	return out, nil
}

// readString reads a UTF-8 string from WASM linear memory.
func readString(m api.Module, ptr, length uint64) (string, error) {
	b, err := readFromMemory(m, ptr, length)
	return string(b), err
}

// errCodeResponseTooLarge is the machine-readable "code" a host function sets
// when its result could not be delivered because it does not fit in the
// plugin's fixed host-allocation arena. plugin-sdk-go maps it to
// ErrResponseTooLarge instead of reporting an empty response (which reads
// like a network failure).
const errCodeResponseTooLarge = "response_too_large"

// Remedies appended to a response-too-large message: what the caller can do
// differently depends on the operation, so each call site names its own.
const (
	// remedyLessData fits calls whose result the plugin can shrink by asking
	// for less (a smaller page, a narrower query).
	remedyLessData = "request less data (e.g. a smaller page size)"
	// remedyChunked fits paca.fetch, where the plugin cannot shrink a
	// third-party response but can read it in pieces.
	remedyChunked = `repeat the request with "chunked": true to read the body in pieces`
	// remedySmallerChunk fits a body_handle read that asked for too much.
	remedySmallerChunk = "read it again with a smaller limit"
	// remedyHeaders fits a chunked fetch whose status and headers alone do not
	// fit, which no chunk size can fix.
	remedyHeaders = "the response headers alone are too large to deliver"
)

// responseTooLargeMessage is the actionable text for a result of size bytes
// that the plugin's allocator refused. The arena size is the plugin's own
// business, so the message names the payload rather than a limit; remedy says
// what the caller can do about it (one of the remedy constants above).
func responseTooLargeMessage(op string, size int, remedy string) string {
	return fmt.Sprintf("%s: response of %d bytes does not fit in the plugin's host response buffer; %s", op, size, remedy)
}

// writeJSONResultChecked marshals v to JSON and writes it into WASM memory.
// Unlike writeJSONResult it reports an allocation failure, along with the
// payload size, so a caller that has an error channel can tell the guest why
// nothing was delivered.
func writeJSONResultChecked(ctx context.Context, m api.Module, v any) (ptrLen []uint64, size int, err error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, 0, err
	}
	ptrLen, err = writeToMemory(ctx, m, data)
	if err != nil {
		return nil, len(data), err
	}
	return ptrLen, len(data), nil
}

// writeJSONResult marshals v to JSON and writes it into WASM memory, returning
// the [ptr, len] pair expected by host function return conventions. An
// allocation failure yields {0,0}; callers that can report an error to the
// guest should use writeJSONResultChecked instead.
func writeJSONResult(ctx context.Context, m api.Module, v any) []uint64 {
	ptrLen, _, err := writeJSONResultChecked(ctx, m, v)
	if err != nil {
		return []uint64{0, 0}
	}
	return ptrLen
}

// writeErrorResult writes an error JSON object into WASM memory.
func writeErrorResult(ctx context.Context, m api.Module, err error) []uint64 {
	data, _ := json.Marshal(map[string]string{"error": err.Error()})
	ptrLen, _ := writeToMemory(ctx, m, data)
	return ptrLen
}

// -------------------------------------------------------------------------
// Helpers
// -------------------------------------------------------------------------

// storageSet upserts one plugin_kv row, reporting false when the key, the value
// or the plugin's storage quota refuses it. The quota counts what the plugin's
// other rows hold, so it is checked in the same statement as the write.
func (r *Runtime) storageSet(ctx context.Context, schema, key, value string) (bool, error) {
	if len(key) > maxPluginKeyBytes || len(value) > maxPluginValueBytes {
		return false, nil
	}
	quota := r.limits.MaxStorageBytes
	if quota <= 0 {
		quota = math.MaxInt64
	}
	res, err := r.services.DB.ExecContext(ctx,
		`INSERT INTO `+schema+`.plugin_kv (key, value)
		 SELECT $1::text, $2::text
		 WHERE (SELECT COALESCE(SUM(octet_length(key) + octet_length(value) + $3::bigint), 0)
		        FROM `+schema+`.plugin_kv WHERE key <> $1::text) <= $4::bigint
		 ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		key, value, storageRowOverhead, quota-int64(len(key)+len(value)+storageRowOverhead))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// schemaName converts a reverse-DNS plugin name to a valid PostgreSQL schema
// name by replacing dots with underscores and prepending "plugin_data_".
// e.g. "com.paca.checklist" → "plugin_data_com_paca_checklist"
func schemaName(pluginName string) string {
	safe := strings.NewReplacer(".", "_", "-", "_").Replace(pluginName)
	return "plugin_data_" + safe
}
