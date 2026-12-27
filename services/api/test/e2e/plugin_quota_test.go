package e2e_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	"github.com/Paca-AI/api/internal/platform/cache"
	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

// GHSA-q6g7-6rw4-r4ff LOW-04: what a plugin keeps in the shared cache, its
// key-value storage and the log is bounded. These tests run a real WASM plugin
// (testdata/quotaplugin of the runtime package) against real Valkey and
// Postgres.

const (
	quotaProbeName   = "com.paca.quota-probe"
	quotaProbeSchema = "plugin_data_com_paca_quota_probe"
)

// syncBuffer is a log sink the runtime may write to while the test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type quotaProbe struct {
	p    *pluginRuntimeE2EEnv
	logs *syncBuffer
	// ns is this test's own cache namespace.
	ns string
}

type quotaReply struct {
	OK  int `json:"ok"`
	Len int `json:"len"`
}

func newQuotaProbe(t *testing.T, limits pluginrt.ResourceLimits) *quotaProbe {
	t.Helper()
	probe := &quotaProbe{logs: &syncBuffer{}, ns: "quota-e2e:" + uuid.NewString() + ":"}

	wasm := filepath.Join(t.TempDir(), "quota.wasm")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-buildmode=c-shared", "-o", wasm,
		"../../internal/platform/plugin/testdata/quotaplugin")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build quotaplugin fixture: %v: %s", err, output)
	}

	// Not what is under test; a busy CI host can take seconds over a 1 MiB write.
	limits.MaxCallDuration = time.Minute
	p := newPluginRuntimeE2EEnv(t, limits)
	probe.p = p
	if p.s3Mode {
		t.Skip("the fixture is staged for the local plugin store only")
	}
	// A runtime of our own, so this test can read its log.
	log := slog.New(slog.NewTextHandler(probe.logs, nil))
	p.runtime = pluginrt.NewRuntime(p.store, pluginrt.HostServices{
		DB: p.env.db.DB, Log: log, Cache: cache.NewStore(p.env.redisClient, probe.ns),
	}, limits, log)

	code, err := os.ReadFile(wasm)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	dir := filepath.Join(p.wasmDir, quotaProbeName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backend.wasm"), code, 0o600); err != nil {
		t.Fatalf("write wasm: %v", err)
	}
	for _, q := range []string{
		`CREATE SCHEMA ` + quotaProbeSchema,
		`CREATE TABLE ` + quotaProbeSchema + `.plugin_kv (key TEXT PRIMARY KEY, value TEXT NOT NULL DEFAULT '')`,
	} {
		if _, err := p.env.db.ExecContext(p.env.ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := p.runtime.Load(p.env.ctx, plugindom.Plugin{
		ID: uuid.New(), Name: quotaProbeName, Enabled: true,
		Manifest: plugindom.PluginManifest{Backend: &plugindom.BackendManifest{}},
	}); err != nil {
		t.Fatalf("load quotaplugin: %v", err)
	}
	t.Cleanup(func() { p.runtime.Unload(context.Background(), quotaProbeName) })
	return probe
}

func (q *quotaProbe) call(t *testing.T, in map[string]any) quotaReply {
	t.Helper()
	body := mustJSON(t, in)
	raw, err := q.p.runtime.HandleRequest(q.p.env.ctx, quotaProbeName, mustJSON(t, map[string]any{
		"method": http.MethodPost, "path": "quota", "body": body,
	}))
	if err != nil {
		t.Fatalf("handle request: %v", err)
	}
	var resp struct {
		Body []byte `json:"body"`
	}
	var reply quotaReply
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode response: %v: %s", err, raw)
	}
	if err := json.Unmarshal(resp.Body, &reply); err != nil {
		t.Fatalf("decode reply: %v: %s", err, resp.Body)
	}
	return reply
}

func (q *quotaProbe) set(t *testing.T, fn, key string, size, ttl int) bool {
	t.Helper()
	return q.call(t, map[string]any{"fn": fn, "key": key, "size": size, "ttl": ttl}).OK == 1
}

func (q *quotaProbe) length(t *testing.T, fn, key string) int {
	t.Helper()
	return q.call(t, map[string]any{"fn": fn, "key": key}).Len
}

