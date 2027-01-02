package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Paca-AI/paca/apps/cli/internal/acpclient"
)

// testTimeout bounds both this file's message-wait helpers (waitFor and
// friends) and the two end-to-end interrupt tests' own turnRunning polling
// loops. For the latter it must clear runner.go's interruptGracePeriod
// (15s) — Interrupt's own documented worst-case bound for how long an
// uncooperative agent can legitimately take to resolve — plus real headroom
// for a loaded CI runner (these tests spawn actual subprocesses under the
// race detector, on a shared 2-core GitHub Actions runner running every
// other package in this module concurrently). 10s used to be enough because
// the fake agent always answers session/cancel near-instantly, but that
// left zero margin against interruptGracePeriod itself, let alone CI
// slowness — see the "timed out waiting for the interrupted turn to
// finish" flake this replaced.
const testTimeout = 30 * time.Second

// capturedSends is a fake bridge.SendFunc that records every message and
// also fans it out on notify so tests can wait for a specific message
// instead of polling.
type capturedSends struct {
	mu     sync.Mutex
	msgs   []map[string]any
	notify chan map[string]any
}

func newCapturedSends() *capturedSends {
	return &capturedSends{notify: make(chan map[string]any, 256)}
}

func (c *capturedSends) send(_ context.Context, msg map[string]any) error {
	c.mu.Lock()
	c.msgs = append(c.msgs, msg)
	c.mu.Unlock()
	select {
	case c.notify <- msg:
	default:
	}
	return nil
}

func (c *capturedSends) all() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]map[string]any(nil), c.msgs...)
}

func newTestRunner(t *testing.T) (*Runner, *capturedSends) {
	t.Helper()
	sent := newCapturedSends()
	handler := New(t.TempDir(), Config{StateDir: t.TempDir()}, nil)(sent.send)
	r, ok := handler.(*Runner)
	if !ok {
		t.Fatalf("New's handler is not *Runner (got %T)", handler)
	}
	return r, sent
}

func waitFor(t *testing.T, sent *capturedSends, match func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.After(testTimeout)
	for {
		select {
		case msg := <-sent.notify:
			if match(msg) {
				return msg
			}
		case <-deadline:
			t.Fatalf("timed out waiting for a matching message; got %+v", sent.all())
			return nil
		}
	}
}

func waitForStatus(t *testing.T, sent *capturedSends, status string) map[string]any {
	t.Helper()
	return waitFor(t, sent, func(m map[string]any) bool {
		return m["type"] == "turn_status" && m["status"] == status
	})
}

func waitForEventType(t *testing.T, sent *capturedSends, eventType string) map[string]any {
	t.Helper()
	return waitFor(t, sent, func(m map[string]any) bool {
		return m["type"] == "event" && m["event_type"] == eventType
	})
}

// --- Guard-rail tests: no subprocess involved -------------------------------

func TestStartTurnRejectsWhenPreviousTurnStillRunning(t *testing.T) {
	r, sent := newTestRunner(t)
	state := &conversationState{chunks: newChunkBuffer(), turnRunning: true, turnDone: make(chan struct{})}
	r.conversations["conv-1"] = state

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-1",
		"project_id":      "proj-1",
		"message":         "a follow-up message",
	})

	// reportStatus enqueues onto state's own local outbound queue (see
	// ensureOutbound) rather than delivering synchronously, so this waits
	// for the dedicated forwarder goroutine to actually send it.
	waitForStatus(t, sent, "failed")
	msgs := sent.all()
	if len(msgs) != 1 {
		t.Fatalf("got %d messages, want 1: %+v", len(msgs), msgs)
	}
	if r.conversations["conv-1"] != state {
		t.Fatalf("expected the still-running conversation's state to be left untouched")
	}
}

func TestStartTurnReportsFailureForUnresolvableCustomProvider(t *testing.T) {
	r, sent := newTestRunner(t)

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-1",
		"project_id":      "proj-1",
		"message":         "hi",
		"acp_provider":    "custom",
		"acp_command":     []any{},
	})

	// reportStatus enqueues onto state's own local outbound queue (see
	// ensureOutbound) rather than delivering synchronously, so this waits
	// for the dedicated forwarder goroutine to actually send it.
	waitForStatus(t, sent, "failed")
	msgs := sent.all()
	if len(msgs) != 1 {
		t.Fatalf("got %d messages, want 1: %+v", len(msgs), msgs)
	}

	r.mu.Lock()
	_, exists := r.conversations["conv-1"]
	r.mu.Unlock()
	if exists {
		t.Fatalf("expected the conversation state to be removed after a resolve failure")
	}
}

func TestInterruptIsANoOpForUnknownOrIdleConversation(t *testing.T) {
	r, _ := newTestRunner(t)
	r.Interrupt("does-not-exist", false)
	r.Interrupt("", false)

	r.conversations["conv-idle"] = &conversationState{chunks: newChunkBuffer()}
	r.Interrupt("conv-idle", false) // turnRunning is false; must not panic or block
}

