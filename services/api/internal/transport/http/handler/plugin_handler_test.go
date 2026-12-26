package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
	jwttoken "github.com/Paca-AI/api/internal/platform/token"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// ---------------------------------------------------------------------------
// Minimal fake
// ---------------------------------------------------------------------------

type mockPluginSvc struct {
	install                func(ctx context.Context, in plugindom.InstallInput) (*plugindom.Plugin, error)
	update                 func(ctx context.Context, id uuid.UUID, in plugindom.UpdateInput) (*plugindom.Plugin, error)
	updateExtensionSetting func(ctx context.Context, in plugindom.UpdateExtensionSettingInput) (*plugindom.PluginExtensionSetting, error)
	listPlugins            func(ctx context.Context) ([]*plugindom.Plugin, error)
	checkHostCompatibility func(manifest plugindom.PluginManifest) error
}

func (m *mockPluginSvc) ListPlugins(ctx context.Context) ([]*plugindom.Plugin, error) {
	if m.listPlugins != nil {
		return m.listPlugins(ctx)
	}
	return nil, nil
}
func (m *mockPluginSvc) InstallPlugin(ctx context.Context, in plugindom.InstallInput) (*plugindom.Plugin, error) {
	if m.install != nil {
		return m.install(ctx, in)
	}
	return nil, errors.New("mock: install not configured")
}
func (m *mockPluginSvc) UpdatePlugin(ctx context.Context, id uuid.UUID, in plugindom.UpdateInput) (*plugindom.Plugin, error) {
	if m.update != nil {
		return m.update(ctx, id, in)
	}
	return nil, errors.New("not found")
}
func (m *mockPluginSvc) DeletePlugin(_ context.Context, _ uuid.UUID) error { return nil }
func (m *mockPluginSvc) CheckHostCompatibility(manifest plugindom.PluginManifest) error {
	if m.checkHostCompatibility != nil {
		return m.checkHostCompatibility(manifest)
	}
	return nil
}
func (m *mockPluginSvc) UpdateExtensionSetting(ctx context.Context, in plugindom.UpdateExtensionSettingInput) (*plugindom.PluginExtensionSetting, error) {
	if m.updateExtensionSetting != nil {
		return m.updateExtensionSetting(ctx, in)
	}
	return nil, errors.New("mock: updateExtensionSetting not configured")
}
func (m *mockPluginSvc) ListExtensionSettings(_ context.Context, _ uuid.UUID) ([]*plugindom.PluginExtensionSetting, error) {
	return nil, nil
}
func (m *mockPluginSvc) ListExtensionSettingsForPlugins(_ context.Context, _ []uuid.UUID) (map[uuid.UUID][]*plugindom.PluginExtensionSetting, error) {
	return nil, nil
}

var _ plugindom.Service = (*mockPluginSvc)(nil)

// ---------------------------------------------------------------------------
// Router helper
// ---------------------------------------------------------------------------

func newPluginValidationRouter(svc plugindom.Service) chi.Router {
	h := handler.NewPluginHandler(svc, nil, nil)
	r := chi.NewRouter()
	r.Post("/admin/plugins", h.InstallPlugin)
	r.Patch("/admin/plugin-extension-settings", h.UpdateExtensionSetting)
	return r
}

