package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/chatsandbox"
	"github.com/Paca-AI/agent-runner/internal/executor"
	"github.com/Paca-AI/agent-runner/internal/registry"
)

func TestRunConversationHeartbeat_TouchesUntilCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	touched := make(chan struct{}, 1)
	loopErr := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runConversationHeartbeat(ctx, 5*time.Millisecond, func(context.Context) error {
			calls.Add(1)
			select {
			case touched <- struct{}{}:
			default:
			}
			return context.Canceled
		}, func(err error) {
			select {
			case loopErr <- err:
			default:
			}
		})
	}()
	select {
	case <-touched:
	case <-time.After(time.Second):
		t.Fatal("heartbeat never touched the conversation")
	}
	select {
	case <-loopErr:
	case <-time.After(time.Second):
		t.Fatal("heartbeat error callback was not invoked")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("heartbeat loop did not stop after cancellation")
	}
	stoppedAt := calls.Load()
	time.Sleep(20 * time.Millisecond)
	if got := calls.Load(); got != stoppedAt {
		t.Fatalf("heartbeat touched %d more times after cancellation", got-stoppedAt)
	}
}

// TestResumeLock_ClosesTheHandleVsTeardownRace is a regression test for the
// race flagged in review between Handle's "Register with InFlight, then
// read the paused sandbox via ChatSandboxes.Get" sequence and
// TeardownPausedChatSandbox's "check InFlight.IsRegistered, then
// ChatSandboxes.Pop" sequence.
//
// Both sequences are individually check-then-act: without resumeLock making
// them mutually exclusive per conversation_id, a teardown call (from a
// concurrent "agent.stop" control message or the idle reaper — neither
// gated by messaging.Consumer's per-conversation trigger lock, which only
// serializes trigger-vs-trigger, not trigger-vs-control) could observe
// IsRegistered==false *before* a resuming Handle call's own Register runs,
// decide to proceed, and then Pop (and the caller then tears down) the very
// sandbox Handle's Get concurrently found and started relying on.
//
// The sleep between the teardown side's check and its Pop deliberately
// widens that window — without it, both critical sections are only a
// couple of fast map operations, and a buggy (lock-free) version can pass
// by sheer luck almost every run, exactly like consumer_test.go's own
// TestConsumer_SerializesTriggersForTheSameConversation notes for the
// analogous trigger-lock race. Confirmed this actually catches the bug: run
// with the two `h.resumeLock().Lock` calls below commented out, it fails on
// the first iteration; restored, it passes.
//
// Exercises the exact two call sequences using real, dependency-free
// registry.Conversations/chatsandbox.Registry instances — Handle and
// TeardownPausedChatSandbox's full bodies need Postgres/Docker via
// test/e2e.
func TestResumeLock_ClosesTheHandleVsTeardownRace(t *testing.T) {
	for i := range 50 {
		h := &Handler{InFlight: registry.New(), ChatSandboxes: chatsandbox.New()}
		convID := uuid.New()
		h.ChatSandboxes.Set(convID, &chatsandbox.State{})

		var wg sync.WaitGroup
		var resumeGotState, teardownPopped bool

		// Mirrors Handle's own critical section (handler.go's Handle,
		// the "Register-then-Get" block).
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := h.resumeLock().Lock(convID)
			defer unlock()

			_, cancel := context.WithCancel(context.Background())
			defer cancel()
			h.InFlight.Register(convID, cancel)
			_, resumeGotState = h.ChatSandboxes.Get(convID)
		}()

		// Mirrors TeardownPausedChatSandbox's own critical section. The
		// sleep sits between the check and the Pop specifically to give a
		// concurrent Register (above) a real chance to land in that gap if
		// the lock isn't actually serializing the two sequences.
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := h.resumeLock().Lock(convID)
			defer unlock()

			if !h.InFlight.IsRegistered(convID) {
				time.Sleep(20 * time.Millisecond)
				_, teardownPopped = h.ChatSandboxes.Pop(convID)
			}
		}()

		wg.Wait()

		if resumeGotState && teardownPopped {
			t.Fatalf("iteration %d: Handle's Get and TeardownPausedChatSandbox's Pop both succeeded for the same conversation — the sandbox a resuming turn started using would be torn down out from under it", i)
		}
	}
}

