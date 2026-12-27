package router

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSameHostnameOrigin(t *testing.T) {
	cases := []struct {
		name   string
		origin string
		host   string
		want   bool
	}{
		{"same host, different port", "http://paca.example.com:31842", "paca.example.com", true},
		{"same host, both with explicit ports", "https://paca.example.com:31842", "paca.example.com:443", true},
		{"same host, no port anywhere", "https://paca.example.com", "paca.example.com", true},
		{"different host", "https://evil.example.com:31842", "paca.example.com", false},
		{"subdomain is not the same host", "https://sub.paca.example.com", "paca.example.com", false},
		{"unparseable origin", "not a url", "paca.example.com", false},
		{"empty origin", "", "paca.example.com", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameHostnameOrigin(tc.origin, tc.host); got != tc.want {
				t.Errorf("sameHostnameOrigin(%q, %q) = %v, want %v", tc.origin, tc.host, got, tc.want)
			}
		})
	}
}

// TestCORSMiddleware_SameHostnameGetsCredentialedAccess confirms the
// extension's own use case works: a forwarded environment port on the same
// hostname as the API, a different port, calling one of the extension's
// actual routes gets an exact Origin echo plus Allow-Credentials —
// required for its content script's `credentials: "include"` fetch to
// actually have a token attached and readable (see corsMiddleware's own
// doc comment). auth/annotation-refresh, not auth/refresh, is the
// extension's rotation endpoint — see domainauth.ScopeAnnotation.
func TestCORSMiddleware_SameHostnameGetsCredentialedAccess(t *testing.T) {
	mw := corsMiddleware(nil) // default config, as most deployments run

	paths := []string{
		"/api/v1/auth/annotation-refresh",
		"/api/v1/port-forwards/resolve",
		"/api/v1/projects/proj-1/environments/env-1/port-forwards/pf-1/annotations",
		"/api/v1/projects/proj-1/environments/env-1/port-forwards/pf-1/annotations/",
		"/api/v1/projects/proj-1/environments/env-1/port-forwards/pf-1/annotations/ann-1/resolve",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://paca.example.com"+path, nil)
			req.Host = "paca.example.com"
			req.Header.Set("Origin", "http://paca.example.com:31842")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://paca.example.com:31842" {
				t.Errorf("Allow-Origin = %q, want exact origin echo", got)
			}
			if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
				t.Errorf("Allow-Credentials = %q, want \"true\"", got)
			}
		})
	}
}

// TestCORSMiddleware_SameHostnameNonExtensionRouteGetsNoCredentials is the
// regression test for the bug this scoping fixes: a same-hostname,
// different-port origin (i.e. arbitrary code running on *any* forwarded
// environment port, not just the extension) must NOT get credentialed
// access to routes outside httpmw.AnnotationExtensionPathPattern —
// otherwise any forwarded port on the platform would get ambient, full-API
// access on the signed-in caller's behalf just by matching hostname.
// auth/refresh is included deliberately: it moved out of the credentialed
// set when auth/annotation-refresh replaced it as the extension's rotation
// endpoint, and it must stay out — the main session's refresh token has no
// business being reachable cross-origin from a forwarded preview port.
func TestCORSMiddleware_SameHostnameNonExtensionRouteGetsNoCredentials(t *testing.T) {
	mw := corsMiddleware(nil)

	paths := []string{
		"/api/v1/projects",
		"/api/v1/users/me",
		"/api/v1/projects/proj-1/tasks",
		"/api/v1/admin/settings",
		"/api/v1/auth/refresh",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://paca.example.com"+path, nil)
			req.Host = "paca.example.com"
			req.Header.Set("Origin", "http://paca.example.com:31842")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
				t.Errorf("Allow-Credentials = %q, want empty (must never be set for a non-extension route)", got)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Errorf("Allow-Origin = %q, want empty", got)
			}
		})
	}
}

// TestCORSMiddleware_UnrelatedOriginUnaffected confirms the new branch is
// narrow: by default a request from a genuinely different domain gets no CORS
// grant at all.
func TestCORSMiddleware_UnrelatedOriginUnaffected(t *testing.T) {
	mw := corsMiddleware(nil)
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://paca.example.com/api/v1/projects", nil)
	req.Host = "paca.example.com"
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Allow-Origin = %q, want empty", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Errorf("Allow-Credentials = %q, want empty (must never be set for an unrelated origin)", got)
	}
}

// TestCORSMiddleware_AllowListedOriginUnaffected confirms an operator's
// explicit CORS_ORIGINS allow-list still behaves exactly as before for an
// origin that isn't same-hostname.
func TestCORSMiddleware_AllowListedOriginUnaffected(t *testing.T) {
	mw := corsMiddleware([]string{"https://app.other.com"})
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://paca.example.com/api/v1/projects", nil)
	req.Host = "paca.example.com"
	req.Header.Set("Origin", "https://app.other.com")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.other.com" {
		t.Errorf("Allow-Origin = %q, want exact allow-listed origin echo", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Errorf("Allow-Credentials = %q, want empty", got)
	}
}

func TestCORSMiddleware_Grants(t *testing.T) {
	cases := []struct {
		name    string
		allowed []string
		path    string
		want    string
	}{
		{"default grants nothing", nil, "/api/v1/projects", ""},
		{"explicit wildcard", []string{"*"}, "/api/v1/projects", "*"},
		{"oauth protected resource metadata", nil, "/.well-known/oauth-protected-resource/mcp", "*"},
		{"oauth server metadata", nil, "/.well-known/oauth-authorization-server", "*"},
		{"oauth registration", nil, "/oauth/register", "*"},
		{"oauth token", nil, "/oauth/token", "*"},
		{"oauth revoke", nil, "/oauth/revoke", "*"},
		{"oauth authorize is a navigation", nil, "/oauth/authorize", ""},
		{"oauth lookalike", nil, "/api/v1/oauth/token", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := corsMiddleware(tc.allowed)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			req := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, "http://paca.example.com"+tc.path, nil)
			req.Header.Set("Origin", "https://evil.example.com")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tc.want {
				t.Errorf("Allow-Origin = %q, want %q", got, tc.want)
			}
			if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
				t.Errorf("Allow-Credentials = %q, want empty", got)
			}
		})
	}
}
