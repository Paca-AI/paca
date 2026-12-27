package e2e_test

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/acpbridge"
	"github.com/Paca-AI/agent-runner/internal/messaging"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
)

// TestConnectionTicketsAreSingleUse replays tickets against a second replica
// sharing the same Valkey.
func TestConnectionTicketsAreSingleUse(t *testing.T) {
	env := newE2EEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	agentID, _ := seedACPAgentAndConversation(t, env)
	seedAgentGrants(t, env, agentID)("grant-a")

	replica := func() string {
		server := &acpbridge.Server{
			Registry:      acpbridge.New(env.redisClient, messaging.NewPublisher(env.redisClient), log),
			AgentRepo:     postgres.NewAgentRepository(env.db),
			ConvRepo:      postgres.NewConversationRepository(env.db),
			InternalToken: acpDispatchInternalToken,
			Log:           log,
		}
		srv := httptest.NewServer(server.Routes())
		t.Cleanup(srv.Close)
		return "ws" + strings.TrimPrefix(srv.URL, "http")
	}
	first, second := replica(), replica()

	dial := func(url string) *websocket.Conn {
		t.Helper()
		conn, resp, err := websocket.Dial(ctx, url, nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		return conn
	}

	// Terminal and stats: these servers have no sandbox backend, so a ticket
	// that is let in gets as far as that and no further.
	environmentID := uuid.New()
	for _, purpose := range []string{"terminal", "stats"} {
		open := func(base, ticket string) websocket.StatusCode {
			t.Helper()
			conn := dial(base + "/environments/" + environmentID.String() + "/" + purpose + "/ws?ticket=" + ticket)
			_, _, err := conn.Read(ctx)
			return websocket.CloseStatus(err)
		}
		ticket := environmentTicket(purpose, environmentID)
		if got := open(first, ticket); got != websocket.StatusInternalError {
			t.Fatalf("%s: first use closed with %d, want it past the ticket check", purpose, got)
		}
		for _, base := range []string{first, second} {
			if got := open(base, ticket); got != 4401 {
				t.Fatalf("%s: replay closed with %d, want 4401", purpose, got)
			}
		}
		if got := open(second, environmentTicket(purpose, environmentID)); got != websocket.StatusInternalError {
			t.Fatalf("%s: a new ticket closed with %d, want it past the ticket check", purpose, got)
		}
	}

	// Bridge: the replay is refused although the sign-in is still good.
	hello := func(base, ticket string) (map[string]string, error) {
		t.Helper()
		conn := dial(base + "/agent-bridge/ws")
		if err := wsjson.Write(ctx, conn, map[string]string{"type": "hello", "agent_id": agentID.String(), "ticket": ticket}); err != nil {
			t.Fatalf("hello: %v", err)
		}
		var ack map[string]string
		err := wsjson.Read(ctx, conn, &ack)
		return ack, err
	}
	ticket := bridgeTicket(agentID, "grant-a")
	if ack, err := hello(first, ticket); err != nil || ack["type"] != "hello_ack" {
		t.Fatalf("got (%v, %v), want hello_ack", ack, err)
	}
	if ack, err := hello(second, ticket); websocket.CloseStatus(err) != 4401 {
		t.Fatalf("got (%v, %v), want the replayed ticket refused", ack, err)
	}
	if ack, err := hello(second, bridgeTicket(agentID, "grant-a")); err != nil || ack["type"] != "hello_ack" {
		t.Fatalf("got (%v, %v), want hello_ack for a new ticket", ack, err)
	}
}

// environmentTicket signs a terminal or stats ticket the way services/api does.
func environmentTicket(purpose string, environmentID uuid.UUID) string {
	return signTicket(purpose + "|" + environmentID.String() + "|" +
		strconv.FormatInt(time.Now().Add(time.Minute).Unix(), 10) + "|" + uuid.NewString())
}