// TestHandleUpdateNeverBlocksOnAStalledSend is the core guarantee
// ensureOutbound exists for: handleUpdate runs synchronously on the ACP
// client's own stdout-reading goroutine (see acpclient.Spawn's doc
// comment), so it must return promptly even if delivery to the bridge is
// completely stuck — otherwise a prolonged bridge outage would stall
// draining the ACP subprocess's stdout pipe and could deadlock it.
func TestHandleUpdateNeverBlocksOnAStalledSend(t *testing.T) {
	blockSend := make(chan struct{})
	unblockSend := make(chan struct{})
	r := &Runner{
		workspace: t.TempDir(),
		log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		send: func(ctx context.Context, msg map[string]any) error {
			close(blockSend) // signals the first send actually started
			<-unblockSend    // and now hangs until the test releases it
			return nil
		},
		conversations: make(map[string]*conversationState),
	}
	t.Cleanup(func() { close(unblockSend) })

	state := &conversationState{chunks: newChunkBuffer()}

	done := make(chan struct{})
	go func() {
		defer close(done)
		r.handleUpdate(state, "conv-1", "proj-1", acpclient.Update{
			SessionID: "sess-1",
			Kind:      "tool_call",
			Raw:       json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"tc-1"}`),
		})
	}()

	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("handleUpdate blocked on a stalled send instead of returning promptly")
	}

	// Confirm the send genuinely was attempted (and is genuinely stuck) —
	// otherwise this test would trivially pass for the wrong reason.
	select {
	case <-blockSend:
	case <-time.After(testTimeout):
		t.Fatal("forwardEvents never attempted to send the enqueued update")
	}
}

// --- Usage/cost accounting tests ---------------------------------------

func TestHandleUpdateRecordsUsageCostAndSuppressesEvent(t *testing.T) {
	r, sent := newTestRunner(t)
	state := &conversationState{chunks: newChunkBuffer()}

	r.handleUpdate(state, "conv-1", "proj-1", acpclient.Update{
		SessionID: "sess-1",
		Kind:      "usage_update",
		Raw: json.RawMessage(
			`{"sessionUpdate":"usage_update","used":100,"size":1000,"cost":{"amount":0.0042,"currency":"USD"}}`),
	})

	state.mu.Lock()
	cost := state.turnCostUSD
	state.mu.Unlock()
	if cost == nil || *cost != 0.0042 {
		t.Fatalf("turnCostUSD = %v, want 0.0042", cost)
	}
	// usage_update must never reach the transcript — handleUpdate returns
	// before ever enqueueing anything for it, so this is deterministic, not
	// a race that needs a sleep.
	if msgs := sent.all(); len(msgs) != 0 {
		t.Fatalf("expected usage_update to produce no outbound message, got %+v", msgs)
	}
}

func TestHandleUpdateIgnoresUsageUpdateWithNoCost(t *testing.T) {
	r, _ := newTestRunner(t)
	state := &conversationState{chunks: newChunkBuffer()}

	r.handleUpdate(state, "conv-1", "proj-1", acpclient.Update{
		SessionID: "sess-1",
		Kind:      "usage_update",
		Raw:       json.RawMessage(`{"sessionUpdate":"usage_update","used":100,"size":1000}`),
	})

	state.mu.Lock()
	cost := state.turnCostUSD
	state.mu.Unlock()
	if cost != nil {
		t.Fatalf("turnCostUSD = %v, want nil", cost)
	}
}

func TestEmitTurnUsageIncludesTokensAndCost(t *testing.T) {
	r, sent := newTestRunner(t)
	cost := 0.0042
	state := &conversationState{chunks: newChunkBuffer(), turnCostUSD: &cost}

	r.emitTurnUsage(state, "conv-1", "proj-1", &acpclient.Usage{TotalTokens: 150, InputTokens: 100, OutputTokens: 50})

	msg := waitForEventType(t, sent, "turn_usage")
	if msg["event_source"] != "system" {
		t.Errorf("event_source = %v, want system", msg["event_source"])
	}
	payload, ok := msg["payload"].(json.RawMessage)
	if !ok {
		t.Fatalf("payload is not json.RawMessage: %T", msg["payload"])
	}
	var decoded struct {
		InputTokens  int64   `json:"input_tokens"`
		OutputTokens int64   `json:"output_tokens"`
		TotalTokens  int64   `json:"total_tokens"`
		CostUSD      float64 `json:"cost_usd"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("decoding payload: %v", err)
	}
	if decoded.InputTokens != 100 || decoded.OutputTokens != 50 || decoded.TotalTokens != 150 || decoded.CostUSD != 0.0042 {
		t.Fatalf("unexpected payload: %+v", decoded)
	}
}

func TestEmitTurnUsageIsNoOpWhenNothingReported(t *testing.T) {
	r, sent := newTestRunner(t)
	state := &conversationState{chunks: newChunkBuffer()}

	r.emitTurnUsage(state, "conv-1", "proj-1", nil)

	if msgs := sent.all(); len(msgs) != 0 {
		t.Fatalf("expected no message when neither usage nor cost was reported, got %+v", msgs)
	}
}

func TestChunkBufferAccumulatesAndTakes(t *testing.T) {
	b := newChunkBuffer()
	b.append("agent_message_chunk", "Hello, ")
	b.append("agent_message_chunk", "world.")
	if got := b.take("agent_message_chunk"); got != "Hello, world." {
		t.Fatalf("got %q", got)
	}
	if got := b.take("agent_message_chunk"); got != "" {
		t.Fatalf("expected empty after take, got %q", got)
	}
}

func TestChunkBufferKeepsKindsSeparate(t *testing.T) {
	b := newChunkBuffer()
	b.append("agent_message_chunk", "reply text")
	b.append("agent_thought_chunk", "reasoning text")
	if got := b.take("agent_message_chunk"); got != "reply text" {
		t.Fatalf("got %q", got)
	}
	if got := b.take("agent_thought_chunk"); got != "reasoning text" {
		t.Fatalf("got %q", got)
	}
}

func TestExtractChunkText(t *testing.T) {
	text := extractChunkText(json.RawMessage(
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hi there"}}`))
	if text != "hi there" {
		t.Fatalf("got %q", text)
	}
	nonText := extractChunkText(json.RawMessage(
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"image"}}`))
	if nonText != "" {
		t.Fatalf("expected empty for non-text content, got %q", nonText)
	}
}

func TestStringSlice(t *testing.T) {
	got := stringSlice([]any{"a", "b", 3, "c"})
	want := []string{"a", "b", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if stringSlice(nil) != nil {
		t.Fatalf("expected nil for nil input")
	}
}

// --- End-to-end tests: a real subprocess, re-exec'ing this test binary -----
//
// TestMain intercepts and runs as a scripted fake ACP agent instead of the
// test suite when PACA_ACPCLIENT_FAKE_AGENT=1 is set — the standard
// os/exec "TestHelperProcess" pattern, used here so the runner is exercised
// against a real stdio subprocess (real pipes, real JSON-RPC framing) for
// at least the two scenarios that matter most: a full turn, and one
// interrupted mid-flight.

func TestMain(m *testing.M) {
	if os.Getenv("PACA_ACPCLIENT_FAKE_AGENT") == "1" {
		runFakeACPAgent(os.Getenv("PACA_ACPCLIENT_FAKE_AGENT_BEHAVIOR"))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// recordFakeMethod appends method to the file named by PACA_FAKE_AGENT_LOG
// (if set) so tests can assert which session calls the runner made.
func recordFakeMethod(method string) {
	path := os.Getenv("PACA_FAKE_AGENT_LOG")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.WriteString(method + "\n")
}

// withFakeModes adds the session modes of a Codex-like agent to a session/new or
// session/load result when PACA_FAKE_AGENT_CURRENT_MODE names the current one.
func withFakeModes(result map[string]any) map[string]any {
	if current := os.Getenv("PACA_FAKE_AGENT_CURRENT_MODE"); current != "" {
		result["modes"] = map[string]any{"currentModeId": current, "availableModes": []map[string]any{
			{"id": "read-only"}, {"id": "agent"}, {"id": "agent-full-access"},
		}}
	}
	return result
}

func runFakeACPAgent(behavior string) {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 64*1024), 1<<20)
	var writeMu sync.Mutex
	write := func(v any) {
		b, _ := json.Marshal(v)
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = os.Stdout.Write(append(b, '\n'))
	}
	lateChunkScheduled := false

	for in.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id,omitempty"`
			Method string          `json:"method"`
		}
		if err := json.Unmarshal(in.Bytes(), &msg); err != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			if behavior == "stall_init" {
				continue // never respond, simulating a slow npx cold start
			}
			result := map[string]any{"protocolVersion": 1}
			if behavior == "load" || behavior == "load_fail" || behavior == "permission" {
				result["agentCapabilities"] = map[string]any{"loadSession": true}
			}
			write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID), "result": result})
		case "session/load":
			recordFakeMethod(msg.Method)
			if behavior == "load_fail" {
				write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
					"error": map[string]any{"code": -32602, "message": "unknown session"}})
				continue
			}
			// History replay precedes the response, per the ACP spec.
			write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": "sess-old",
				"update": map[string]any{"sessionUpdate": "agent_message_chunk",
					"content": map[string]any{"type": "text", "text": "REPLAYED"}},
			}})
			write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID), "result": withFakeModes(map[string]any{})})
		case "session/new":
			recordFakeMethod(msg.Method)
			write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
				"result": withFakeModes(map[string]any{"sessionId": "sess-1"})})
		case "session/set_mode":
			var req struct {
				Params struct {
					ModeID string `json:"modeId"`
				} `json:"params"`
			}
			_ = json.Unmarshal(in.Bytes(), &req)
			recordFakeMethod("mode:" + req.Params.ModeID)
			if os.Getenv("PACA_FAKE_AGENT_SET_MODE_FAILS") == "1" {
				write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
					"error": map[string]any{"code": -32603, "message": "no"}})
				continue
			}
			write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID), "result": map[string]any{}})
		case "session/prompt":
			if behavior == "permission" {
				// Ask before acting, then say what the answer was. The outcome is
				// the whole point, so nothing is written until it arrives.
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": "sess-1",
					"update": map[string]any{"sessionUpdate": "agent_message_chunk",
						"content": map[string]any{"type": "text", "text": "Let me clean up."}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "id": 900, "method": "session/request_permission",
					"params": map[string]any{
						"sessionId": "sess-1",
						"toolCall":  map[string]any{"toolCallId": "tc-1", "title": "rm -rf build"},
						"options": []map[string]any{
							{"optionId": "yes", "name": "Allow once", "kind": "allow_once"},
							{"optionId": "no", "name": "Reject", "kind": "reject_once"},
						},
					}})
				var reply struct {
					ID     int `json:"id"`
					Result struct {
						Outcome struct {
							Outcome  string `json:"outcome"`
							OptionID string `json:"optionId"`
						} `json:"outcome"`
					} `json:"result"`
				}
				cancelled := false
				for in.Scan() {
					if strings.Contains(in.Text(), "session/cancel") {
						cancelled = true
					}
					if json.Unmarshal(in.Bytes(), &reply) == nil && reply.ID == 900 {
						break
					}
				}
				stopReason := "end_turn"
				if reply.Result.Outcome.Outcome == "cancelled" {
					if !cancelled {
						// As strict as an agent may be: ACP answers "cancelled"
						// only after session/cancel.
						write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
							"error": map[string]any{"code": -32603, "message": "cancelled out of the blue"}})
						continue
					}
					stopReason = "cancelled"
				}
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": "sess-1",
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{
						"type": "text", "text": "answer=" + reply.Result.Outcome.Outcome + ":" + reply.Result.Outcome.OptionID}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
					"result": map[string]any{"stopReason": stopReason}})
				continue
			}
			if behavior == "cancel" || behavior == "cancel_error" {
				if behavior == "cancel_error" {
					// Emit an unbuffered tool_call update from inside session/prompt
					// so the test can synchronize on it before sending Interrupt,
					// avoiding a race where session/cancel arrives before session/prompt.
					write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
						"sessionId": "sess-1",
						"update":    map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc-cancel", "title": "Working"},
					}})
				}
				// Wait for the client to actually send session/cancel
				// before answering, so the test's Interrupt call is what
				// unblocks Prompt — not a race with an immediate reply.
				for in.Scan() {
					var note struct {
						Method string `json:"method"`
					}
					if json.Unmarshal(in.Bytes(), &note) == nil && note.Method == "session/cancel" {
						break
					}
				}
				if behavior == "cancel_error" {
					write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
						"error": map[string]any{"code": -32800, "message": "request cancelled"}})
					continue
				}
				write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
					"result": map[string]any{"stopReason": "cancelled"}})
				continue
			}
			if behavior == "empty_end_turn" {
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": "sess-1",
					"update": map[string]any{
						"sessionUpdate":     "available_commands_update",
						"availableCommands": []any{},
					},
				}})
				write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
					"result": map[string]any{"stopReason": "end_turn"}})
				continue
			}
			if behavior == "late_chunk" {
				write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
					"result": map[string]any{"stopReason": "end_turn"}})
				go func() {
					time.Sleep(100 * time.Millisecond)
					write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
						"sessionId": "sess-1",
						"update": map[string]any{"sessionUpdate": "agent_message_chunk",
							"content": map[string]any{"type": "text", "text": "LATE_REPLY"}},
					}})
				}()
				continue
			}
			if behavior == "late_chunk_after_finalize" && !lateChunkScheduled {
				lateChunkScheduled = true
				write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
					"result": map[string]any{"stopReason": "end_turn"}})
				go func() {
					time.Sleep(300 * time.Millisecond)
					write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
						"sessionId": "sess-1",
						"update": map[string]any{"sessionUpdate": "agent_message_chunk",
							"content": map[string]any{"type": "text", "text": "LATE_LEAK"}},
					}})
				}()
				continue
			}
			if behavior == "usage" {
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": "sess-1",
					"update": map[string]any{"sessionUpdate": "agent_message_chunk",
						"content": map[string]any{"type": "text", "text": "Done."}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": "sess-1",
					"update": map[string]any{"sessionUpdate": "usage_update", "used": 100, "size": 1000,
						"cost": map[string]any{"amount": 0.0042, "currency": "USD"}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
					"result": map[string]any{"stopReason": "end_turn",
						"usage": map[string]any{"totalTokens": 150, "inputTokens": 100, "outputTokens": 50}}})
				continue
			}
			write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": "sess-1",
				"update":    map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc-1", "title": "Bash: ls"},
			}})
			write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": "sess-1",
				"update": map[string]any{"sessionUpdate": "agent_message_chunk",
					"content": map[string]any{"type": "text", "text": "Done."}},
			}})
			write(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID),
				"result": map[string]any{"stopReason": "end_turn"}})
		}
	}
}

