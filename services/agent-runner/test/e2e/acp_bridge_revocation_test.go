package e2e_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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

// TestACPBridgeIsDroppedWhenItsCredentialIsRevoked covers the case where
// services/api cannot reach the disconnect endpoint: the bridge connection
// still has to go once its sign-in or token is taken back in the database.
func TestACPBridgeIsDroppedWhenItsCredentialIsRevoked(t *testing.T) {
	env := newE2EEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	agentID, _ := seedACPAgentAndConversation(t, env)

	server := &acpbridge.Server{
		Registry:        acpbridge.New(env.redisClient, messaging.NewPublisher(env.redisClient), log),
		AgentRepo:       postgres.NewAgentRepository(env.db),
		ConvRepo:        postgres.NewConversationRepository(env.db),
		InternalToken:   acpDispatchInternalToken,
		RecheckInterval: 50 * time.Millisecond,
		Log:             log,
	}
	httpSrv := httptest.NewServer(server.Routes())
	t.Cleanup(httpSrv.Close)

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := env.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	grant := seedAgentGrants(t, env, agentID)
	ticket := func(grantID string) string { return bridgeTicket(agentID, grantID) }
	connect := func(credential, value string) (*websocket.Conn, map[string]string, error) {
		t.Helper()
		conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(httpSrv.URL, "http")+"/agent-bridge/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		if err := wsjson.Write(ctx, conn, map[string]string{"type": "hello", "agent_id": agentID.String(), credential: value}); err != nil {
			t.Fatalf("hello: %v", err)
		}
		var ack map[string]string
		err = wsjson.Read(ctx, conn, &ack)
		return conn, ack, err
	}
	wantClosed := func(conn *websocket.Conn) {
		t.Helper()
		readCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		_, _, err := conn.Read(readCtx)
		if status := websocket.CloseStatus(err); status != 4401 {
			t.Fatalf("close status = %d, want 4401 (err=%v)", status, err)
		}
	}
	// stays reads nothing for several rechecks, then expects a ping answered.
	stays := func(conn *websocket.Conn) {
		t.Helper()
		time.Sleep(300 * time.Millisecond)
		var pong map[string]string
		if err := wsjson.Write(ctx, conn, map[string]string{"type": "ping"}); err != nil {
			t.Fatalf("ping: %v", err)
		}
		if err := wsjson.Read(ctx, conn, &pong); err != nil || pong["type"] != "pong" {
			t.Fatalf("got (%v, %v), want a pong", pong, err)
		}
	}

	// A signed-in agent: only its own grant keeps the connection.
	grant("grant-a")
	grant("grant-b")
	conn, ack, err := connect("ticket", ticket("grant-a"))
	if err != nil || ack["type"] != "hello_ack" {
		t.Fatalf("got (%v, %v), want hello_ack", ack, err)
	}
	stays(conn)
	exec(`DELETE FROM oauth_tokens WHERE request_id = 'grant-a'`)
	wantClosed(conn)
	// A ticket signed just before the revocation does not open a new one.
	if _, ack, err := connect("ticket", ticket("grant-a")); websocket.CloseStatus(err) != 4401 {
		t.Fatalf("got (%v, %v), want the ticket refused", ack, err)
	}

	// A bridge token: replacing it drops the connection it opened.
	conn, ack, err = connect("token", acpDispatchBridgeToken)
	if err != nil || ack["type"] != "hello_ack" {
		t.Fatalf("got (%v, %v), want hello_ack", ack, err)
	}
	stays(conn)
	exec(`UPDATE agents SET acp_bridge_token_hash = $1 WHERE id = $2`, "replaced", agentID)
	wantClosed(conn)
}

// seedAgentGrants makes a user who approved sign-ins of the agent, and returns
// how to add one: the rows services/api stores for it.
func seedAgentGrants(t *testing.T, env *e2eEnv, agentID uuid.UUID) func(grantID string) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := env.db.ExecContext(context.Background(), query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	approver, client := uuid.New(), "client-"+uuid.NewString()
	exec(`INSERT INTO accounts (id, kind, name) VALUES ($1, 'user', 'Approver')`, approver)
	exec(`INSERT INTO users (id, username, password_hash) VALUES ($1, $2, '')`, approver, "approver-"+approver.String()[:8])
	exec(`INSERT INTO oauth_clients (id, name, redirect_uris, grant_types, response_types, scopes, token_endpoint_auth_method)
		VALUES ($1, 'Paca bridge', '{}', '{}', '{}', '{}', 'none')`, client)
	return func(grantID string) {
		t.Helper()
		exec(`INSERT INTO oauth_tokens (kind, signature, request_id, client_id, account_id, granted_by, requested_at,
				expires_at, scopes, granted_scopes, audience, granted_audience, form_data, session_data)
			VALUES ('refresh_token', $1, $2, $3, $4, $5, now(), now() + interval '1 hour',
				'{agent}', '{agent}', '{}', '{}', '{}', '{}')`, uuid.NewString(), grantID, client, agentID, approver)
	}
}

// bridgeTicket signs a ticket the way services/api does.
func bridgeTicket(agentID uuid.UUID, grantID string) string {
	payload := "bridge|" + agentID.String() + "|" + strconv.FormatInt(time.Now().Add(time.Minute).Unix(), 10) + "|" + grantID + "|" + uuid.NewString()
	return signTicket(payload)
}

func signTicket(payload string) string {
	mac := hmac.New(sha256.New, []byte(acpDispatchInternalToken))
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload + "|" + hex.EncodeToString(mac.Sum(nil))))
}
