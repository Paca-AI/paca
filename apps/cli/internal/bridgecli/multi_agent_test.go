package bridgecli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Paca-AI/paca/apps/cli/internal/runner"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type helloFrame struct {
	Type    string `json:"type"`
	AgentID string `json:"agent_id"`
	Token   string `json:"token"`
}

func TestMultiAgentBridgeReconnectsIndependently(t *testing.T) {
	connections := make(chan *websocket.Conn, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/agent-bridge/ws" {
			http.NotFound(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err == nil {
			connections <- conn
		}
	}))
	t.Cleanup(server.Close)

	path, source := configFixture(t, server.URL)
	writeConfig(t, path, source)
	config, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	done := make(chan int, 1)
	settings := runner.Config{Scope: runner.ScopeAgent, StateDir: t.TempDir()}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- runBridges(ctx, config, "test", settings, log, signInFor(noSignIn{}, config.server, nil, false))
	}()

	active := make(map[string]*websocket.Conn)
	for range config.agents {
		conn, hello := receiveHello(t, ctx, connections)
		if _, exists := active[hello.AgentID]; exists {
			t.Fatalf("duplicate connection from %s", hello.AgentID)
		}
		active[hello.AgentID] = conn
		acknowledge(t, ctx, conn)
	}
	if active[agentA] == nil || active[agentB] == nil {
		t.Fatal("both configured agents must connect")
	}

	_ = active[agentA].CloseNow()
	reconnected, hello := receiveHello(t, ctx, connections)
	if hello.AgentID != agentA {
		t.Fatalf("reconnected agent = %q, want %q", hello.AgentID, agentA)
	}

	// Keep A's reconnect waiting for its acknowledgement while B completes
	// a turn. Both then receive the same conversation id to catch shared
	// runner state or output routed over the wrong client's outbox.
	assertWorkspaceTurn(t, ctx, active[agentB], source.Agents[1].Workspace)
	acknowledge(t, ctx, reconnected)
	assertWorkspaceTurn(t, ctx, reconnected, source.Agents[0].Workspace)

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("bridge shutdown status = %d, want 0", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the bridge did not stop both clients")
	}
}

func receiveHello(t *testing.T, ctx context.Context, connections <-chan *websocket.Conn) (*websocket.Conn, helloFrame) {
	t.Helper()
	var conn *websocket.Conn
	select {
	case conn = <-connections:
	case <-ctx.Done():
		t.Fatal("timed out waiting for a bridge connection")
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	var hello helloFrame
	if err := wsjson.Read(ctx, conn, &hello); err != nil {
		t.Fatal(err)
	}
	if hello.Type != "hello" || hello.Token != "test-token-"+hello.AgentID {
		t.Fatalf("unexpected handshake or agent token for %q", hello.AgentID)
	}
	return conn, hello
}

func acknowledge(t *testing.T, ctx context.Context, conn *websocket.Conn) {
	t.Helper()
	if err := wsjson.Write(ctx, conn, map[string]string{"type": "hello_ack"}); err != nil {
		t.Fatal(err)
	}
}

func assertWorkspaceTurn(t *testing.T, ctx context.Context, conn *websocket.Conn, workspace string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	err = wsjson.Write(ctx, conn, map[string]any{
		"type": "start_turn", "conversation_id": "same-conversation",
		"project_id": "test-project", "message": "Report the workspace.",
		"acp_provider": "custom", "acp_command": []string{executable, "-test.run=^TestWorkspaceACP$", "--", "fake-acp"},
	})
	if err != nil {
		t.Fatal(err)
	}

	got := ""
	for {
		var frame struct {
			Type      string `json:"type"`
			EventType string `json:"event_type"`
			Status    string `json:"status"`
			Error     string `json:"error_message"`
			Payload   struct {
				Content struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"payload"`
		}
		if err := wsjson.Read(ctx, conn, &frame); err != nil {
			t.Fatal(err)
		}
		if frame.EventType == "agent_message_chunk" {
			got += frame.Payload.Content.Text
		}
		if frame.Type == "turn_status" {
			if frame.Status != "finished" || frame.Error != "" || got != workspace {
				t.Fatalf("turn status=%q error=%q workspace=%q, want workspace %q", frame.Status, frame.Error, got, workspace)
			}
			return
		}
	}
}

// TestWorkspaceACP is re-executed as a fake ACP subprocess by the bridge test.
func TestWorkspaceACP(t *testing.T) {
	if os.Args[len(os.Args)-1] != "fake-acp" {
		return
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dec, enc := json.NewDecoder(bufio.NewReader(os.Stdin)), json.NewEncoder(os.Stdout)
	for {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := dec.Decode(&request); err != nil {
			t.Fatal(err)
		}
		result := map[string]any{}
		switch request.Method {
		case "initialize":
			result["protocolVersion"] = 1
		case "session/new":
			result["sessionId"] = "session-1"
		case "session/prompt":
			if err := enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "session-1",
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]string{"type": "text", "text": filepath.Base(cwd)},
					},
				},
			}); err != nil {
				t.Fatal(err)
			}
			result["stopReason"] = "end_turn"
		default:
			t.Fatalf("unexpected ACP request %q", request.Method)
		}
		if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result}); err != nil {
			t.Fatal(err)
		}
		if request.Method == "session/prompt" {
			return
		}
	}
}
