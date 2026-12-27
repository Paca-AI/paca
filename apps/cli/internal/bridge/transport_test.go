package bridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckServerURL(t *testing.T) {
	for server, allowed := range map[string]bool{
		"https://paca.example.com":       true,
		"wss://paca.example.com":         true,
		"http://localhost:3000":          true,
		"ws://127.0.0.1":                 true,
		"http://127.8.9.10":              true,
		"http://[::1]:8080":              true,
		"HTTP://paca.example.com":        false,
		"ws://paca.example.com":          false,
		"http://192.168.1.10":            false,
		"http://0.0.0.0":                 false,
		"http://localhost.example.com":   false,
		"http://127.0.0.1.example.com":   false,
		"http://localhost@paca.internal": false,
		// net/http would hand these to HTTP_PROXY, off this machine.
		"http://localhost.":      false,
		"http://app.localhost":   false,
		"ftp://paca.example.com": false,
		"paca.example.com":       false,
		"":                       false,
	} {
		if err := CheckServerURL(server, false); (err == nil) != allowed {
			t.Errorf("CheckServerURL(%q) = %v, want allowed=%v", server, err, allowed)
		}
	}
	if err := CheckServerURL("http://192.168.1.10", true); err != nil {
		t.Errorf("allowInsecure: %v", err)
	}
	if err := CheckServerURL("ftp://paca.example.com", true); err == nil {
		t.Error("allowInsecure must not accept other schemes")
	}
}

func TestRunForeverRefusesPlaintextToRemoteHost(t *testing.T) {
	c := New("ws://paca.example.com", "agent", Token("token"), t.TempDir(), testLogger(),
		func(SendFunc) Handler { return &fakeHandler{} })
	err := c.RunForever(context.Background())
	if err == nil || !strings.Contains(err.Error(), "--allow-insecure") {
		t.Fatalf("RunForever = %v, want a refusal", err)
	}
}

func TestDialDoesNotFollowRedirectToPlaintextRemoteHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://paca.example.invalid/agent-bridge/ws", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)

	c := New(server.URL, "agent", Token("token"), t.TempDir(), testLogger(),
		func(SendFunc) Handler { return &fakeHandler{} })
	ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
	defer cancel()
	err := c.connectOnce(ctx)
	if err == nil || !strings.Contains(err.Error(), "refusing an unencrypted") {
		t.Fatalf("connectOnce = %v, want the redirect refused", err)
	}
}