func setFakeAgentEnv(t *testing.T, behavior string) {
	t.Helper()
	t.Setenv("PACA_ACPCLIENT_FAKE_AGENT", "1")
	t.Setenv("PACA_ACPCLIENT_FAKE_AGENT_BEHAVIOR", behavior)
}

func TestEndToEndTurnEmitsEventsAndFinishes(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	setFakeAgentEnv(t, "normal")

	r, sent := newTestRunner(t)
	r.mu.Lock()
	r.conversations["conv-1"] = &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Unlock()

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-1",
		"project_id":      "proj-1",
		"message":         "do something",
	})

	statusMsg := waitForStatus(t, sent, "finished")
	if errMsg, ok := statusMsg["error_message"]; ok && errMsg != "" {
		t.Fatalf("a turn with a chunked reply must not report an error: %v", errMsg)
	}

	var eventTypes []string
	for _, m := range sent.all() {
		if m["type"] == "event" {
			eventTypes = append(eventTypes, m["event_type"].(string))
		}
	}
	want := []string{"user_message", "tool_call", "agent_message_chunk", "turn_end"}
	if !reflect.DeepEqual(eventTypes, want) {
		t.Fatalf("event types = %v, want %v", eventTypes, want)
	}
}

func userMessagePayload(t *testing.T, sent *capturedSends) (map[string]any, bool) {
	t.Helper()
	for _, m := range sent.all() {
		if m["type"] == "event" && m["event_type"] == "user_message" {
			var p map[string]any
			if err := json.Unmarshal(m["payload"].(json.RawMessage), &p); err != nil {
				t.Fatalf("bad user_message payload: %v", err)
			}
			return p, true
		}
	}
	return nil, false
}