func TestE2EPluginQuota_DefaultsBoundOneWrite(t *testing.T) {
	t.Parallel()
	q := newQuotaProbe(t, pluginrt.DefaultResourceLimits())

	for _, fn := range []string{"cache_set", "storage_set"} {
		if !q.set(t, fn, "ok", 1024*1024, 0) {
			t.Errorf("%s: a 1 MiB value must be stored", fn)
		}
		if q.set(t, fn, "ok", 1024*1024+1, 0) {
			t.Errorf("%s: a value over 1 MiB was stored", fn)
		}
		if q.set(t, fn, strings.Repeat("k", 1025), 1, 0) {
			t.Errorf("%s: a key over 1 KiB was stored", fn)
		}
	}
	// The refused cache write also dropped the older value; storage keeps it.
	if n := q.length(t, "cache_get", "ok"); n != 0 {
		t.Errorf("cache_get after a refused write: %d bytes, want a miss", n)
	}
	if n := q.length(t, "storage_get", "ok"); n != 1024*1024 {
		t.Errorf("storage_get after a refused write: %d bytes, want the older value", n)
	}

	// "No expiry" is capped.
	if !q.set(t, "cache_set", "forever", 1, 0) {
		t.Fatal("cache_set with ttl 0 refused")
	}
	keys, err := q.p.env.redisClient.Keys(q.p.env.ctx, q.ns+"plugin:*forever").Result()
	if err != nil || len(keys) != 1 {
		t.Fatalf("cache keys: %v %v", keys, err)
	}
	ttl, err := q.p.env.redisClient.TTL(q.p.env.ctx, keys[0]).Result()
	if err != nil || ttl <= 0 || ttl > 30*24*time.Hour {
		t.Errorf("ttl of an entry stored without expiry: %v (%v), want at most 30 days", ttl, err)
	}
}

func TestE2EPluginQuota_PerPluginTotals(t *testing.T) {
	t.Parallel()
	limits := pluginrt.DefaultResourceLimits()
	limits.MaxCacheKeys = 3
	limits.MaxCacheBytes = 10_000
	limits.MaxStorageBytes = 10_000
	q := newQuotaProbe(t, limits)

	// Cache: by number of entries.
	for _, key := range []string{"a", "b", "c"} {
		if !q.set(t, "cache_set", key, 10, 60) {
			t.Fatalf("cache_set %s refused within quota", key)
		}
	}
	if q.set(t, "cache_set", "d", 10, 60) {
		t.Error("cache_set took a fourth entry over a quota of 3")
	}
	if !q.set(t, "cache_set", "a", 20, 60) {
		t.Error("cache_set must still replace an entry at the key quota")
	}
	// Cache: by bytes. Replacing an entry frees what it held.
	if q.set(t, "cache_set", "a", 10_000, 60) {
		t.Error("cache_set went past the byte quota")
	}
	if !q.set(t, "cache_set", "d", 9_000, 60) {
		t.Error("cache_set refused although the refused entry freed its slot")
	}

	// Storage.
	if !q.set(t, "storage_set", "a", 6_000, 0) {
		t.Fatal("storage_set refused within quota")
	}
	if q.set(t, "storage_set", "b", 6_000, 0) {
		t.Error("storage_set went past the storage quota")
	}
	if !q.set(t, "storage_set", "a", 8_000, 0) {
		t.Error("storage_set must count a replaced value only once")
	}
	if n := q.length(t, "storage_get", "b"); n != 0 {
		t.Errorf("refused storage_set left %d bytes behind", n)
	}
}

func TestE2EPluginQuota_Logs(t *testing.T) {
	t.Parallel()
	limits := pluginrt.DefaultResourceLimits()
	limits.LogLinesPerSecond = 1 // a burst of 10
	q := newQuotaProbe(t, limits)

	q.call(t, map[string]any{"fn": "log", "size": 100_000, "count": 200})

	out := q.logs.String()
	if n := strings.Count(out, "(truncated)"); n < 1 || n > 15 {
		t.Errorf("%d plugin log lines written for 200 calls, want about 10", n)
	}
	if len(out) > 15*9*1024 {
		t.Errorf("log grew to %d bytes: long lines are not cut", len(out))
	}
}
