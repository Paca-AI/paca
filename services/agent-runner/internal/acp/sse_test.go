package acp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// repeated streams pattern over and over, n bytes in all, so these tests
// feed the reader oversized input without building it up front.
type repeated struct {
	pattern string
	n, off  int
}

func (r *repeated) Read(p []byte) (int, error) {
	if r.n <= 0 {
		return 0, io.EOF
	}
	p = p[:min(len(p), r.n)]
	for i := range p {
		p[i] = r.pattern[(r.off+i)%len(r.pattern)]
	}
	r.off += len(p)
	r.n -= len(p)
	return len(p), nil
}

func TestSSEReader_RejectsOversizedEvents(t *testing.T) {
	endless := 4 * maxMessageBytes
	for name, stream := range map[string]io.Reader{
		"one line":        io.MultiReader(strings.NewReader("data: "), &repeated{pattern: "x", n: endless}),
		"many data lines": &repeated{pattern: "data: xxxxxxxx\n", n: endless},
		// Starts just under the limit: reaching it one empty line at a time takes
		// 16 million lines, most of a minute under the race detector.
		"empty data lines": io.MultiReader(
			strings.NewReader("data: "),
			&repeated{pattern: "x", n: maxMessageBytes - 1024},
			&repeated{pattern: "\ndata:", n: endless},
		),
		"comment line": io.MultiReader(strings.NewReader(":"), &repeated{pattern: "x", n: endless}),
	} {
		t.Run(name, func(t *testing.T) {
			data, err := newSSEReader(stream).Next()
			if !errors.Is(err, errMessageTooLarge) || len(data) != 0 {
				t.Fatalf("got %d bytes, err=%v", len(data), err)
			}
		})
	}
}

func TestSSEReader_AcceptsEventAtLimit(t *testing.T) {
	stream := io.MultiReader(
		strings.NewReader("data: "),
		&repeated{pattern: "x", n: maxMessageBytes - 1},
		strings.NewReader("\r\n\r\ndata: a\ndata: b\n\n"),
	)
	r := newSSEReader(stream)
	data, err := r.Next()
	if err != nil || len(data) != maxMessageBytes-1 {
		t.Fatalf("got %d bytes, err=%v", len(data), err)
	}
	// The limit is per event, not per stream.
	data, err = r.Next()
	if err != nil || string(data) != "a\nb" {
		t.Fatalf("got %q, err=%v", data, err)
	}
}

// A sandbox that answers initialize with an endless body, and one that sends
// an endless line on the stream session/new's response arrives on.
func TestClient_RejectsOversizedResponses(t *testing.T) {
	for name, hostile := range map[string]string{"initialize": http.MethodPost, "stream": http.MethodGet} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == hostile {
					w.Header().Set("Acp-Connection-Id", "conn-1")
					_, _ = io.WriteString(w, "data: ")
					_, _ = io.Copy(w, &repeated{pattern: "x", n: 4 * maxMessageBytes})
					return
				}
				if r.Method == http.MethodGet {
					<-r.Context().Done()
					return
				}
				body, _ := io.ReadAll(r.Body)
				if strings.Contains(string(body), `"initialize"`) {
					w.Header().Set("Acp-Connection-Id", "conn-1")
					_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
					return
				}
				w.WriteHeader(http.StatusAccepted)
			}))
			defer server.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			client := NewClient(server.URL, "secret", server.Client())
			defer client.Close()

			err := client.Initialize(ctx)
			if err == nil {
				_, err = client.NewSession(ctx, "/tmp", nil)
			}
			if !errors.Is(err, errMessageTooLarge) {
				t.Fatalf("err = %v, want errMessageTooLarge", err)
			}
		})
	}
}