func runDisplayMessageTurn(t *testing.T, msg map[string]any) *capturedSends {
	t.Helper()
	setFakeAgentEnv(t, "normal")
	r, sent := newTestRunner(t)
	r.mu.Lock()
	r.conversations["conv-1"] = &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Unlock()
	msg["conversation_id"] = "conv-1"
	msg["project_id"] = "proj-1"
	r.StartTurn(context.Background(), msg)
	waitForStatus(t, sent, "finished")
	return sent
}

func TestUserMessageUsesDisplayMessageAndContextItems(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	items := []any{map[string]any{"type": "task", "id": "t-1", "title": "A task"}}
	sent := runDisplayMessageTurn(t, map[string]any{
		"message":         "/paca wrapped prompt ## Current Project Context",
		"display_message": "what I typed",
		"context_items":   items,
	})
	p, ok := userMessagePayload(t, sent)
	if !ok {
		t.Fatal("no user_message event")
	}
	text := p["content"].(map[string]any)["text"]
	if text != "what I typed" {
		t.Fatalf("user_message text = %q, want the display message", text)
	}
	if !reflect.DeepEqual(p["context_items"], items) {
		t.Fatalf("context_items = %v, want %v", p["context_items"], items)
	}
}

func TestUserMessageFallsBackToMessageWhenDisplayMessageAbsent(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	sent := runDisplayMessageTurn(t, map[string]any{"message": "older server prompt"})
	p, ok := userMessagePayload(t, sent)
	if !ok {
		t.Fatal("no user_message event")
	}
	if text := p["content"].(map[string]any)["text"]; text != "older server prompt" {
		t.Fatalf("user_message text = %q, want the message", text)
	}
}

func TestBlankDisplayMessageRecordsNoUserMessage(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	sent := runDisplayMessageTurn(t, map[string]any{
		"message":         "/paca wrapped prompt for a bare task assignment",
		"display_message": "",
	})
	if _, ok := userMessagePayload(t, sent); ok {
		t.Fatal("a blank display_message must not record the prompt-wrapped message")
	}
}

func TestBlankDisplayMessageStillRecordsContextItems(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	items := []any{map[string]any{"type": "task", "id": "t-1", "title": "A task"}}
	sent := runDisplayMessageTurn(t, map[string]any{
		"message":         "/paca wrapped prompt",
		"display_message": "",
		"context_items":   items,
	})
	p, ok := userMessagePayload(t, sent)
	if !ok {
		t.Fatal("no user_message event")
	}
	if !reflect.DeepEqual(p["context_items"], items) {
		t.Fatalf("context_items = %v, want %v", p["context_items"], items)
	}
}

