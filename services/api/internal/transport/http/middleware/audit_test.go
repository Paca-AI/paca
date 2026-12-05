package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	accountdom "github.com/Paca-AI/api/internal/domain/account"
	auditdom "github.com/Paca-AI/api/internal/domain/audit"
	"github.com/Paca-AI/api/internal/transport/http/httpx"
)

type fakeAuditRecorder struct {
	entries []*auditdom.Entry
	err     error
}

func (f *fakeAuditRecorder) Create(_ context.Context, e *auditdom.Entry) error {
	f.entries = append(f.entries, e)
	return f.err
}

// auditRouter mounts Audit the way the real router does: after the caller is
// known, around a per-route guard.
func auditRouter(rec AuditRecorder, actor uuid.UUID, guard func(http.Handler) http.Handler, h http.HandlerFunc) http.Handler {
	r := chi.NewRouter()
	r.Route("/api/v1/admin", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				ctx := WithPrincipal(req.Context(), Principal{AccountID: actor, Kind: accountdom.KindUser, Method: MethodSession})
				next.ServeHTTP(w, req.WithContext(ctx))
			})
		})
		r.Use(Audit(rec))
		r.With(guard).Put("/users/{userId}/roles", h)
		r.With(guard).Get("/users/{userId}/roles", h)
		r.With(guard).Post("/agents/{agentId}/env-vars", h)
	})
	return r
}

func passGuard(next http.Handler) http.Handler { return next }

func readBodyOK(w http.ResponseWriter, r *http.Request) {
	var v any
	_ = json.NewDecoder(r.Body).Decode(&v)
	w.WriteHeader(http.StatusOK)
}

func TestAudit_RecordsSuccessfulChange(t *testing.T) {
	rec := &fakeAuditRecorder{}
	actor, target := uuid.New(), uuid.New()
	h := auditRouter(rec, actor, passGuard, readBodyOK)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/admin/users/"+target.String()+"/roles",
		strings.NewReader(`{"role_ids":["r1"],"password":"hunter2","nested":{"client_secret":"s","keep":1}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "test-agent")
	h.ServeHTTP(httptest.NewRecorder(), req)

	if len(rec.entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(rec.entries))
	}
	e := rec.entries[0]
	if e.Action != "users.roles:replace" || e.Resource != "users.roles" {
		t.Errorf("action/resource = %q / %q", e.Action, e.Resource)
	}
	if e.TargetID != target.String() {
		t.Errorf("target = %q, want the userId param", e.TargetID)
	}
	if e.ActorAccountID == nil || *e.ActorAccountID != actor || e.AuthMethod != MethodSession {
		t.Errorf("actor not recorded: %+v", e)
	}
	if e.Outcome != auditdom.OutcomeSuccess || e.Status != http.StatusOK {
		t.Errorf("outcome = %s (%d)", e.Outcome, e.Status)
	}
	if e.Route != "/api/v1/admin/users/{userId}/roles" || e.UserAgent != "test-agent" {
		t.Errorf("route/ua = %q / %q", e.Route, e.UserAgent)
	}
	body := string(e.Request)
	if strings.Contains(body, "hunter2") || strings.Contains(body, `"s"`) {
		t.Errorf("secrets leaked into the audit entry: %s", body)
	}
	if !strings.Contains(body, `"role_ids":["r1"]`) || !strings.Contains(body, `"keep":1`) {
		t.Errorf("non-secret fields should be kept: %s", body)
	}
}

func TestAudit_RecordsRefusedAttempt(t *testing.T) {
	rec := &fakeAuditRecorder{}
	deny := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	}
	h := auditRouter(rec, uuid.New(), deny, readBodyOK)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/admin/users/u1/roles", nil))

	if len(rec.entries) != 1 || rec.entries[0].Outcome != auditdom.OutcomeDenied || rec.entries[0].Status != http.StatusForbidden {
		t.Fatalf("a 403 from a route guard must be recorded as denied, got %+v", rec.entries)
	}
}

func TestAudit_SkipsReads(t *testing.T) {
	rec := &fakeAuditRecorder{}
	h := auditRouter(rec, uuid.New(), passGuard, readBodyOK)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/admin/users/u1/roles", nil))
	if len(rec.entries) != 0 {
		t.Fatalf("GET must not be audited, got %d entries", len(rec.entries))
	}
}

func TestAudit_RedactsEnvVarValue(t *testing.T) {
	rec := &fakeAuditRecorder{}
	h := auditRouter(rec, uuid.New(), passGuard, readBodyOK)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/admin/agents/a1/env-vars", strings.NewReader(`{"name":"DB_URL","value":"postgres://secret"}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), req)

	body := string(rec.entries[0].Request)
	if strings.Contains(body, "postgres://") || !strings.Contains(body, `"name":"DB_URL"`) {
		t.Fatalf("env var value must be redacted and its name kept: %s", body)
	}
}

