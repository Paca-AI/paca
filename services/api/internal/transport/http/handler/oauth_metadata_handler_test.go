package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Paca-AI/api/internal/transport/http/handler"
)

func getMetadata(t *testing.T, h http.HandlerFunc) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	return doc
}

func assertField(t *testing.T, doc map[string]any, key string, want any) {
	t.Helper()
	got, ok := doc[key]
	if !ok {
		t.Errorf("%s missing", key)
		return
	}
	// JSON arrays decode as []any; compare through a re-marshal.
	gb, _ := json.Marshal(got)
	wb, _ := json.Marshal(want)
	if string(gb) != string(wb) {
		t.Errorf("%s = %s, want %s", key, gb, wb)
	}
}

func TestOAuthProtectedResourceMetadata(t *testing.T) {
	// A trailing slash on PUBLIC_URL must not leak into the URLs.
	h := handler.NewOAuthMetadataHandler("https://paca.example.com/")
	doc := getMetadata(t, h.ProtectedResource)

	assertField(t, doc, "resource", "https://paca.example.com/mcp")
	assertField(t, doc, "authorization_servers", []string{"https://paca.example.com"})
	assertField(t, doc, "scopes_supported", []string{"mcp", "offline_access"})
	assertField(t, doc, "bearer_methods_supported", []string{"header"})
}

func TestOAuthAuthorizationServerMetadata(t *testing.T) {
	h := handler.NewOAuthMetadataHandler("https://paca.example.com")
	doc := getMetadata(t, h.AuthorizationServer)

	want := map[string]any{
		"issuer":                                     "https://paca.example.com",
		"authorization_endpoint":                     "https://paca.example.com/oauth/authorize",
		"token_endpoint":                             "https://paca.example.com/oauth/token",
		"registration_endpoint":                      "https://paca.example.com/oauth/register",
		"revocation_endpoint":                        "https://paca.example.com/oauth/revoke",
		"response_types_supported":                   []string{"code"},
		"response_modes_supported":                   []string{"query"},
		"grant_types_supported":                      []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":           []string{"S256"},
		"scopes_supported":                           []string{"mcp", "offline_access"},
		"token_endpoint_auth_methods_supported":      []string{"none", "client_secret_basic", "client_secret_post"},
		"revocation_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post"},
	}
	for k, v := range want {
		assertField(t, doc, k, v)
	}
	// Nothing advertised beyond what the server implements (no CIMD, no
	// implicit flow, no introspection endpoint yet).
	var extra []string
	for k := range doc {
		if _, ok := want[k]; !ok {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		t.Errorf("unexpected metadata fields: %v", extra)
	}
}