// TestEndToEndTurnEmitsTurnUsageWithTokensAndCost covers the full pipeline
// this feature adds: a real subprocess reporting both a "usage_update"
// session/update notification (cost) and a session/prompt result usage
// field (tokens) for the same turn, verifying they're combined into one
// "turn_usage" event — the same shape
// services/agent-runner/internal/handler.Handler persists for llm-type
// agents — rather than the usage_update notification leaking into the
// transcript as its own event.
func TestEndToEndTurnEmitsTurnUsageWithTokensAndCost(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	setFakeAgentEnv(t, "usage")

	r, sent := newTestRunner(t)
	r.mu.Lock()
	r.conversations["conv-1"] = &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Unlock()

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-1",
		"project_id":      "proj-1",
		"message":         "do something",
	})

	waitForStatus(t, sent, "finished")

	var eventTypes []string
	for _, m := range sent.all() {
		if m["type"] == "event" {
			eventTypes = append(eventTypes, m["event_type"].(string))
		}
	}
	want := []string{"user_message", "agent_message_chunk", "turn_end", "turn_usage"}
	if !reflect.DeepEqual(eventTypes, want) {
		t.Fatalf("event types = %v, want %v", eventTypes, want)
	}

	var usageMsg map[string]any
	for _, m := range sent.all() {
		if m["type"] == "event" && m["event_type"] == "turn_usage" {
			usageMsg = m
		}
	}
	if usageMsg["event_source"] != "system" {
		t.Errorf("event_source = %v, want system", usageMsg["event_source"])
	}
	payload, ok := usageMsg["payload"].(json.RawMessage)
	if !ok {
		t.Fatalf("payload is not json.RawMessage: %T", usageMsg["payload"])
	}
	var decoded struct {
		InputTokens  int64   `json:"input_tokens"`
		OutputTokens int64   `json:"output_tokens"`
		TotalTokens  int64   `json:"total_tokens"`
		CostUSD      float64 `json:"cost_usd"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("decoding payload: %v", err)
	}
	if decoded.InputTokens != 100 || decoded.OutputTokens != 50 || decoded.TotalTokens != 150 || decoded.CostUSD != 0.0042 {
		t.Fatalf("unexpected payload: %+v", decoded)
	}
}

func TestEndToEndInterruptSuppressesTurnStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	setFakeAgentEnv(t, "cancel")

	r, sent := newTestRunner(t)
	state := &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Lock()
	r.conversations["conv-1"] = state
	r.mu.Unlock()

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-1",
		"project_id":      "proj-1",
		"message":         "do something long-running",
	})

	// Confirms the ACP session actually started (and the fake agent is
	// sitting inside session/prompt) before interrupting it.
	waitForEventType(t, sent, "user_message")

	r.Interrupt("conv-1", false)

	deadline := time.Now().Add(testTimeout)
	for {
		state.mu.Lock()
		running := state.turnRunning
		state.mu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the interrupted turn to finish")
		}
		time.Sleep(10 * time.Millisecond)
	}

	for _, m := range sent.all() {
		if m["type"] == "turn_status" {
			t.Fatalf("expected no turn_status for an interrupted turn, got %+v", m)
		}
	}
}

func TestEndToEndInterruptNonCanceledErrorSuppressesTurnStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}

	for _, tc := range []struct {
		name       string
		pause      bool
		wantStatus string
	}{
		{name: "stop_turn", pause: false, wantStatus: ""},
		{name: "pause_turn", pause: true, wantStatus: "finished"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setFakeAgentEnv(t, "cancel_error")

			r, sent := newTestRunner(t)
			state := &conversationState{
				chunks:      newChunkBuffer(),
				acpProvider: "custom",
				command:     []string{os.Args[0]},
			}
			t.Cleanup(func() {
				state.mu.Lock()
				c := state.client
				state.mu.Unlock()
				if c != nil {
					_ = c.Close()
				}
			})
			r.mu.Lock()
			r.conversations["conv-1"] = state
			r.mu.Unlock()

			r.StartTurn(context.Background(), map[string]any{
				"conversation_id": "conv-1",
				"project_id":      "proj-1",
				"message":         "do something long-running",
			})

			waitForEventType(t, sent, "tool_call")
			r.Interrupt("conv-1", tc.pause)

			deadline := time.Now().Add(testTimeout)
			for {
				state.mu.Lock()
				running := state.turnRunning
				state.mu.Unlock()
				if !running {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("timed out waiting for the interrupted turn to finish")
				}
				time.Sleep(10 * time.Millisecond)
			}

			if tc.wantStatus == "" {
				for _, m := range sent.all() {
					if m["type"] == "turn_status" {
						t.Fatalf("expected no turn_status for stop_turn, got %+v", m)
					}
				}
				return
			}

			waitForStatus(t, sent, tc.wantStatus)
			for _, m := range sent.all() {
				if m["type"] == "turn_status" && m["status"] == "failed" {
					t.Fatalf("expected pause_turn not to report failed, got %+v", m)
				}
			}
		})
	}
}

// TestEndToEndInterruptDuringSessionSetupSuppressesTurnStatus covers the
// other half of Interrupt's two branches: interrupting while state.client
// is still nil (still spawning/initializing) must be just as silent as
// interrupting an in-flight Prompt call above — see Interrupt's own
// "still spawning/initializing" comment. ensureSession's ctx-cancellation
// error needs the same errors.Is(err, context.Canceled) treatment runTurn
// already gives client.Prompt's error.
func TestEndToEndInterruptDuringSessionSetupSuppressesTurnStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	setFakeAgentEnv(t, "stall_init")

	r, sent := newTestRunner(t)
	state := &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Lock()
	r.conversations["conv-1"] = state
	r.mu.Unlock()

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-1",
		"project_id":      "proj-1",
		"message":         "hi",
	})

	// Give the subprocess a moment to actually be spawned and stuck inside
	// Initialize (state.client is still nil at this point) before
	// interrupting — otherwise this could race and hit the client.Prompt
	// path TestEndToEndInterruptSuppressesTurnStatus already covers.
	deadline := time.Now().Add(testTimeout)
	for {
		state.mu.Lock()
		spawning := state.turnRunning && state.client == nil
		state.mu.Unlock()
		if spawning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the turn to be mid session-setup")
		}
		time.Sleep(5 * time.Millisecond)
	}

	r.Interrupt("conv-1", false)

	deadline = time.Now().Add(testTimeout)
	for {
		state.mu.Lock()
		running := state.turnRunning
		state.mu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the interrupted turn to finish")
		}
		time.Sleep(10 * time.Millisecond)
	}

	for _, m := range sent.all() {
		if m["type"] == "turn_status" {
			t.Fatalf("expected no turn_status for an interrupt during session setup, got %+v", m)
		}
	}
}

func waitForTurnEnd(t *testing.T, state *conversationState) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for {
		state.mu.Lock()
		running := state.turnRunning
		state.mu.Unlock()
		if !running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the interrupted turn to finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestEndToEndPauseReportsFinished: unlike a stop, a pause_turn must report
// "finished" once the agent honors session/cancel — the API writes no status for
// a pause, so without this the conversation would stay "running" forever.
func TestEndToEndPauseReportsFinished(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	setFakeAgentEnv(t, "cancel")

	r, sent := newTestRunner(t)
	state := &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Lock()
	r.conversations["conv-1"] = state
	r.mu.Unlock()

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-1",
		"project_id":      "proj-1",
		"message":         "do something long-running",
	})
	waitForEventType(t, sent, "user_message")

	r.Interrupt("conv-1", true)

	msg := waitForStatus(t, sent, "finished")
	if msg["conversation_id"] != "conv-1" {
		t.Fatalf("finished status for %v, want conv-1", msg["conversation_id"])
	}
	if errMsg, ok := msg["error_message"]; ok && errMsg != "" {
		t.Fatalf("unexpected error_message on paused turn: %v", errMsg)
	}
	waitForTurnEnd(t, state)
}

// TestEndToEndPauseDuringSessionSetupReportsFinished: the same, when the pause
// lands while the subprocess is still spawning (Interrupt's client == nil
// branch, which unwinds via context.Canceled).
func TestEndToEndPauseDuringSessionSetupReportsFinished(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	setFakeAgentEnv(t, "stall_init")

	r, sent := newTestRunner(t)
	state := &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Lock()
	r.conversations["conv-1"] = state
	r.mu.Unlock()

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-1",
		"project_id":      "proj-1",
		"message":         "hi",
	})
	deadline := time.Now().Add(testTimeout)
	for {
		state.mu.Lock()
		spawning := state.turnRunning && state.client == nil
		state.mu.Unlock()
		if spawning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the turn to be mid session-setup")
		}
		time.Sleep(5 * time.Millisecond)
	}

	r.Interrupt("conv-1", true)

	waitForStatus(t, sent, "finished")
	waitForTurnEnd(t, state)
}

// TestInterruptStopSupersedesPause: a stop_turn that follows a pause_turn on
// the same turn clears the pending pause, so the turn reports nothing — the
// API already wrote "stopped" and a "finished" would overwrite it.
func TestInterruptStopSupersedesPause(t *testing.T) {
	r, _ := newTestRunner(t)
	state := &conversationState{
		turnRunning: true,
		turnCancel:  func() {},
		turnDone:    make(chan struct{}),
	}
	r.mu.Lock()
	r.conversations["conv-1"] = state
	r.convIndex["conv-1"] = "conv-1"
	r.mu.Unlock()

	r.Interrupt("conv-1", true)
	state.mu.Lock()
	finishRequested := state.finishRequested
	state.mu.Unlock()
	if !finishRequested {
		t.Fatal("pause_turn did not mark the turn as finish-requested")
	}

	r.Interrupt("conv-1", false)
	state.mu.Lock()
	finishRequested = state.finishRequested
	state.mu.Unlock()
	if finishRequested {
		t.Fatal("stop_turn after pause_turn left the turn finish-requested; it would report finished over stopped")
	}
}

func TestHandleUpdateTracksTurnProducedOutput(t *testing.T) {
	r, _ := newTestRunner(t)
	state := &conversationState{chunks: newChunkBuffer()}

	r.handleUpdate(state, "conv-1", "proj-1", acpclient.Update{
		SessionID: "sess-1",
		Kind:      "available_commands_update",
		Raw:       json.RawMessage(`{"sessionUpdate":"available_commands_update","availableCommands":[]}`),
	})
	r.handleUpdate(state, "conv-1", "proj-1", acpclient.Update{
		SessionID: "sess-1",
		Kind:      "usage_update",
		Raw:       json.RawMessage(`{"sessionUpdate":"usage_update","used":10,"size":100}`),
	})
	r.handleUpdate(state, "conv-1", "proj-1", acpclient.Update{
		SessionID: "sess-1",
		Kind:      "agent_message_chunk",
		Raw:       json.RawMessage(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":""}}`),
	})

	state.mu.Lock()
	produced := state.turnProducedOutput
	state.mu.Unlock()
	if produced {
		t.Fatal("metadata updates and empty chunks must not mark turnProducedOutput")
	}

	r.handleUpdate(state, "conv-1", "proj-1", acpclient.Update{
		SessionID: "sess-1",
		Kind:      "agent_message_chunk",
		Raw:       json.RawMessage(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello"}}`),
	})
	state.mu.Lock()
	produced = state.turnProducedOutput
	state.mu.Unlock()
	if !produced {
		t.Fatal("non-empty agent_message_chunk should mark turnProducedOutput")
	}
}

