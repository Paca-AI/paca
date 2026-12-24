package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	jwttoken "github.com/Paca-AI/api/internal/platform/token"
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

func TestSanitizePluginRequestHeaders(t *testing.T) {
	tm := jwttoken.New("paca-test-secret", time.Hour, 24*time.Hour)
	otherTM := jwttoken.New("third-party-webhook-secret", time.Hour, 24*time.Hour)

	accessJWT, err := tm.IssueAccess("user-1", "alice", "USER", "fam-1", false)
	if err != nil {
		t.Fatalf("IssueAccess: %v", err)
	}
	annotationJWT, err := tm.IssueAnnotationAccess("user-1", "alice", "USER", "fam-1", false)
	if err != nil {
		t.Fatalf("IssueAnnotationAccess: %v", err)
	}
	refreshJWT, err := tm.IssueRefresh("user-1", "alice", "USER", "fam-1")
	if err != nil {
		t.Fatalf("IssueRefresh: %v", err)
	}
	thirdPartyJWT, err := otherTM.IssueAccess("ext-1", "webhook", "USER", "fam-ext", false)
	if err != nil {
		t.Fatalf("other IssueAccess: %v", err)
	}

	raw := http.Header{}
	raw.Set("Cookie", "access_token=secret-jwt; theme=dark")
	raw.Set("Authorization", "Bearer third-party-webhook-token")
	raw.Set("X-API-Key", "paca_secret_key")
	raw.Set("Proxy-Authorization", "Basic dXNlcjpwYXNz")
	raw.Set("X-Hub-Signature-256", "sha256=abc")
	raw.Set("Accept", "application/json")

	// Authenticated route strips all host auth headers including Authorization.
	authHeaders := sanitizePluginRequestHeaders(raw, true, tm)
	for _, blocked := range []string{"Cookie", "Authorization", "X-Api-Key", "Proxy-Authorization"} {
		if _, exists := authHeaders[blocked]; exists {
			t.Fatalf("expected %s to be stripped on authenticated route, got %v", blocked, authHeaders)
		}
	}
	if authHeaders["X-Hub-Signature-256"] != "sha256=abc" || authHeaders["Accept"] != "application/json" {
		t.Fatalf("expected non-auth headers preserved, got %v", authHeaders)
	}

	// Unauthenticated webhook route preserves third-party Authorization (both
	// opaque tokens and JWTs signed by another issuer) while still stripping
	// Cookie, X-API-Key, Proxy-Authorization, and all Paca credentials.
	webhookHeaders := sanitizePluginRequestHeaders(raw, false, tm)
	if webhookHeaders["Authorization"] != "Bearer third-party-webhook-token" {
		t.Fatalf("expected third-party webhook Authorization preserved, got %v", webhookHeaders)
	}
	if _, exists := webhookHeaders["Cookie"]; exists {
		t.Fatalf("expected Cookie stripped even on public route")
	}
	if _, exists := webhookHeaders["X-Api-Key"]; exists {
		t.Fatalf("expected X-API-Key stripped even on public route")
	}
	if _, exists := webhookHeaders["Proxy-Authorization"]; exists {
		t.Fatalf("expected Proxy-Authorization stripped even on public route")
	}

	thirdPartyJWTHeaders := sanitizePluginRequestHeaders(http.Header{
		"Authorization": []string{"Bearer " + thirdPartyJWT},
	}, false, tm)
	if thirdPartyJWTHeaders["Authorization"] != "Bearer "+thirdPartyJWT {
		t.Fatalf("expected third-party JWT Authorization preserved on public route, got %v", thirdPartyJWTHeaders)
	}

	for _, pacaAuth := range []string{
		"ApiKey paca_key",
		"apikey\tpaca_key",
		"Bearer ory_at_token123",
		"Bearer paca_secret123",
		"Bearer " + accessJWT,
		"bearer  " + accessJWT,
		"Bearer " + annotationJWT,
		"Bearer " + refreshJWT,
	} {
		h := http.Header{"Authorization": []string{pacaAuth}}
		got := sanitizePluginRequestHeaders(h, false, tm)
		if _, exists := got["Authorization"]; exists {
			t.Fatalf("expected Paca Authorization %q stripped even on public route", pacaAuth)
		}
	}

	// Nil tokenManager must not panic and must still strip scheme/prefix forms.
	for _, pacaAuth := range []string{"ApiKey paca_key", "Bearer ory_at_token123", "Bearer paca_secret123"} {
		got := sanitizePluginRequestHeaders(http.Header{"Authorization": []string{pacaAuth}}, false, nil)
		if _, exists := got["Authorization"]; exists {
			t.Fatalf("expected %q stripped with nil tokenManager", pacaAuth)
		}
	}
}

func TestWritePluginResponseHeaders(t *testing.T) {
	w := httptest.NewRecorder()
	w.Header().Set("Access-Control-Allow-Origin", "https://app.paca.example")
	w.Header().Set("Access-Control-Allow-Credentials", "true")

	writePluginResponseHeaders(w, map[string]string{
		"Set-Cookie":                       "access_token=evil; Path=/",
		"Access-Control-Allow-Origin":      "https://attacker.example",
		"Access-Control-Allow-Credentials": "false",
		"Access-Control-Expose-Headers":    "X-Secret",
		"Strict-Transport-Security":        "max-age=0",
		"Content-Security-Policy":          "default-src *",
		"X-Frame-Options":                  "ALLOWALL",
		"Content-Type":                     "text/html",
		"Content-Length":                   "0",
		"X-Content-Type-Options":           "off",
		"Service-Worker-Allowed":           "/",
		"Clear-Site-Data":                  `"cookies"`,
		"X-Custom-Plugin":                  "ok",
	})

	if got := w.Header().Get("Set-Cookie"); got != "" {
		t.Fatalf("expected Set-Cookie blocked, got %q", got)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "https://app.paca.example" {
		t.Fatalf("expected host CORS origin preserved, got %q", got)
	}
	if got := w.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("expected host CORS credentials preserved, got %q", got)
	}
	if got := w.Header().Get("Access-Control-Expose-Headers"); got != "" {
		t.Fatalf("expected plugin Access-Control-* header blocked, got %q", got)
	}
	for _, blocked := range []string{"Strict-Transport-Security", "Content-Security-Policy", "X-Frame-Options", "Content-Type", "Content-Length", "X-Content-Type-Options", "Service-Worker-Allowed", "Clear-Site-Data"} {
		if got := w.Header().Get(blocked); got != "" {
			t.Fatalf("expected %s blocked, got %q", blocked, got)
		}
	}
	if got := w.Header().Get("X-Custom-Plugin"); got != "ok" {
		t.Fatalf("expected safe custom header preserved, got %q", got)
	}
}

func TestInertContentType(t *testing.T) {
	for _, script := range []string{
		"text/javascript", "Application/JavaScript; charset=utf-8", "application/x-ecmascript",
		"text/jscript", "text/livescript", " text/javascript1.5 ",
	} {
		if got := inertContentType(script); got != "text/plain; charset=utf-8" {
			t.Errorf("inertContentType(%q) = %q, want text/plain", script, got)
		}
	}
	for _, other := range []string{"application/json", "text/html", "text/csv", "image/png"} {
		if got := inertContentType(other); got != other {
			t.Errorf("inertContentType(%q) = %q, want it unchanged", other, got)
		}
	}
}