func doPluginRequest(t *testing.T, r chi.Router, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf *bytes.Buffer
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewBuffer(b)
	} else {
		buf = bytes.NewBuffer(nil)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, path, buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestInstallPlugin_MissingName_Returns400(t *testing.T) {
	r := newPluginValidationRouter(&mockPluginSvc{})

	w := doPluginRequest(t, r, http.MethodPost, "/admin/plugins",
		map[string]any{"version": "1.0.0"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing plugin name, got %d: %s", w.Code, w.Body.String())
	}
}

func TestInstallPlugin_MissingVersion_Returns400(t *testing.T) {
	r := newPluginValidationRouter(&mockPluginSvc{})

	w := doPluginRequest(t, r, http.MethodPost, "/admin/plugins",
		map[string]any{"name": "my-plugin", "version": ""})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing version, got %d: %s", w.Code, w.Body.String())
	}
}

func TestUpdateExtensionSetting_MissingPluginID_Returns400(t *testing.T) {
	r := newPluginValidationRouter(&mockPluginSvc{})

	// plugin_id absent → decodes to uuid.Nil → handler returns 400
	w := doPluginRequest(t, r, http.MethodPatch, "/admin/plugin-extension-settings",
		map[string]any{"extension_point": "sidebar.item"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing plugin_id, got %d: %s", w.Code, w.Body.String())
	}
}

func TestUpdateExtensionSetting_MissingExtensionPoint_Returns400(t *testing.T) {
	r := newPluginValidationRouter(&mockPluginSvc{})

	w := doPluginRequest(t, r, http.MethodPatch, "/admin/plugin-extension-settings",
		map[string]any{"plugin_id": uuid.New(), "extension_point": ""})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing extension_point, got %d: %s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// ProxyRequest body-size limit
// ---------------------------------------------------------------------------

// newPluginProxyRouter mounts ProxyRequest the same way router.go does, on a
// real *pluginrt.Runtime so its configured MaxRequestBodyBytes is enforced.
// The runtime is never asked to Load a plugin: a request that is rejected
// for being oversized must never reach Runtime.HandleRequest, so no WASM
// module is needed to exercise that path.
func newPluginProxyRouter(svc plugindom.Service, rt *pluginrt.Runtime) chi.Router {
	h := handler.NewPluginHandler(svc, rt, nil)
	r := chi.NewRouter()
	r.Handle("/plugins/{pluginId}/*", http.HandlerFunc(h.ProxyRequest))
	return r
}

func TestProxyRequest_OversizedBody_Returns413(t *testing.T) {
	svc := &mockPluginSvc{
		listPlugins: func(_ context.Context) ([]*plugindom.Plugin, error) {
			return []*plugindom.Plugin{{
				Name:    "test.plugin",
				Enabled: true,
				Manifest: plugindom.PluginManifest{
					Backend: &plugindom.BackendManifest{
						Routes: []plugindom.PluginRoute{
							// Explicit empty Middlewares: skip host auth so the
							// test can focus solely on the body-size check.
							{Method: http.MethodPost, Path: "/echo", Middlewares: []plugindom.PluginRouteMiddleware{}},
						},
					},
				},
			}}, nil
		},
	}
	rt := pluginrt.NewRuntime(nil, pluginrt.HostServices{}, pluginrt.ResourceLimits{
		MaxCallDuration: time.Second,
		// Comfortably above the ~130-byte envelope overhead this request
		// carries (empty headers/query/ids), so this pins the body itself
		// tripping the cap rather than the envelope alone exhausting it.
		MaxRequestBodyBytes: 512,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := newPluginProxyRouter(svc, rt)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/plugins/test.plugin/echo", bytes.NewReader(make([]byte, 1024)))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d: %s", w.Code, w.Body.String())
	}
}

// TestProxyRequest_LargeHeaders_Returns413EvenWithTinyBody pins the fix for
// a class of bug where a fixed, guessed reservation for the JSON envelope's
// non-body fields (headers/query/path) let an oversized envelope slip past
// the HTTP-layer size check because the *body* alone looked small enough --
// only to fail downstream, or worse, not fail at all if the reservation
// happened to be generous enough for that particular request. The cap must
// account for this specific request's actual header size, not a guess, so
// a request with tiny body but huge headers is rejected here at the
// boundary -- before ever calling into the plugin runtime (none is loaded
// in this test, so any call that reached HandleRequest would fail with a
// 500 "plugin not loaded", not a 413).
func TestProxyRequest_LargeHeaders_Returns413EvenWithTinyBody(t *testing.T) {
	svc := &mockPluginSvc{
		listPlugins: func(_ context.Context) ([]*plugindom.Plugin, error) {
			return []*plugindom.Plugin{{
				Name:    "test.plugin",
				Enabled: true,
				Manifest: plugindom.PluginManifest{
					Backend: &plugindom.BackendManifest{
						Routes: []plugindom.PluginRoute{
							{Method: http.MethodPost, Path: "/echo", Middlewares: []plugindom.PluginRouteMiddleware{}},
						},
					},
				},
			}}, nil
		},
	}
	rt := pluginrt.NewRuntime(nil, pluginrt.HostServices{}, pluginrt.ResourceLimits{
		MaxCallDuration:     time.Second,
		MaxRequestBodyBytes: 1024,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := newPluginProxyRouter(svc, rt)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/plugins/test.plugin/echo", bytes.NewReader(make([]byte, 4)))
	req.Header.Set("X-Huge-Header", strings.Repeat("a", 2000))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 from oversized headers alone, got %d: %s", w.Code, w.Body.String())
	}
}

func TestProxyRequest_BodyWithinLimit_PassesSizeCheck(t *testing.T) {
	svc := &mockPluginSvc{
		listPlugins: func(_ context.Context) ([]*plugindom.Plugin, error) {
			return []*plugindom.Plugin{{
				Name:    "test.plugin",
				Enabled: true,
				Manifest: plugindom.PluginManifest{
					Backend: &plugindom.BackendManifest{
						Routes: []plugindom.PluginRoute{
							{Method: http.MethodPost, Path: "/echo", Middlewares: []plugindom.PluginRouteMiddleware{}},
						},
					},
				},
			}}, nil
		},
	}
	rt := pluginrt.NewRuntime(nil, pluginrt.HostServices{}, pluginrt.ResourceLimits{
		MaxCallDuration: time.Second,
		// Large enough that a tiny body plus this request's small envelope
		// overhead (~130 bytes for empty headers/query/ids) both fit.
		MaxRequestBodyBytes: 4096,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := newPluginProxyRouter(svc, rt)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/plugins/test.plugin/echo", bytes.NewReader(make([]byte, 4)))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	// The body itself is within the limit, so the request must fail past the
	// size check -- on plugin dispatch (no WASM module loaded), not on 413.
	if w.Code == http.StatusRequestEntityTooLarge {
		t.Fatalf("expected the size check to pass for a body within the limit, got 413: %s", w.Body.String())
	}
}

func TestProxyRequest_StripsLargeCookieBeforePluginEnvelope(t *testing.T) {
	svc := &mockPluginSvc{
		listPlugins: func(_ context.Context) ([]*plugindom.Plugin, error) {
			return []*plugindom.Plugin{{
				Name:    "test.plugin",
				Enabled: true,
				Manifest: plugindom.PluginManifest{
					Backend: &plugindom.BackendManifest{
						Routes: []plugindom.PluginRoute{
							{Method: http.MethodPost, Path: "/echo", Middlewares: []plugindom.PluginRouteMiddleware{}},
						},
					},
				},
			}}, nil
		},
	}
	rt := pluginrt.NewRuntime(nil, pluginrt.HostServices{}, pluginrt.ResourceLimits{
		MaxCallDuration:     time.Second,
		MaxRequestBodyBytes: 1024,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := newPluginProxyRouter(svc, rt)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/plugins/test.plugin/echo", bytes.NewReader(make([]byte, 4)))
	req.Header.Set("Cookie", "access_token="+strings.Repeat("x", 2000))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	// Because Cookie is stripped before serializing the plugin envelope, a
	// 2 KB Cookie header must not bloat the envelope or trip the 1024-byte cap.
	if w.Code == http.StatusRequestEntityTooLarge {
		t.Fatalf("expected stripped Cookie header not to reach plugin envelope, got 413: %s", w.Body.String())
	}
}

func TestProxyRequest_StripsPacaSessionJWTOnPublicRoute(t *testing.T) {
	svc := &mockPluginSvc{
		listPlugins: func(_ context.Context) ([]*plugindom.Plugin, error) {
			return []*plugindom.Plugin{{
				Name:    "test.plugin",
				Enabled: true,
				Manifest: plugindom.PluginManifest{
					Backend: &plugindom.BackendManifest{
						Routes: []plugindom.PluginRoute{
							{Method: http.MethodPost, Path: "/webhook", Middlewares: []plugindom.PluginRouteMiddleware{}},
						},
					},
				},
			}}, nil
		},
	}
	tm := jwttoken.New("paca-session-secret", time.Hour, 24*time.Hour)
	otherTM := jwttoken.New("third-party-secret", time.Hour, 24*time.Hour)

	pacaJWT, err := tm.IssueAccess(uuid.NewString(), strings.Repeat("a", 600), "USER", "fam-1", false)
	if err != nil {
		t.Fatalf("IssueAccess: %v", err)
	}
	thirdPartyJWT, err := otherTM.IssueAccess(uuid.NewString(), strings.Repeat("b", 600), "USER", "fam-2", false)
	if err != nil {
		t.Fatalf("other IssueAccess: %v", err)
	}

	rt := pluginrt.NewRuntime(nil, pluginrt.HostServices{}, pluginrt.ResourceLimits{
		MaxCallDuration:     time.Second,
		MaxRequestBodyBytes: 512,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h := handler.NewPluginHandler(svc, rt, nil).WithRouteAuth(tm, nil, nil)
	r := chi.NewRouter()
	r.Handle("/plugins/{pluginId}/*", http.HandlerFunc(h.ProxyRequest))

	// A Paca session JWT exceeding MaxRequestBodyBytes must be stripped before
	// envelope serialization on a public route, so it does not trip the 512-byte cap.
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/plugins/test.plugin/webhook", bytes.NewReader(make([]byte, 4)))
	req.Header.Set("Authorization", "Bearer "+pacaJWT)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code == http.StatusRequestEntityTooLarge {
		t.Fatalf("expected Paca session JWT stripped before plugin envelope on public route, got 413: %s", w.Body.String())
	}

	// A same-sized third-party JWT is not signed by h.tokenManager, so it stays
	// in the forwarded headers and trips the 512-byte envelope cap.
	req2 := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/plugins/test.plugin/webhook", bytes.NewReader(make([]byte, 4)))
	req2.Header.Set("Authorization", "Bearer "+thirdPartyJWT)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected third-party JWT preserved in plugin envelope (tripping 413), got %d: %s", w2.Code, w2.Body.String())
	}
}

// TestInstallMarketplacePlugin_AlreadyInstalled_KeepsFiles covers #987: a
// second install request for a plugin that is already installed used to
// overwrite its files, fail on the unique plugin name, and then delete every
// file of the installed plugin in its cleanup step. It must now be refused
// before anything is downloaded or deleted.
func TestInstallMarketplacePlugin_AlreadyInstalled_KeepsFiles(t *testing.T) {
	const name = "com.paca.time-logging"
	roots := t.TempDir()
	cfg := pluginrt.StoreConfig{
		Store:       "local",
		WASMDir:     roots + "/backend",
		FrontendDir: roots + "/frontend",
		MCPDir:      roots + "/mcp",
		SkillsDir:   roots + "/skills",
	}
	entry := cfg.FrontendDir + "/" + name + "/assets/remoteEntry.js"
	if err := os.MkdirAll(cfg.FrontendDir+"/"+name+"/assets", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("export {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := pluginrt.NewStore(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}

	installCalled := false
	svc := &mockPluginSvc{
		listPlugins: func(context.Context) ([]*plugindom.Plugin, error) {
			return []*plugindom.Plugin{{ID: uuid.New(), Name: name, Version: "0.2.5"}}, nil
		},
		install: func(context.Context, plugindom.InstallInput) (*plugindom.Plugin, error) {
			installCalled = true
			return nil, plugindom.ErrNameTaken
		},
	}
	h := handler.NewPluginHandler(svc, nil, nil).WithMarketplace(
		// Never reached: the request must be refused before the catalog lookup.
		pluginrt.NewMarketplaceClient("https://marketplace.invalid/catalog.json", time.Second),
		pluginrt.NewInstaller(store, nil, nil),
		nil,
	)
	r := chi.NewRouter()
	r.Post("/admin/plugins/marketplace/install", h.InstallMarketplacePlugin)

	w := doPluginRequest(t, r, http.MethodPost, "/admin/plugins/marketplace/install", map[string]any{"name": name})

	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "PLUGIN_NAME_TAKEN") {
		t.Fatalf("want 409 PLUGIN_NAME_TAKEN, got %d: %s", w.Code, w.Body.String())
	}
	if installCalled {
		t.Error("InstallPlugin must not be called for an installed plugin")
	}
	if _, err := os.Stat(entry); err != nil {
		t.Errorf("installed plugin's frontend files were removed: %v", err)
	}
}

func (m *mockPluginSvc) PendingConfigKeys(string, plugindom.PluginManifest, []string) []string {
	return nil
}

func (m *mockPluginSvc) CheckPermissions(string, plugindom.PluginManifest, []string, []string) error {
	return nil
}
