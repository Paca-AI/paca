package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

type fakeOAuthClientRepo struct {
	created []*oauthdom.Client
	err     error
}

func (f *fakeOAuthClientRepo) Create(_ context.Context, c *oauthdom.Client) error {
	if f.err != nil {
		return f.err
	}
	f.created = append(f.created, c)
	return nil
}

const claudeCallback = "https://claude.ai/api/mcp/auth_callback"

func postRegister(t *testing.T, repo *fakeOAuthClientRepo, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	h := handler.NewOAuthRegisterHandler(repo, func(context.Context) []string { return []string{claudeCallback} })
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/register", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.Register(rec, req)
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	return rec, got
}

func TestOAuthRegister_PublicClient(t *testing.T) {
	repo := &fakeOAuthClientRepo{}
	rec, got := postRegister(t, repo, `{"redirect_uris":["`+claudeCallback+`"],"client_name":"Claude",
		"token_endpoint_auth_method":"none","grant_types":["authorization_code","refresh_token"],"logo_uri":"ignored"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	id, _ := got["client_id"].(string)
	if _, err := uuid.Parse(id); err != nil {
		t.Errorf("client_id = %q, want a UUID", id)
	}
	if _, ok := got["client_secret"]; ok {
		t.Error("a public client must not get a secret")
	}
	if got["client_name"] != "Claude" || got["token_endpoint_auth_method"] != "none" ||
		got["scope"] != "mcp offline_access" || got["client_id_issued_at"] == nil {
		t.Errorf("body = %v", got)
	}
	if len(repo.created) != 1 || repo.created[0].ID != id || repo.created[0].SecretHash != nil {
		t.Fatalf("stored = %+v", repo.created)
	}
}

func TestOAuthRegister_ConfidentialClientSecretShownOnceAndHashed(t *testing.T) {
	repo := &fakeOAuthClientRepo{}
	rec, got := postRegister(t, repo, `{"redirect_uris":["http://127.0.0.1:9000/cb"],"token_endpoint_auth_method":"client_secret_post"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	secret, _ := got["client_secret"].(string)
	if len(secret) < 43 {
		t.Fatalf("client_secret = %q, want at least 32 random bytes", secret)
	}
	if got["client_secret_expires_at"] != float64(0) {
		t.Errorf("client_secret_expires_at = %v, want 0", got["client_secret_expires_at"])
	}
	stored := repo.created[0].SecretHash
	if strings.Contains(string(stored), secret) {
		t.Fatal("the raw secret reached storage")
	}
	if err := bcrypt.CompareHashAndPassword(stored, []byte(secret)); err != nil {
		t.Errorf("stored hash does not verify the secret: %v", err)
	}

	_, again := postRegister(t, repo, `{"redirect_uris":["http://127.0.0.1:9000/cb"],"token_endpoint_auth_method":"client_secret_post"}`)
	if again["client_secret"] == secret {
		t.Error("two registrations got the same secret")
	}
}

func TestOAuthRegister_RejectsWithRFC7591Errors(t *testing.T) {
	cases := []struct {
		name, body, code string
	}{
		{"redirect not allowed", `{"redirect_uris":["https://evil.example/cb"]}`, "invalid_redirect_uri"},
		{"bad metadata", `{"redirect_uris":["` + claudeCallback + `"],"grant_types":["implicit"]}`, "invalid_client_metadata"},
		{"malformed json", `{"redirect_uris":`, "invalid_client_metadata"},
		{"wrong type", `{"redirect_uris":"` + claudeCallback + `"}`, "invalid_client_metadata"},
		{"body over 16 KiB", `{"redirect_uris":["` + claudeCallback + `"],"ignored_padding":"` + strings.Repeat("a", 16<<10) + `"}`, "invalid_client_metadata"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeOAuthClientRepo{}
			rec, got := postRegister(t, repo, tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			if got["error"] != tc.code || got["error_description"] == "" {
				t.Errorf("body = %v, want error %q", got, tc.code)
			}
			if len(repo.created) != 0 {
				t.Error("a rejected client was stored")
			}
		})
	}
}

func TestOAuthRegister_ReadsAllowlistPerRequest(t *testing.T) {
	repo := &fakeOAuthClientRepo{}
	allowed := false
	h := handler.NewOAuthRegisterHandler(repo, func(context.Context) []string {
		if !allowed {
			return nil
		}
		return []string{claudeCallback}
	})
	body := `{"redirect_uris":["` + claudeCallback + `"],"client_name":"Claude","token_endpoint_auth_method":"none"}`
	post := func() int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/register", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.Register(rec, req)
		return rec.Code
	}

	if code := post(); code != http.StatusBadRequest {
		t.Fatalf("before allowlist change: status = %d, want 400", code)
	}
	allowed = true
	if code := post(); code != http.StatusCreated {
		t.Fatalf("after allowlist change: status = %d, want 201", code)
	}
}

func TestOAuthRegister_StoreFailureIs500WithoutSecret(t *testing.T) {
	repo := &fakeOAuthClientRepo{err: errors.New("db down")}
	rec, got := postRegister(t, repo, `{"redirect_uris":["`+claudeCallback+`"]}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if got["error"] != "server_error" || got["client_secret"] != nil || strings.Contains(rec.Body.String(), "db down") {
		t.Errorf("body = %s", rec.Body)
	}
}
