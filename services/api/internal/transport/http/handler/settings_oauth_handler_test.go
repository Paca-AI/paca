package handler_test

import (
	"bytes"
	"net/http"
	"testing"

	settingsdom "github.com/Paca-AI/api/internal/domain/settings"
)

const allowlistPath = "/admin/settings/oauth-redirect-uri-allowlist"

func TestOAuthRedirectAllowlist_NoAuth_Returns401(t *testing.T) {
	r := newSettingsRouter(&fakeSettingsSvc{}, false)

	// GET needs no claims inside the handler: the router gates the whole
	// /admin/settings group with settings:write (covered by the router
	// authorization tests). PUT/DELETE read the acting account, so without
	// claims they fail here.
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		w := doSettingsRequest(t, r, method, allowlistPath, map[string]any{"redirect_uri_allowlist": []string{}})
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: expected 401 without claims, got %d: %s", method, w.Code, w.Body.String())
		}
	}
}

func TestOAuthRedirectAllowlist_GetFallsBackToEnvDefault(t *testing.T) {
	r := newSettingsRouter(&fakeSettingsSvc{ws: &settingsdom.WorkspaceSettings{}}, true)

	w := doSettingsRequest(t, r, http.MethodGet, allowlistPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !bytes.Contains([]byte(body), []byte(claudeCallbackDefault)) || !bytes.Contains([]byte(body), []byte(`"defaults_from_environment":true`)) {
		t.Errorf("expected env default with defaults_from_environment=true, got %s", body)
	}
}

func TestOAuthRedirectAllowlist_PutRequiresField(t *testing.T) {
	r := newSettingsRouter(&fakeSettingsSvc{ws: &settingsdom.WorkspaceSettings{}}, true)

	for _, body := range []map[string]any{
		{},
		{"redirect_uri_allowlist": nil},
	} {
		w := doSettingsRequest(t, r, http.MethodPut, allowlistPath, body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %v: expected 400, got %d: %s", body, w.Code, w.Body.String())
		}
	}

	// An explicit empty list is a valid override (loopback clients only).
	w := doSettingsRequest(t, r, http.MethodPut, allowlistPath, map[string]any{"redirect_uri_allowlist": []string{}})
	if w.Code != http.StatusOK {
		t.Errorf("empty list: expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestOAuthRedirectAllowlist_PutStoresAndDeleteResets(t *testing.T) {
	svc := &fakeSettingsSvc{ws: &settingsdom.WorkspaceSettings{}}
	r := newSettingsRouter(svc, true)
	custom := "https://oauth-redirect.googleusercontent.com/r/client-id"

	w := doSettingsRequest(t, r, http.MethodPut, allowlistPath, map[string]any{
		"redirect_uri_allowlist": []string{custom},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(custom)) || bytes.Contains(w.Body.Bytes(), []byte(`"defaults_from_environment":true`)) {
		t.Errorf("PUT: expected stored list without defaults flag, got %s", w.Body.String())
	}

	w = doSettingsRequest(t, r, http.MethodDelete, allowlistPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(claudeCallbackDefault)) || !bytes.Contains(w.Body.Bytes(), []byte(`"defaults_from_environment":true`)) {
		t.Errorf("DELETE: expected env default again, got %s", w.Body.String())
	}
}
