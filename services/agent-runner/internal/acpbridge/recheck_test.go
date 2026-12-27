package acpbridge

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
)

func TestBridgeTicketNamesItsGrant(t *testing.T) {
	secret, agentID := []byte("internal-key"), uuid.New()
	_, got, err := verifyBridgeTicket(secret, mintBridgeTicket(secret, agentID, "grant-1", time.Now().Add(time.Minute)), agentID)
	if err != nil || got != "grant-1" {
		t.Fatalf("got (%q, %v), want grant-1", got, err)
	}
}

// A failed check keeps the connection; a refused credential closes it.
func TestRecheckClosesOnlyARevokedBridge(t *testing.T) {
	var checks atomic.Int32
	s := &Server{RecheckInterval: 10 * time.Millisecond, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ctx := conn.CloseRead(r.Context())
		s.recheck(ctx, conn, uuid.New(), func(context.Context) (bool, error) {
			switch checks.Add(1) {
			case 1:
				return true, nil
			case 2:
				return false, errors.New("database is away")
			default:
				return false, nil
			}
		})
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	defer func() { _ = conn.CloseNow() }()

	_, _, err = conn.Read(ctx)
	if status := websocket.CloseStatus(err); status != 4401 {
		t.Fatalf("close status = %d, want 4401 (err=%v)", status, err)
	}
	if n := checks.Load(); n != 3 {
		t.Fatalf("closed after %d checks, want 3", n)
	}
}
