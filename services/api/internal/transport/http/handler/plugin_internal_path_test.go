package handler_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

// A Git provider's /_git/* operations carry no manifest policy (a manifest may
// not even declare them), and an undeclared route runs with no auth. They are
// for core only (Runtime.CallInternal), so the public proxy must refuse every
// spelling of them before anything reaches the plugin, signed in or not.
func TestProxyRequest_InternalRoutesAreNotReachableFromOutside(t *testing.T) {
	svc := &mockPluginSvc{
		listPlugins: func(_ context.Context) ([]*plugindom.Plugin, error) {
			return []*plugindom.Plugin{{
				Name: "test.plugin", Enabled: true,
				Manifest: plugindom.PluginManifest{Backend: &plugindom.BackendManifest{
					// The gitignore/_github routes are declared on purpose: an
					// undeclared path now 404s before the internal-route guard.
					Routes: []plugindom.PluginRoute{
						{Method: http.MethodPost, Path: "/echo", Middlewares: []plugindom.PluginRouteMiddleware{}},
						{Method: http.MethodPost, Path: "/projects/:projectId/gitignore", Middlewares: []plugindom.PluginRouteMiddleware{}},
						{Method: http.MethodPost, Path: "/_github/hooks", Middlewares: []plugindom.PluginRouteMiddleware{}},
					},
				}},
			}}, nil
		},
	}
	rt := pluginrt.NewRuntime(nil, pluginrt.HostServices{}, pluginrt.ResourceLimits{MaxCallDuration: time.Second, MaxRequestBodyBytes: 4096},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := newPluginProxyRouter(svc, rt)

	do := func(method, target string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), method, target, strings.NewReader("{}")))
		return w
	}

	for _, target := range []string{
		"/plugins/test.plugin/_git/describe",
		"/plugins/test.plugin/_git/mint_credential",
		"/plugins/test.plugin/_git",
		"/plugins/test.plugin/_git/",
		"/plugins/test.plugin/_GIT/describe",
		"/plugins/test.plugin/%5Fgit/describe",
		"/plugins/test.plugin/%5fGIT/describe",
		"/plugins/test.plugin/%255Fgit/describe",
		"/plugins/test.plugin//_git/describe",
		"/plugins/test.plugin/x/../_git/describe",
		"/plugins/test.plugin/projects/p1/_git/describe",
	} {
		for _, method := range []string{http.MethodPost, http.MethodGet} {
			w := do(method, target)
			if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "PLUGIN_NOT_FOUND") {
				t.Errorf("%s %s: got %d %s, want 404 PLUGIN_NOT_FOUND", method, target, w.Code, w.Body.String())
			}
		}
	}

	// Ordinary routes are untouched: they get past the guard (and fail later only
	// because no WASM module is loaded in this test).
	for _, target := range []string{
		"/plugins/test.plugin/echo",
		"/plugins/test.plugin/projects/p1/gitignore", // contains "git" but is not the reserved segment
		"/plugins/test.plugin/_github/hooks",
	} {
		if w := do(http.MethodPost, target); strings.Contains(w.Body.String(), "plugin route not found") {
			t.Errorf("%s was refused by the internal-route guard: %d %s", target, w.Code, w.Body.String())
		}
	}
}

// GHSA-rpcg-5h3x-p743: a path matching no declared route is refused at the host
// before the plugin runtime is reached, including project-prefixed variants of
// a gated global route and spellings the SDK might normalise.
func TestProxyRequest_UnmatchedAndShadowingPathsAreRefusedAtHost(t *testing.T) {
	svc := &mockPluginSvc{
		listPlugins: func(_ context.Context) ([]*plugindom.Plugin, error) {
			return []*plugindom.Plugin{{
				Name: "test.plugin", Enabled: true,
				Manifest: plugindom.PluginManifest{Backend: &plugindom.BackendManifest{
					Routes: []plugindom.PluginRoute{
						{Method: http.MethodGet, Path: "/admin/config", Middlewares: []plugindom.PluginRouteMiddleware{{Name: "authn"}}},
						{Method: http.MethodGet, Path: "/projects/:projectId/*rest", Middlewares: []plugindom.PluginRouteMiddleware{}},
					},
				}},
			}}, nil
		},
	}
	rt := pluginrt.NewRuntime(nil, pluginrt.HostServices{}, pluginrt.ResourceLimits{MaxCallDuration: time.Second, MaxRequestBodyBytes: 4096},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := newPluginProxyRouter(svc, rt)

	for _, target := range []string{
		"/plugins/test.plugin/nope",                     // matches nothing
		"/plugins/test.plugin/admin/config/",            // trailing slash still canonical -> must not be refused here
		"/plugins/test.plugin/admin//config",            // empty segment
		"/plugins/test.plugin/admin%2Fconfig",           // encoded separator
		"/plugins/test.plugin/x/../admin/config/extra",  // traversal + extra segment
		"/plugins/test.plugin/projects/p1/admin/config", // shadows gated route via catch-all
		"/plugins/test.plugin/Projects/p1/admin/config", // case variant
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, target, nil))
		if target == "/plugins/test.plugin/admin/config/" {
			// The harness has no token manager, so authn errors (500); the point
			// is that the canonical route is dispatched, not 404ed.
			if w.Code == http.StatusNotFound {
				t.Errorf("%s: canonical route was refused with 404", target)
			}
			continue
		}
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "PLUGIN_NOT_FOUND") {
			t.Errorf("%s: got %d %s, want 404 PLUGIN_NOT_FOUND", target, w.Code, w.Body.String())
		}
	}
}
