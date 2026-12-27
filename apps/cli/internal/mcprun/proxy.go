// Package mcprun runs the Paca MCP server (@paca-ai/paca-mcp) with the CLI's
// sign-in.
//
// The server is a child process that takes one fixed API key. So that it never
// holds a credential of the user's, and keeps working when an access token is
// rotated, it is pointed at a proxy on 127.0.0.1 that swaps a secret made for
// this run for the current token.
package mcprun

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/Paca-AI/paca/apps/cli/internal/client"
)

// Proxy forwards to a Paca server, adding the credential to requests that
// carry the proxy's secret.
type Proxy struct {
	URL    string
	Secret string
	server *http.Server
}

// StartProxy listens on 127.0.0.1 until Close.
func StartProxy(ctx context.Context, server string, source client.Source) (*Proxy, error) {
	target, err := url.Parse(server)
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	secret := "paca-local-" + base64.RawURLEncoding.EncodeToString(raw)

	reverse := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
		},
		// Streamed answers reach the child as they arrive.
		FlushInterval: -1,
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A request without the secret goes on as it is, with no credential:
		// the server's public files (plugin bundles) need none.
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-API-Key")), []byte(secret)) == 1 {
			token, err := source.Token(r.Context())
			if err != nil {
				http.Error(w, `{"success":false,"error":"paca CLI: `+jsonSafe(err.Error())+`","error_code":"UNAUTHORIZED"}`, http.StatusUnauthorized)
				return
			}
			r.Header.Del("X-API-Key")
			client.SetAuth(r.Header, token)
		}
		reverse.ServeHTTP(w, r)
	})

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("start the local proxy: %w", err)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			_ = listener.Close()
		}
	}()
	return &Proxy{URL: "http://" + listener.Addr().String(), Secret: secret, server: srv}, nil
}

// jsonSafe keeps a message from breaking out of the JSON string it is put in.
func jsonSafe(s string) string {
	out := []rune(s)
	for i, r := range out {
		if r == '"' || r == '\\' || r < 0x20 {
			out[i] = ' '
		}
	}
	return string(out)
}

// Close stops the proxy.
func (p *Proxy) Close() { _ = p.server.Close() }
