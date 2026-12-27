package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	agentUUID   = "0b0e2f57-6a3b-4f3e-9d0c-0d6c1d4a9a11"
	projectUUID = "7a1c9a52-4f0e-4a3c-8f7a-6a1f6d2b3c44"
)

// fakeRequest is one call the fake server got.
type fakeRequest struct {
	Method, Path, Query, APIKey, Authorization, Body string
}

// fakePaca is just enough of a Paca server: OAuth and whatever answers the
// test sets per "METHOD /path".
type fakePaca struct {
	*httptest.Server
	mu       sync.Mutex
	requests []fakeRequest
	answers  map[string]func(w http.ResponseWriter, r *http.Request)
}

func newFakePaca(t *testing.T) *fakePaca {
	t.Helper()
	f := &fakePaca{answers: map[string]func(http.ResponseWriter, *http.Request){}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		key := r.Method + " " + r.URL.Path
		f.mu.Lock()
		f.requests = append(f.requests, fakeRequest{
			Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body),
			APIKey: r.Header.Get("X-API-Key"), Authorization: r.Header.Get("Authorization"),
		})
		answer := f.answers[key]
		f.mu.Unlock()
		if answer == nil {
			http.NotFound(w, r)
			return
		}
		answer(w, r)
	}))
	t.Cleanup(f.Close)

	f.on("GET /.well-known/oauth-authorization-server", plainJSON(http.StatusOK, map[string]any{
		"authorization_endpoint": f.URL + "/oauth/authorize", "token_endpoint": f.URL + "/oauth/token",
		"registration_endpoint": f.URL + "/oauth/register", "revocation_endpoint": f.URL + "/oauth/revoke",
	}))
	f.on("GET /.well-known/oauth-protected-resource", plainJSON(http.StatusOK, map[string]any{"resource": f.URL + "/mcp"}))
	f.on("POST /oauth/register", plainJSON(http.StatusCreated, map[string]any{"client_id": "client-1"}))
	f.on("POST /oauth/token", plainJSON(http.StatusOK, map[string]any{
		"access_token": "ory_at_first", "refresh_token": "ory_rt_first", "expires_in": 3600,
	}))
	f.on("POST /oauth/revoke", plainJSON(http.StatusOK, map[string]any{}))
	return f
}

func (f *fakePaca) on(key string, answer func(http.ResponseWriter, *http.Request)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[key] = answer
}

// data answers with the API's envelope.
func (f *fakePaca) data(key string, value any) {
	f.on(key, plainJSON(http.StatusOK, map[string]any{"success": true, "data": value}))
}

func (f *fakePaca) calls(key string) []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fakeRequest
	for _, r := range f.requests {
		if r.Method+" "+r.Path == key {
			out = append(out, r)
		}
	}
	return out
}

func plainJSON(status int, value any) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
}

// approver stands in for the browser: it reads the sign-in URL the CLI prints
// and follows the redirect an approval would make.
type approver struct {
	mu        sync.Mutex
	text      strings.Builder
	authorize url.Values
}

var authorizeURL = regexp.MustCompile(`http://\S+/oauth/authorize\?\S+\n`)

func (b *approver) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.text.Write(p)
	if b.authorize != nil {
		return len(p), nil
	}
	if found := authorizeURL.FindString(b.text.String()); found != "" {
		u, err := url.Parse(strings.TrimSpace(found))
		if err != nil {
			return 0, err
		}
		b.authorize = u.Query()
		back := b.authorize.Get("redirect_uri") + "?" + url.Values{"code": {"the-code"}, "state": {b.authorize.Get("state")}}.Encode()
		go func() {
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, back, nil)
			if err != nil {
				return
			}
			if res, err := http.DefaultClient.Do(req); err == nil {
				_ = res.Body.Close()
			}
		}()
	}
	return len(p), nil
}

func (b *approver) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// run runs the CLI with env as its whole environment, apart from
// PACA_CONFIG_DIR, which the test sets for the process.
func run(t *testing.T, env map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out bytes.Buffer
	errs := &approver{}
	app := &App{Version: "test", In: strings.NewReader(""), Out: &out, Err: errs, Getenv: func(k string) string { return env[k] }}
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	code = app.Run(ctx, args)
	require.NoError(t, ctx.Err(), "the command did not finish")
	return code, out.String(), errs.String()
}
