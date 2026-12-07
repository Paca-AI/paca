package handler

import (
	"testing"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

func TestRouteMiddlewares_NilVsEmpty(t *testing.T) {
	h := &PluginHandler{}

	t.Run("nil middlewares uses default policy", func(t *testing.T) {
		route := &plugindom.PluginRoute{Public: false, Middlewares: nil}
		got := h.routeMiddlewares(route)
		if len(got) == 0 {
			t.Fatalf("expected default middleware chain, got empty")
		}
		names := make([]string, len(got))
		for i, mw := range got {
			names[i] = mw.Name
		}
		if len(names) != 2 || names[0] != "authn" || names[1] != "requireFreshPassword" {
			t.Fatalf("default policy must be exactly [authn requireFreshPassword] (authenticated-only, no action check), got %v", names)
		}
	})

	t.Run("explicit empty middlewares disables defaults", func(t *testing.T) {
		route := &plugindom.PluginRoute{Public: false, Middlewares: []plugindom.PluginRouteMiddleware{}}
		got := h.routeMiddlewares(route)
		if got == nil {
			t.Fatalf("expected explicit empty slice, got nil")
		}
		if len(got) != 0 {
			t.Fatalf("expected no middlewares, got %d", len(got))
		}
	})

	// A nil route is never expected (ProxyRequest 404s unmatched paths), but
	// must fail closed rather than apply no policy.
	t.Run("nil route fails closed", func(t *testing.T) {
		got := h.routeMiddlewares(nil)
		if len(got) != 2 || got[0].Name != "authn" || got[1].Name != "requireFreshPassword" {
			t.Fatalf("expected authenticated-only default for a nil route, got %#v", got)
		}
	})
}

func TestMatchPluginRoute_PrefersMostSpecificPattern(t *testing.T) {
	routes := []plugindom.PluginRoute{
		{Method: "GET", Path: "/items/:id"},
		{Method: "GET", Path: "/items/new"},
		{Method: "GET", Path: "/items/*rest"},
	}

	got, _ := matchPluginRoute(routes, "GET", "/items/new")
	if got == nil {
		t.Fatalf("expected route match, got nil")
	}
	if got.Path != "/items/new" {
		t.Fatalf("expected static path match, got %q", got.Path)
	}
}

func TestMatchPluginRoute_KeepsManifestOrderOnSpecificityTie(t *testing.T) {
	routes := []plugindom.PluginRoute{
		{Method: "GET", Path: "/items/:id"},
		{Method: "GET", Path: "/items/:name"},
	}

	got, _ := matchPluginRoute(routes, "GET", "/items/42")
	if got == nil {
		t.Fatalf("expected route match, got nil")
	}
	if got.Path != "/items/:id" {
		t.Fatalf("expected first route on tie, got %q", got.Path)
	}
}

// A project-prefixed variant of a gated global route must not match any
// declared route (GHSA-rpcg-5h3x-p743): ProxyRequest 404s it at the host.
func TestMatchPluginRoute_ProjectPrefixedGlobalRouteDoesNotMatch(t *testing.T) {
	routes := []plugindom.PluginRoute{{Method: "GET", Path: "/admin/config"}}
	if got, _ := matchPluginRoute(routes, "GET", "/admin/config"); got == nil {
		t.Fatal("canonical path must match")
	}
	if got, _ := matchPluginRoute(routes, "GET", "/projects/arbitrary/admin/config"); got != nil {
		t.Fatalf("prefixed path must not match, got %#v", got)
	}
}

func TestStripProjectPrefix(t *testing.T) {
	for in, want := range map[string]string{"/projects/x/admin/config": "/admin/config", "projects/x/a": "/a"} {
		if got, ok := stripProjectPrefix(in); !ok || got != want {
			t.Errorf("%q: got %q,%v want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"/admin/config", "/projects/x", "/projects"} {
		if _, ok := stripProjectPrefix(in); ok {
			t.Errorf("%q should not strip", in)
		}
	}
}