func TestAudit_RecorderFailureDoesNotFailTheRequest(t *testing.T) {
	rec := &fakeAuditRecorder{err: errors.New("db down")}
	h := auditRouter(rec, uuid.New(), passGuard, readBodyOK)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/admin/users/u1/roles", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("the response is already written; got %d", w.Code)
	}
}

func TestAudit_OversizedOrNonJSONBodyIsNotKept(t *testing.T) {
	rec := &fakeAuditRecorder{}
	h := auditRouter(rec, uuid.New(), passGuard, readBodyOK)

	big := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/admin/users/u1/roles", strings.NewReader(`{"a":"`+strings.Repeat("x", auditMaxBody)+`"}`))
	big.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), big)

	form := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/admin/users/u1/roles", strings.NewReader("a=b"))
	form.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(httptest.NewRecorder(), form)

	for i, e := range rec.entries {
		if e.Request != nil {
			t.Errorf("entry %d: body should not be kept, got %s", i, e.Request)
		}
	}
}

// A group middleware that refuses before the route's handler is reached
// leaves chi with only the wildcard pattern; the entry must still name what
// was attempted.
func TestAudit_NamesTheActionWhenRefusedBeforeRouting(t *testing.T) {
	rec := &fakeAuditRecorder{}
	r := chi.NewRouter()
	r.Route("/api/v1/admin", func(r chi.Router) {
		r.Use(Audit(rec))
		r.Use(func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
		})
		r.Put("/users/{userId}/roles", readBodyOK)
	})
	id := uuid.New().String()
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/admin/users/"+id+"/roles", nil))

	if len(rec.entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(rec.entries))
	}
	e := rec.entries[0]
	if e.Action != "users.roles:replace" || e.Route != "/api/v1/admin/users/{id}/roles" || e.Outcome != auditdom.OutcomeDenied {
		t.Fatalf("got action %q route %q outcome %s", e.Action, e.Route, e.Outcome)
	}
}

func TestAuditResource(t *testing.T) {
	cases := map[string]string{
		"/api/v1/admin/users/{userId}/roles":                                 "users.roles",
		"/api/v1/admin/roles":                                                "roles",
		"/api/v1/admin/service-accounts/{serviceAccountId}/api-keys/{keyId}": "service-accounts.api-keys",
		"/api/v1/admin/plugins/marketplace/install":                          "plugins.marketplace.install",
		"/api/v1/admin/plugin-extension-settings/":                           "plugin-extension-settings",
	}
	for route, want := range cases {
		if got := AuditResource(route); got != want {
			t.Errorf("AuditResource(%q) = %q, want %q", route, got, want)
		}
	}
}

func TestAudit_ClientInputCannotBreakTheEntry(t *testing.T) {
	rec := &fakeAuditRecorder{}
	h := auditRouter(rec, uuid.New(), passGuard, readBodyOK)

	// %FF is not UTF-8 once decoded, the user agent is cut inside "€", the
	// request id is oversized and the body carries NULs in a key and a value.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/admin/users/%FFabc/roles",
		strings.NewReader(`{"na\u0000me":"a\u0000b","list":["x\u0000"],"pass\u0000word":"hunter2"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", strings.Repeat("A", auditMaxUserAgent-1)+"€")
	req = req.WithContext(httpx.WithRequestID(req.Context(), strings.Repeat("r", 4000)+"\xff"))
	h.ServeHTTP(httptest.NewRecorder(), req)

	if len(rec.entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(rec.entries))
	}
	e := rec.entries[0]
	for name, v := range map[string]string{"user agent": e.UserAgent, "request id": e.RequestID,
		"target": e.TargetID, "route": e.Route, "ip": e.IP, "request": string(e.Request)} {
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) || strings.Contains(v, `\u0000`) {
			t.Errorf("%s is not safe to store: %q", name, v)
		}
	}
	if len(e.UserAgent) != auditMaxUserAgent-1 {
		t.Errorf("user agent length = %d, want the cut before the split rune", len(e.UserAgent))
	}
	if len(e.RequestID) != auditMaxRequestID {
		t.Errorf("request id length = %d, want %d", len(e.RequestID), auditMaxRequestID)
	}
	if e.TargetID != "\uFFFDabc" {
		t.Errorf("target = %q", e.TargetID)
	}
	if strings.Contains(string(e.Request), "hunter2") {
		t.Errorf("a secret behind a NUL-split key leaked: %s", e.Request)
	}
	if !strings.Contains(string(e.Request), `"name":"ab"`) || !strings.Contains(string(e.Request), `"list":["x"]`) {
		t.Errorf("request = %s", e.Request)
	}
}

func TestAuditText(t *testing.T) {
	for _, tc := range []struct {
		in    string
		limit int
		want  string
	}{
		{"plain", 10, "plain"},
		{"abc€", 4, "abc"},
		{"abc€", 6, "abc€"},
		{"a\x00b", 10, "ab"},
		{"a\xffb", 10, "a\uFFFDb"},
		{"", 5, ""},
	} {
		if got := auditText(tc.in, tc.limit); got != tc.want {
			t.Errorf("auditText(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
		}
	}
}