// TestResumeLock_LazilyInitializedAndSafeForConcurrentFirstUse confirms the
// lazy-init via sync.Once works under concurrent first callers — every
// existing Handler{...} struct literal (cmd/agent-runner/main.go and
// test/e2e) predates resumeLocks and never sets it explicitly.
func TestResumeLock_LazilyInitializedAndSafeForConcurrentFirstUse(t *testing.T) {
	h := &Handler{}
	convID := uuid.New()

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := h.resumeLock().Lock(convID)
			unlock()
		}()
	}
	wg.Wait()

	if h.resumeLocks == nil {
		t.Fatal("resumeLocks was never initialized")
	}
}

// TestTearDownSandbox_ClosesEnvironmentSession is a regression test for the
// durable-environment process leak: tearDownSandbox must ask goose to close
// the ACP session before dropping the local client, and must still do so
// when the turn context is already cancelled (the timeout/error path).
func TestTearDownSandbox_ClosesEnvironmentSession(t *testing.T) {
	const sessionID = "sess-env"
	connCh := make(chan string, 8)
	var sessionsMu sync.Mutex
	sessions := make(map[string]chan string)
	sessionCh := func(id string) chan string {
		sessionsMu.Lock()
		defer sessionsMu.Unlock()
		ch, ok := sessions[id]
		if !ok {
			ch = make(chan string, 8)
			sessions[id] = ch
		}
		return ch
	}
	type closeRequest struct {
		sessionHeader string
		params        json.RawMessage
	}
	closeRequests := make(chan closeRequest, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			ch := connCh
			if sid := r.Header.Get("Acp-Session-Id"); sid != "" {
				ch = sessionCh(sid)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher, ok := w.(http.Flusher)
			if !ok {
				t.Error("httptest ResponseWriter does not implement http.Flusher")
				return
			}
			flusher.Flush()
			for {
				select {
				case msg := <-ch:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
					flusher.Flush()
				case <-r.Context().Done():
					return
				}
			}
		case http.MethodPost:
			var req struct {
				ID     int64           `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			switch req.Method {
			case "initialize":
				w.Header().Set("Acp-Connection-Id", "conn-1")
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"agentCapabilities":{"sessionCapabilities":{"close":{}}}}}`, req.ID)
			case "session/new":
				connCh <- fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":%q}}`, req.ID, sessionID)
				w.WriteHeader(http.StatusAccepted)
			case "session/close":
				closeRequests <- closeRequest{
					sessionHeader: r.Header.Get("Acp-Session-Id"),
					params:        req.Params,
				}
				sessionCh(sessionID) <- fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{}}`, req.ID)
				w.WriteHeader(http.StatusAccepted)
			default:
				t.Errorf("unexpected ACP method %q", req.Method)
				w.WriteHeader(http.StatusAccepted)
			}
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	client := acp.NewClient(server.URL, "test-secret", nil)
	defer client.Close()
	if err := client.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := client.NewSession(context.Background(), "/home/paca/workspaces", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	h := &Handler{
		ChatSandboxes:         chatsandbox.New(),
		ProviderCLIEnvClients: chatsandbox.New(),
		Log:                   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	envID := uuid.New()
	convID := uuid.New()
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	h.tearDownSandbox(canceledCtx, agent.Trigger{
		ConversationID: convID,
		EnvironmentID:  &envID,
	}, executor.Result{Client: client, SessionID: sessionID})

	select {
	case req := <-closeRequests:
		if req.sessionHeader != sessionID {
			t.Errorf("session/close Acp-Session-Id = %q, want %q", req.sessionHeader, sessionID)
		}
		var params struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal(req.params, &params); err != nil {
			t.Fatalf("decoding session/close params: %v", err)
		}
		if params.SessionID != sessionID {
			t.Errorf("session/close sessionId = %q, want %q", params.SessionID, sessionID)
		}
	default:
		t.Fatal("tearDownSandbox did not send session/close for an environment-backed turn")
	}
}