func TestEndToEndEmptyEndTurnReportsErrorMessage(t *testing.T) {
	setFakeAgentEnv(t, "empty_end_turn")
	r, sent := newTestRunner(t)
	// The bounded late-output grace is what keeps an agent that never emits
	// anything from holding the turn open; shorten it so this test doesn't
	// sleep out the production 5s every run.
	r.lateOutputGrace = 50 * time.Millisecond
	t.Cleanup(func() {
		r.mu.Lock()
		for _, state := range r.conversations {
			state.mu.Lock()
			if state.client != nil {
				_ = state.client.Close()
			}
			state.mu.Unlock()
		}
		r.mu.Unlock()
	})
	r.mu.Lock()
	r.conversations["conv-empty"] = &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Unlock()

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-empty",
		"project_id":      "proj-1",
		"message":         "hello",
	})

	statusMsg := waitForStatus(t, sent, "finished")
	errMsg, _ := statusMsg["error_message"].(string)
	if errMsg == "" {
		t.Fatalf("expected non-empty error_message when turn finishes with no output, got %+v", statusMsg)
	}
}

// closeConversationClients makes sure every subprocess a test spawned is
// reaped when the test ends, so a slow fake agent can't leak into the next
// test binary run.
func closeConversationClients(t *testing.T, r *Runner) {
	t.Helper()
	t.Cleanup(func() {
		r.mu.Lock()
		for _, state := range r.conversations {
			state.mu.Lock()
			if state.client != nil {
				_ = state.client.Close()
			}
			state.mu.Unlock()
		}
		r.mu.Unlock()
	})
}

