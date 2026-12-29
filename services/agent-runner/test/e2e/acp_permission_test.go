package e2e_test

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/acpbridge"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/handler"
	"github.com/Paca-AI/agent-runner/internal/messaging"
	"github.com/Paca-AI/agent-runner/internal/registry"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
)

// permissionBridge connects a fake bridge daemon that says hello as given, and
// returns how to send and receive its messages.
func permissionBridge(t *testing.T, url string, hello map[string]any) (send func(map[string]any), receive func() map[string]any, hangUp func()) {
	t.Helper()
	ctx := context.Background()
	conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http")+"/agent-bridge/ws", nil)
	if err != nil {
		t.Fatalf("dial bridge ws: %v", err)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	send = func(msg map[string]any) {
		t.Helper()
		if err := wsjson.Write(ctx, conn, msg); err != nil {
			t.Fatalf("send %v: %v", msg["type"], err)
		}
	}
	receive = func() map[string]any {
		t.Helper()
		readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var msg map[string]any
		if err := wsjson.Read(readCtx, conn, &msg); err != nil {
			t.Fatalf("read from bridge: %v", err)
		}
		return msg
	}
	send(hello)
	if ack := receive(); ack["type"] != "hello_ack" {
		t.Fatalf("got %v, want hello_ack", ack)
	}
	return send, receive, func() { _ = conn.CloseNow() }
}

// TestACPPermissionRequest covers an agent with auto-approve off: a bridge that
// cannot ask gets no turn, and with one that can, a request keeps the turn alive
// until a person's answer reached the bridge, however long that takes and
// whether or not the bridge is connected all the time.
func TestACPPermissionRequest(t *testing.T) {
	t.Parallel() // waits out the shortest watchdog, a minute
	env := newE2EEnv(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	agentID, convID := seedACPAgentAndConversation(t, env)
	if _, err := env.db.ExecContext(ctx, `UPDATE agents SET acp_auto_approve = false WHERE id = $1`, agentID); err != nil {
		t.Fatal(err)
	}

	publisher := messaging.NewPublisher(env.redisClient)
	convRepo := postgres.NewConversationRepository(env.db)
	agentRepo := postgres.NewAgentRepository(env.db)
	acpRegistry := acpbridge.New(env.redisClient, publisher, log)
	srv := httptest.NewServer((&acpbridge.Server{
		Registry: acpRegistry, AgentRepo: agentRepo, ConvRepo: convRepo, Publisher: publisher,
		InternalToken: acpDispatchInternalToken, Log: log,
	}).Routes())
	t.Cleanup(srv.Close)
	dispatcher := &acpbridge.Dispatcher{Registry: acpRegistry, ConvRepo: convRepo, Publisher: publisher, Log: log}
	cfg, err := agentRepo.FindACPByID(ctx, agentID)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ACPAutoApprove {
		t.Fatal("the agent's setting was not read")
	}
	trigger := agent.Trigger{
		ConversationID: convID, ProjectID: env.projectID, AgentID: agentID,
		Message: "clean up", TriggerType: agent.TriggerChatMessage,
	}
	hello := map[string]any{"type": "hello", "agent_id": agentID.String(), "token": acpDispatchBridgeToken}

	// A bridge from before the feature would approve everything.
	permissionBridge(t, srv.URL, hello)
	if err := dispatcher.DispatchTrigger(ctx, trigger, cfg); err != nil {
		t.Fatal(err)
	}
	if err := waitForStatus(ctx, env.db, convID, "failed"); err != nil {
		t.Fatal(err)
	}
	var message string
	if err := env.db.GetContext(ctx, &message, `SELECT error_message FROM agent_conversations WHERE id = $1`, convID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(message, "Update the paca command line") {
		t.Fatalf("error_message = %q, want it to say what to do", message)
	}

	hello["capabilities"] = []string{"permission_requests"}
	send, receive, hangUp := permissionBridge(t, srv.URL, hello)
	dispatched := time.Now()
	if err := dispatcher.DispatchTrigger(ctx, trigger, cfg); err != nil {
		t.Fatal(err)
	}
	if turn := receive(); turn["type"] != "start_turn" || turn["acp_auto_approve"] != false {
		t.Fatalf("got %v, want a start_turn with acp_auto_approve false", turn)
	}
	if dispatcher.AwaitingAnswer(ctx, convID) {
		t.Fatal("waiting for an answer before anything was asked")
	}

	event := func(eventType string, payload map[string]any) {
		t.Helper()
		send(map[string]any{
			"type": "event", "conversation_id": convID.String(), "event_type": eventType, "event_source": "agent", "payload": payload,
		})
	}
	ask := func(id string) {
		t.Helper()
		event("permission_request", map[string]any{"requestId": id, "options": []map[string]any{{"optionId": "yes"}, {"optionId": "no"}}})
	}
	awaiting := func() bool { return dispatcher.AwaitingAnswer(ctx, convID) }

	// What a crashed bridge left open is over once the conversation goes on.
	ask(uuid.NewString())
	eventually(t, "the open request", awaiting)
	event("user_message", map[string]any{"content": map[string]any{"type": "text", "text": "go on"}})
	eventually(t, "the old request to be over", func() bool { return !awaiting() })

	requestID, other := uuid.NewString(), uuid.NewString()
	ask(requestID)
	ask(other)
	eventually(t, "the open request", awaiting)

	// The agent's timeout, a minute, passes while the person's laptop is closed.
	hangUp()
	time.Sleep(time.Until(dispatched.Add(time.Minute + 5*time.Second)))
	if status, err := conversationStatus(ctx, env.db, convID); err != nil || status != "running" {
		t.Fatalf("status after the timeout = %q, %v; want running, a person can still answer", status, err)
	}
	send, receive, _ = permissionBridge(t, srv.URL, hello)

	// As long as an answer takes, the row must not look orphaned afterwards.
	if _, err := env.db.ExecContext(ctx, `UPDATE agent_conversations SET updated_at = now() - interval '3 days' WHERE id = $1`, convID); err != nil {
		t.Fatal(err)
	}
	h := &handler.Handler{ConvRepo: convRepo, ACPRegistry: acpRegistry, InFlight: registry.New(), Log: log}
	if err := h.HandleControl(ctx, messaging.Control{
		Type: messaging.ControlPermissionAnswer, ConversationID: convID, ProjectID: env.projectID,
		Answer: messaging.PermissionAnswer{RequestID: requestID, OptionID: "no", AnsweredBy: "member-1"},
	}); err != nil {
		t.Fatal(err)
	}
	answer := receive()
	for key, want := range map[string]any{
		"type": "permission_answer", "conversation_id": convID.String(), "request_id": requestID,
		"option_id": "no", "answered_by": "member-1",
	} {
		if answer[key] != want {
			t.Errorf("%s = %v, want %v", key, answer[key], want)
		}
	}
	event("permission_resolved", map[string]any{"requestId": requestID, "outcome": "selected", "optionId": "no"})
	eventually(t, "a fresh updated_at", func() bool {
		var fresh bool
		err := env.db.GetContext(ctx, &fresh, `SELECT updated_at > now() - interval '1 minute' FROM agent_conversations WHERE id = $1`, convID)
		return err == nil && fresh
	})
	if !awaiting() {
		t.Error("answering one request hid the one that is still open")
	}

	// A running conversation is left alone. One that was stopped while the
	// bridge was away gets its stop with the next ping.
	send(map[string]any{"type": "ping", "waiting": []string{convID.String()}})
	if msg := receive(); msg["type"] != "pong" {
		t.Fatalf("got %v, want pong", msg)
	}
	if err := convRepo.UpdateStatus(ctx, convID, "stopped", nil); err != nil {
		t.Fatal(err)
	}
	send(map[string]any{"type": "ping", "waiting": []string{"not an id", convID.String()}})
	if msg := receive(); msg["type"] != "pong" {
		t.Fatalf("got %v, want pong and nothing before it", msg)
	}
	if msg := receive(); msg["type"] != "stop_turn" || msg["conversation_id"] != convID.String() {
		t.Fatalf("got %v, want the stop that was missed", msg)
	}

	event("permission_resolved", map[string]any{"requestId": other, "outcome": "cancelled"})
	if err := convRepo.UpdateStatus(ctx, convID, "running", nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the last request to close", func() bool { return !awaiting() })
	if waited, _, err := convRepo.PermissionWait(ctx, convID, dispatched); err != nil || waited < 2*time.Minute || waited > 5*time.Minute {
		t.Errorf("waited %v, %v; want both requests' time", waited, err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}