// TestAwaitLateOutputPreservesLateChunk covers the per-turn wait that makes
// a post-end_turn chunk land on the turn that asked for it instead of the
// next one.
func TestAwaitLateOutputPreservesLateChunk(t *testing.T) {
	r, _ := newTestRunner(t)
	r.lateOutputGrace = time.Second
	state := &conversationState{
		chunks:       newChunkBuffer(),
		turnOutputCh: make(chan struct{}, 1),
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		r.handleUpdate(state, "conv-1", "proj-1", acpclient.Update{
			SessionID: "sess-1",
			Kind:      "agent_message_chunk",
			Raw:       json.RawMessage(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"late reply"}}`),
		})
	}()

	if !r.awaitLateOutput(context.Background(), state) {
		t.Fatal("expected awaitLateOutput to observe the late chunk")
	}
	if got := state.chunks.take("agent_message_chunk"); got != "late reply" {
		t.Fatalf("buffered late text = %q, want %q", got, "late reply")
	}
}

// TestAwaitLateOutputTimesOutWithoutOutput proves the grace is bounded: an
// agent that never emits a chunk must not hold the turn open forever.
func TestAwaitLateOutputTimesOutWithoutOutput(t *testing.T) {
	r := &Runner{lateOutputGrace: 30 * time.Millisecond}
	state := &conversationState{
		chunks:       newChunkBuffer(),
		turnOutputCh: make(chan struct{}, 1),
	}

	start := time.Now()
	if r.awaitLateOutput(context.Background(), state) {
		t.Fatal("expected no output before the grace expired")
	}
	if elapsed := time.Since(start); elapsed < 30*time.Millisecond {
		t.Fatalf("returned after %v, before the configured grace", elapsed)
	}
}

// TestAwaitLateOutputStopsOnInterrupt proves a stop/pause is honored during
// the late-output grace instead of sleeping the grace out and then reporting
// a status over the one the API already wrote.
func TestAwaitLateOutputStopsOnInterrupt(t *testing.T) {
	r := &Runner{lateOutputGrace: 5 * time.Second}
	interruptCh := make(chan struct{})
	state := &conversationState{
		chunks:          newChunkBuffer(),
		turnOutputCh:    make(chan struct{}, 1),
		turnInterruptCh: interruptCh,
	}

	go func() {
		time.Sleep(20 * time.Millisecond)
		close(interruptCh)
	}()

	start := time.Now()
	if r.awaitLateOutput(context.Background(), state) {
		t.Fatal("expected no output before the interrupt")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("waited %v despite an interrupt, want prompt return", elapsed)
	}
	if !state.turnInterrupted() {
		t.Fatal("expected turnInterrupted to report the interrupt")
	}
}

func TestTurnInterruptedIsFalseWithoutInterrupt(t *testing.T) {
	state := &conversationState{turnInterruptCh: make(chan struct{})}
	if state.turnInterrupted() {
		t.Fatal("a fresh turn channel must not report an interrupt")
	}
}

// TestHandleUpdateDropsUpdatesAfterTurnFinalized covers the other half of
// the empty-turn path: once finalizeTurn has flushed and closed the turn, a
// chunk or tool call arriving afterwards belongs to that closed transcript
// and must not be buffered/emitted as the next turn's output.
func TestHandleUpdateDropsUpdatesAfterTurnFinalized(t *testing.T) {
	r, sent := newTestRunner(t)
	state := &conversationState{chunks: newChunkBuffer(), turnFinalized: true}

	r.handleUpdate(state, "conv-1", "proj-1", acpclient.Update{
		SessionID: "sess-1",
		Kind:      "agent_message_chunk",
		Raw:       json.RawMessage(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"late"}}`),
	})
	r.handleUpdate(state, "conv-1", "proj-1", acpclient.Update{
		SessionID: "sess-1",
		Kind:      "tool_call",
		Raw:       json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"tc-late","title":"late"}`),
	})

	if got := state.chunks.take("agent_message_chunk"); got != "" {
		t.Fatalf("late chunk was buffered after finalization: %q", got)
	}
	state.mu.Lock()
	produced := state.turnProducedOutput
	state.mu.Unlock()
	if produced {
		t.Fatal("late update marked a finalized turn as having produced output")
	}
	if msgs := sent.all(); len(msgs) != 0 {
		t.Fatalf("late update was emitted after finalization: %+v", msgs)
	}
}

// TestEndToEndLateChunkAfterEndTurnIsPreserved is the #835 regression: the
// fake agent answers session/prompt with stopReason end_turn and only then
// emits its assistant chunk, the ordering OpenCode 2.x produces. The reply
// must still be persisted on that turn, with no error status.
func TestEndToEndLateChunkAfterEndTurnIsPreserved(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	setFakeAgentEnv(t, "late_chunk")

	r, sent := newTestRunner(t)
	r.lateOutputGrace = 2 * time.Second
	closeConversationClients(t, r)
	state := &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Lock()
	r.conversations["conv-late"] = state
	r.mu.Unlock()

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-late",
		"project_id":      "proj-1",
		"message":         "reply with a marker",
	})

	statusMsg := waitForStatus(t, sent, "finished")
	if errMsg, _ := statusMsg["error_message"].(string); errMsg != "" {
		t.Fatalf("late reply must not be reported as an empty turn: %v", errMsg)
	}

	var chunks []string
	chunkIndex, turnEndIndex := -1, -1
	for i, m := range sent.all() {
		if m["type"] != "event" {
			continue
		}
		switch m["event_type"] {
		case "agent_message_chunk":
			var p struct {
				Content struct {
					Text string `json:"text"`
				} `json:"content"`
			}
			if err := json.Unmarshal(m["payload"].(json.RawMessage), &p); err != nil {
				t.Fatalf("bad agent_message_chunk payload: %v", err)
			}
			chunks = append(chunks, p.Content.Text)
			chunkIndex = i
		case "turn_end":
			turnEndIndex = i
		}
	}
	if want := []string{"LATE_REPLY"}; !reflect.DeepEqual(chunks, want) {
		t.Fatalf("agent chunks = %v, want %v", chunks, want)
	}
	if chunkIndex < 0 || turnEndIndex < 0 || chunkIndex > turnEndIndex {
		t.Fatalf("late chunk must be flushed before turn_end (chunk=%d turn_end=%d)", chunkIndex, turnEndIndex)
	}
	waitForTurnEnd(t, state)
}

// TestEndToEndLateChunkAfterFinalizeIsNotLeakedIntoNextTurn covers an agent
// that answers end_turn and emits its chunk only after the bounded grace has
// already closed the turn. The turn reports the explicit empty-reply error,
// and the stale chunk must not appear in the following turn.
func TestEndToEndLateChunkAfterFinalizeIsNotLeakedIntoNextTurn(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	setFakeAgentEnv(t, "late_chunk_after_finalize")

	r, sent := newTestRunner(t)
	r.lateOutputGrace = 50 * time.Millisecond
	closeConversationClients(t, r)
	state := &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Lock()
	r.conversations["conv-follow-up"] = state
	r.mu.Unlock()

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-follow-up",
		"project_id":      "proj-1",
		"message":         "first message",
	})
	firstStatus := waitForStatus(t, sent, "finished")
	if errMsg, _ := firstStatus["error_message"].(string); errMsg == "" {
		t.Fatalf("expected the empty turn to report an error, got %+v", firstStatus)
	}

	// Wait past the fake agent's delayed chunk before starting the next turn,
	// so the chunk definitely arrives while the first turn is closed.
	time.Sleep(500 * time.Millisecond)

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-follow-up",
		"project_id":      "proj-1",
		"message":         "second message",
	})
	secondStatus := waitForStatus(t, sent, "finished")
	if errMsg, _ := secondStatus["error_message"].(string); errMsg != "" {
		t.Fatalf("second turn must finish normally: %v", errMsg)
	}

	var chunks []string
	for _, m := range sent.all() {
		if m["type"] != "event" || m["event_type"] != "agent_message_chunk" {
			continue
		}
		var p struct {
			Content struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(m["payload"].(json.RawMessage), &p); err != nil {
			t.Fatalf("bad agent_message_chunk payload: %v", err)
		}
		chunks = append(chunks, p.Content.Text)
	}
	if want := []string{"Done."}; !reflect.DeepEqual(chunks, want) {
		t.Fatalf("agent chunks = %v, want only the second turn's reply %v", chunks, want)
	}
	waitForTurnEnd(t, state)
}

// TestEndToEndPauseDuringLateOutputGraceReportsFinished covers the pause
// race pullfrog pointed out on the first revision: session/prompt has already
// returned and the turn is waiting out the late-output grace, so
// session/cancel can no longer produce stopReason cancelled. The pause must
// still end the wait promptly and report plain "finished", not the
// empty-reply error.
func TestEndToEndPauseDuringLateOutputGraceReportsFinished(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	setFakeAgentEnv(t, "empty_end_turn")

	r, sent := newTestRunner(t)
	r.lateOutputGrace = 5 * time.Second
	closeConversationClients(t, r)
	state := &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Lock()
	r.conversations["conv-pause-grace"] = state
	r.mu.Unlock()

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-pause-grace",
		"project_id":      "proj-1",
		"message":         "hello",
	})
	// available_commands_update is the fake agent's last frame before it
	// answers session/prompt, so once it arrives the prompt response (and the
	// grace wait) follows immediately.
	waitForEventType(t, sent, "available_commands_update")
	time.Sleep(50 * time.Millisecond)

	start := time.Now()
	r.Interrupt("conv-pause-grace", true)

	statusMsg := waitForStatus(t, sent, "finished")
	if errMsg, _ := statusMsg["error_message"].(string); errMsg != "" {
		t.Fatalf("pause during the grace must not report the empty-reply error: %v", errMsg)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("pause took %v to end a turn waiting on the 5s grace", elapsed)
	}
	waitForTurnEnd(t, state)
}

// TestEndToEndStopDuringLateOutputGraceReportsNoStatus is the stop-side of
// the same race: the API already wrote "stopped", so the bridge must not
// send a "finished" status after the interrupted grace returns.
func TestEndToEndStopDuringLateOutputGraceReportsNoStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	setFakeAgentEnv(t, "empty_end_turn")

	r, sent := newTestRunner(t)
	r.lateOutputGrace = 5 * time.Second
	closeConversationClients(t, r)
	state := &conversationState{
		chunks:      newChunkBuffer(),
		acpProvider: "custom",
		command:     []string{os.Args[0]},
	}
	r.mu.Lock()
	r.conversations["conv-stop-grace"] = state
	r.mu.Unlock()

	r.StartTurn(context.Background(), map[string]any{
		"conversation_id": "conv-stop-grace",
		"project_id":      "proj-1",
		"message":         "hello",
	})
	waitForEventType(t, sent, "available_commands_update")
	time.Sleep(50 * time.Millisecond)

	r.Interrupt("conv-stop-grace", false)
	waitForTurnEnd(t, state)
	// Let the outbound forwarder drain anything the turn did enqueue.
	time.Sleep(50 * time.Millisecond)

	for _, m := range sent.all() {
		if m["type"] == "turn_status" {
			t.Fatalf("stop during the grace must not report a turn_status: %+v", m)
		}
	}
}

func TestSelectAuthMethod(t *testing.T) {
	methods := []acpclient.AuthMethod{
		{ID: "env-key", Name: "API key", Type: "env"},
		{ID: "browser-login", Name: "Browser login", Type: "agent"},
	}

	tests := []struct {
		name    string
		methods []acpclient.AuthMethod
		want    string
		wantID  string
	}{
		{name: "no methods", methods: nil},
		{name: "single method is automatic", methods: methods[:1], wantID: "env-key"},
		{name: "several methods are ambiguous", methods: methods},
		{name: "configured method wins", methods: methods, want: "browser-login", wantID: "browser-login"},
		{name: "configured method must be advertised", methods: methods, want: "missing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := selectAuthMethod(tt.methods, tt.want)
			if tt.wantID == "" {
				if ok {
					t.Fatalf("selectAuthMethod(%v, %q) = %+v, true; want false", tt.methods, tt.want, got)
				}
				return
			}
			if !ok || got.ID != tt.wantID {
				t.Fatalf("selectAuthMethod(%v, %q) = %+v, %v; want id %q, true", tt.methods, tt.want, got, ok, tt.wantID)
			}
		})
	}
}
