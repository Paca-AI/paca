package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testSecret = "spike-secret-test"

// acpMockServer is a minimal server-side mock of the new async ACP HTTP
// transport every test in this file drives Client against: POST /acp
// enqueues a frame (session/new's onto the connection stream, everything
// else's onto its session stream) that GET /acp then delivers over SSE —
// mirroring exactly the split Client itself expects (see client.go's
// package doc comment on why: `initialize` alone gets a synchronous JSON
// body, every other call gets a bare 202 and its real response arrives
// asynchronously). Just enough to drive Client's real request/response
// correlation logic, not a reimplementation of goose's own server.
type acpMockServer struct {
	t *testing.T

	connID string

	mu       sync.Mutex
	connCh   chan string
	sessions map[string]chan string

	// onInitialize returns the synchronous response body for POST
	// initialize (still not SSE-framed on this protocol) and its HTTP
	// status.
	onInitialize func(req rpcRequest) (body string, status int)
	// onPost is called for every non-initialize POST — implementations
	// enqueue whatever frame(s) that call should eventually produce via
	// enqueueConn/enqueueSession. hdrSessionID is the request's
	// Acp-Session-Id header, if any.
	onPost func(s *acpMockServer, req rpcRequest, hdrSessionID string)
	// onRawPost receives every non-initialize POST body as sent, including
	// client responses to server-initiated requests.
	onRawPost func(raw []byte, hdrSessionID string)
}

func newACPMockServer(t *testing.T) *acpMockServer {
	return &acpMockServer{
		t:        t,
		connID:   "conn-1",
		connCh:   make(chan string, 512),
		sessions: make(map[string]chan string),
	}
}

func (s *acpMockServer) sessionChan(sessionID string) chan string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch, ok := s.sessions[sessionID]
	if !ok {
		ch = make(chan string, 512)
		s.sessions[sessionID] = ch
	}
	return ch
}

func (s *acpMockServer) enqueueConn(raw string) { s.connCh <- raw }
func (s *acpMockServer) enqueueSession(sessionID, raw string) {
	s.sessionChan(sessionID) <- raw
}

func (s *acpMockServer) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			s.handlePost(w, r)
		case http.MethodGet:
			s.handleGet(w, r)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}
}

func (s *acpMockServer) handlePost(w http.ResponseWriter, r *http.Request) {
	if got := r.Header.Get("X-Secret-Key"); got != testSecret {
		s.t.Errorf("POST X-Secret-Key = %q, want %q", got, testSecret)
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		s.t.Fatalf("reading request body: %v", err)
	}
	var envelope struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		s.t.Fatalf("decoding request body: %v", err)
	}
	req := rpcRequest{JSONRPC: envelope.JSONRPC, Method: envelope.Method}
	if len(envelope.ID) > 0 {
		_ = json.Unmarshal(envelope.ID, &req.ID)
	}
	if len(envelope.Params) > 0 {
		_ = json.Unmarshal(envelope.Params, &req.Params)
	}
	if req.Method == "initialize" {
		if got := r.Header.Get("Acp-Connection-Id"); got != "" {
			s.t.Errorf("initialize must not send Acp-Connection-Id — it's the response that establishes one")
		}
		body, status := s.onInitialize(req)
		w.Header().Set("Acp-Connection-Id", s.connID)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
		return
	}
	if got := r.Header.Get("Acp-Connection-Id"); got != s.connID {
		s.t.Errorf("POST %s Acp-Connection-Id = %q, want %q", req.Method, got, s.connID)
	}
	hdrSessionID := r.Header.Get("Acp-Session-Id")
	if s.onPost != nil {
		s.onPost(s, req, hdrSessionID)
	}
	if s.onRawPost != nil {
		s.onRawPost(raw, hdrSessionID)
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *acpMockServer) handleGet(w http.ResponseWriter, r *http.Request) {
	if got := r.Header.Get("Acp-Connection-Id"); got != s.connID {
		s.t.Errorf("GET Acp-Connection-Id = %q, want %q", got, s.connID)
	}
	sessionID := r.Header.Get("Acp-Session-Id")
	var ch chan string
	if sessionID != "" {
		ch = s.sessionChan(sessionID)
	} else {
		ch = s.connCh
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.t.Fatal("httptest ResponseWriter does not implement http.Flusher")
	}
	flusher.Flush()
	for {
		select {
		case msg := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// standardSessionNew replies to session/new with sessionID immediately —
// shared by every Prompt test, all of which need a real session
// established first: Prompt requires NewSession to have already opened
// this session's own SSE stream (see client.go's package doc comment).
func standardSessionNew(sessionID string) func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
	return func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		if req.Method != "session/new" {
			return
		}
		s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":%q}}`, req.ID, sessionID))
	}
}

func initializeOK(req rpcRequest) (string, int) {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{}}`, req.ID), http.StatusOK
}

func TestInitialize(t *testing.T) {
	srv := newACPMockServer(t)
	srv.onInitialize = func(req rpcRequest) (string, int) {
		if req.Method != "initialize" {
			t.Fatalf("method = %q, want initialize", req.Method)
		}
		// Captured verbatim from the spike, re-verified against goose 1.46.0.
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"audio":false,"embeddedContext":true},"mcpCapabilities":{"http":true,"sse":false},"sessionCapabilities":{"list":{},"close":{}},"auth":{}},"authMethods":[{"id":"goose-provider","name":"Configure Provider","description":"Run `+"`"+`goose configure`+"`"+` to set up your AI provider and API key"}]}}`, req.ID), http.StatusOK
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if c.connectionID != "conn-1" {
		t.Errorf("connectionID = %q, want the Acp-Connection-Id from the response header", c.connectionID)
	}
}

func TestNewSession_MissingProvider(t *testing.T) {
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		if req.Method != "session/new" {
			return
		}
		// Captured verbatim: session/new against a container with no
		// GOOSE_PROVIDER configured.
		s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32603,"message":"Internal error","data":"Failed to set provider: Could not configure agent: missing provider"}}`, req.ID))
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	_, err := c.NewSession(context.Background(), "/home/goose", nil)
	if err == nil {
		t.Fatal("NewSession: want an error for a container with no provider configured, got nil")
	}
}

func TestNewSession_Success(t *testing.T) {
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		if req.Method != "session/new" {
			return
		}
		var params NewSessionParams
		raw, _ := json.Marshal(req.Params)
		_ = json.Unmarshal(raw, &params)
		if params.Cwd != "/home/goose" {
			t.Errorf("session/new cwd = %q, want /home/goose", params.Cwd)
		}
		if len(params.MCPServers) != 0 {
			t.Errorf("session/new mcpServers = %+v, want empty — real servers travel in _meta.enabledExtensions", params.MCPServers)
		}
		if params.Meta == nil || len(params.Meta.EnabledExtensions) != 1 {
			t.Fatalf("session/new _meta.enabledExtensions = %+v, want exactly one entry for a call with no mcp servers", params.Meta)
		}
		if got := params.Meta.EnabledExtensions[0]; got.Type != "platform" || got.Name != "skills" {
			t.Errorf("session/new _meta.enabledExtensions[0] = %+v, want {platform skills}", got)
		}
		// Captured verbatim (trimmed of the unused configOptions block).
		s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":"20260810_1","modes":{"currentModeId":"auto"},"models":{"currentModelId":"fake-model"}}}`, req.ID))
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	sessionID, err := c.NewSession(context.Background(), "/home/goose", nil)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if sessionID != "20260810_1" {
		t.Errorf("sessionID = %q, want 20260810_1", sessionID)
	}
}

// TestNewSession_StdioServerEnvNeverTravelsInline is the regression guard
// for the actual security-relevant property this conversion depends on:
// a stdio MCPServerConfig's env VALUES (e.g. a real PACA_API_KEY) must
// never appear in the request body at all, only the variable NAMES via
// envKeys — goose itself enforces this server-side (rejects any inline env
// value reaching it through _meta.enabledExtensions), but this asserts the
// client never even attempts to send one, and that the "paca" server's
// secret survives the round trip as a name, not a value, callers can
// inspect on the wire.
func TestNewSession_StdioServerEnvNeverTravelsInline(t *testing.T) {
	const secretValue = "sk-super-secret-do-not-leak"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	var capturedBody string
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		if req.Method != "session/new" {
			return
		}
		raw, _ := json.Marshal(req)
		capturedBody = string(raw)

		var params NewSessionParams
		paramsRaw, _ := json.Marshal(req.Params)
		_ = json.Unmarshal(paramsRaw, &params)
		if params.Meta == nil || len(params.Meta.EnabledExtensions) != 2 {
			t.Fatalf("enabledExtensions = %+v, want [skills, paca]", params.Meta)
		}
		mcpExt := params.Meta.EnabledExtensions[1]
		if mcpExt.Type != "mcp" || mcpExt.Server == nil || mcpExt.Server.Name != "paca" {
			t.Fatalf("second extension = %+v, want the paca mcp server", mcpExt)
		}
		if mcpExt.Server.Env == nil || len(*mcpExt.Server.Env) != 0 {
			t.Errorf("Server.Env = %v, want a present-but-empty array", mcpExt.Server.Env)
		}
		if len(mcpExt.EnvKeys) != 1 || mcpExt.EnvKeys[0] != "PACA_API_KEY" {
			t.Errorf("EnvKeys = %v, want [PACA_API_KEY]", mcpExt.EnvKeys)
		}
		s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":"s1"}}`, req.ID))
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	env := []EnvVariable{{Name: "PACA_API_KEY", Value: secretValue}}
	pacaServer := MCPServerConfig{
		Type:    McpServerStdio,
		Name:    "paca",
		Command: "/usr/bin/paca",
		Args:    &[]string{},
		Env:     &env,
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", []MCPServerConfig{pacaServer}); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if strings.Contains(capturedBody, secretValue) {
		t.Errorf("session/new request body contained the raw secret value:\n%s", capturedBody)
	}
}

// initializeOKWithLoadSession is initializeOK plus
// agentCapabilities.loadSession:true — the shape LoadSession's own guard
// requires, captured verbatim against a real goose serve instance (goose
// 1.46.0).
func initializeOKWithLoadSession(req rpcRequest) (string, int) {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"agentCapabilities":{"loadSession":true}}}`, req.ID), http.StatusOK
}

// TestLoadSession_Success is a regression test for the actual fix this
// method exists for: an environment-backed conversation's second (and
// every later) turn must give goose back its own memory of every earlier
// turn instead of cold-starting blank each time. Verified empirically
// against a real goose serve instance before writing this mock (see the
// executor package's own doc comment on LoadSession's call site for that
// verification) that a session/load response — and every history-replay
// session/update notification before it — arrives on the session-scoped
// stream, never the connection-scoped one; this mock mirrors that by
// routing everything through enqueueSession, not enqueueConn. The two
// replayed notifications queued below must be silently discarded (not
// forwarded anywhere — LoadSession takes no onEvent) without LoadSession
// erroring or hanging; a working Prompt call afterward confirms the
// session stream LoadSession established is the genuine article, not a
// stub that happens to satisfy LoadSession's own success check.
func TestLoadSession_Success(t *testing.T) {
	const sessionID = "20260825_9"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOKWithLoadSession
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		switch req.Method {
		case "session/load":
			if hdrSessionID != sessionID {
				t.Errorf("session/load Acp-Session-Id header = %q, want %q", hdrSessionID, sessionID)
			}
			var params LoadSessionParams
			raw, _ := json.Marshal(req.Params)
			_ = json.Unmarshal(raw, &params)
			if params.SessionID != sessionID {
				t.Errorf("session/load sessionId = %q, want %q", params.SessionID, sessionID)
			}
			if params.Cwd != "/home/paca/workspaces" {
				t.Errorf("session/load cwd = %q, want /home/paca/workspaces", params.Cwd)
			}
			if len(params.MCPServers) != 0 {
				t.Errorf("session/load mcpServers = %+v, want empty — real servers travel in _meta.enabledExtensions", params.MCPServers)
			}
			// History replay: must be discarded, not fatal, not forwarded.
			s.enqueueSession(sessionID, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"20260825_9","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"Remember this secret code: WATERMELON-42."}}}}`)
			s.enqueueSession(sessionID, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"20260825_9","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Acknowledged."}}}}`)
			// Captured verbatim (trimmed of the unused configOptions block).
			s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"modes":{"currentModeId":"auto"}}}`, req.ID))
		case "session/prompt":
			s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, req.ID))
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if err := c.LoadSession(context.Background(), sessionID, "/home/paca/workspaces", nil); err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if c.sessionID != sessionID {
		t.Errorf("c.sessionID = %q, want %q", c.sessionID, sessionID)
	}

	stopReason, _, err := c.Prompt(context.Background(), sessionID, []ContentBlock{TextBlock("what was the code?")}, 0, nil)
	if err != nil {
		t.Fatalf("Prompt after LoadSession: %v", err)
	}
	if stopReason != "end_turn" {
		t.Errorf("stopReason = %q, want end_turn", stopReason)
	}
}

// TestLoadSession_RequiresCapability is a regression test for LoadSession's
// explicit agentCapabilities.loadSession check: an agent that never
// advertised it must fail fast and clearly rather than sending a
// session/load request some non-supporting agent might handle
// unpredictably.
func TestLoadSession_RequiresCapability(t *testing.T) {
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK // no loadSession capability
	posted := false
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		posted = true
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if err := c.LoadSession(context.Background(), "some-session", "/home/paca/workspaces", nil); err == nil {
		t.Fatal("LoadSession: want an error when the agent never advertised loadSession, got nil")
	}
	if posted {
		t.Error("LoadSession sent a session/load request despite the missing capability")
	}
}

// TestLoadSession_FailureFallsBackToNewSessionCleanly is a regression test
// for attachSessionStream's whole reason to exist: when the stored
// session id no longer resolves (e.g. the environment's container was
// recreated by docker.Manager.recreateGoneEnvironmentContainer, which
// starts goose's own on-disk session store empty even though the
// persisted workspace volume survives), executor.Executor.
// attachEnvironmentSession falls back to a fresh NewSession on the same
// Client — this confirms that fallback actually works end to end: the
// failed session/load's abandoned stream must not leak or otherwise break
// the NewSession call (or a Prompt call) that follows it on the same
// Client.
func TestLoadSession_FailureFallsBackToNewSessionCleanly(t *testing.T) {
	const staleSessionID = "stale-session"
	const freshSessionID = "fresh-session"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOKWithLoadSession
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		switch req.Method {
		case "session/load":
			// Captured shape: goose returns a plain JSON-RPC error for an
			// unknown/expired session id, on that session's own stream —
			// the load request at least establishes which stream a client
			// is waiting on, even for a session goose has never heard of.
			s.enqueueSession(staleSessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32602,"message":"Session not found"}}`, req.ID))
		case "session/new":
			s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":%q}}`, req.ID, freshSessionID))
		case "session/prompt":
			s.enqueueSession(freshSessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, req.ID))
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	if err := c.LoadSession(context.Background(), staleSessionID, "/home/paca/workspaces", nil); err == nil {
		t.Fatal("LoadSession: want an error for a session goose no longer has, got nil")
	}

	sessionID, err := c.NewSession(context.Background(), "/home/paca/workspaces", nil)
	if err != nil {
		t.Fatalf("NewSession after a failed LoadSession: %v", err)
	}
	if sessionID != freshSessionID {
		t.Errorf("sessionID = %q, want %q", sessionID, freshSessionID)
	}

	stopReason, _, err := c.Prompt(context.Background(), freshSessionID, []ContentBlock{TextBlock("hi")}, 0, nil)
	if err != nil {
		t.Fatalf("Prompt after the LoadSession-then-NewSession fallback: %v", err)
	}
	if stopReason != "end_turn" {
		t.Errorf("stopReason = %q, want end_turn", stopReason)
	}
}

// initializeOKWithCloseSession is initializeOK with
// agentCapabilities.sessionCapabilities.close:{} — the capability shape
// goose 1.50.1 advertises for session/close.
func initializeOKWithCloseSession(req rpcRequest) (string, int) {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"list":{},"close":{}}}}}`, req.ID), http.StatusOK
}

// TestCloseSession_Success verifies the ACP session/close request uses the
// session-scoped stream, carries the session id in both the header and
// params, and returns nil after goose's empty result response.
func TestCloseSession_Success(t *testing.T) {
	const sessionID = "sess-close"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOKWithCloseSession
	closeCalled := make(chan struct{}, 1)
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		switch req.Method {
		case "session/new":
			s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":%q}}`, req.ID, sessionID))
		case "session/close":
			if hdrSessionID != sessionID {
				t.Errorf("session/close Acp-Session-Id header = %q, want %q", hdrSessionID, sessionID)
			}
			var params closeSessionParams
			raw, _ := json.Marshal(req.Params)
			_ = json.Unmarshal(raw, &params)
			if params.SessionID != sessionID {
				t.Errorf("session/close sessionId param = %q, want %q", params.SessionID, sessionID)
			}
			closeCalled <- struct{}{}
			s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{}}`, req.ID))
		default:
			t.Errorf("unexpected %s request sent during CloseSession test", req.Method)
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/paca/workspaces", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if err := c.CloseSession(context.Background(), sessionID); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	select {
	case <-closeCalled:
	default:
		t.Fatal("CloseSession returned without sending session/close")
	}
}

// TestCloseSession_UnsupportedCapabilityIsNoop verifies an ACP agent that
// never advertised sessionCapabilities.close is left alone: CloseSession
// returns nil without sending session/close.
func TestCloseSession_UnsupportedCapabilityIsNoop(t *testing.T) {
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	posted := make(chan string, 1)
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		posted <- req.Method
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if err := c.CloseSession(context.Background(), "some-session"); err != nil {
		t.Fatalf("CloseSession without capability: %v", err)
	}
	select {
	case method := <-posted:
		t.Fatalf("CloseSession sent %s despite missing close capability", method)
	default:
	}
}

// TestCloseSession_UnknownSessionIsSuccess treats ACP's -32002 (unknown /
// not-active session) as a successful idempotent close, per the session/close
// contract.
func TestCloseSession_UnknownSessionIsSuccess(t *testing.T) {
	const sessionID = "sess-already-closed"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOKWithCloseSession
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		switch req.Method {
		case "session/new":
			s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":%q}}`, req.ID, sessionID))
		case "session/close":
			s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32002,"message":"Session not found"}}`, req.ID))
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/paca/workspaces", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if err := c.CloseSession(context.Background(), sessionID); err != nil {
		t.Fatalf("CloseSession unknown session: %v", err)
	}
}

// TestCloseSession_ErrorPropagates verifies non-idempotent ACP errors such as
// -32603 are not swallowed by the close call.
func TestCloseSession_ErrorPropagates(t *testing.T) {
	const sessionID = "sess-error"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOKWithCloseSession
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		switch req.Method {
		case "session/new":
			s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":%q}}`, req.ID, sessionID))
		case "session/close":
			s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32603,"message":"Internal error","data":"boom"}}`, req.ID))
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/paca/workspaces", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	err := c.CloseSession(context.Background(), sessionID)
	if err == nil {
		t.Fatal("CloseSession: want an error for -32603, got nil")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Errorf("CloseSession error = %q, want it to include goose data 'boom'", err)
	}
}

// TestSessionInfo_Success uses the exact response shape captured live
// against a real goose 1.50.1 container (see GooseNewSessionDefaultTitle's
// doc comment) — a session that's already been renamed away from goose's
// own "New Chat" placeholder, userSetName true.
func TestSessionInfo_Success(t *testing.T) {
	const sessionID = "20260917_2"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		switch req.Method {
		case "session/new":
			s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":%q}}`, req.ID, sessionID))
		case "_goose/unstable/session/info":
			if hdrSessionID != sessionID {
				t.Errorf("session/info Acp-Session-Id header = %q, want %q", hdrSessionID, sessionID)
			}
			var params struct {
				SessionID string `json:"sessionId"`
			}
			raw, _ := json.Marshal(req.Params)
			_ = json.Unmarshal(raw, &params)
			if params.SessionID != sessionID {
				t.Errorf("session/info sessionId param = %q, want %q", params.SessionID, sessionID)
			}
			// Captured verbatim.
			s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"session":{"sessionId":%q,"cwd":"/home/goose","title":"probe-name","updatedAt":"2026-09-17T01:47:39+00:00","_meta":{"messageCount":0,"createdAt":"2026-09-17T01:47:36Z","userSetName":true,"sessionType":"acp","providerId":"openai","modelId":"gpt-4o-mini"}}}}`, req.ID, sessionID))
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	title, err := c.SessionInfo(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("SessionInfo: %v", err)
	}
	if title != "probe-name" {
		t.Errorf("title = %q, want probe-name", title)
	}
}

// TestSessionInfo_MethodNotFound is the regression guard for SessionInfo's
// tolerant handling of a peer that doesn't support this goose-specific
// extension (an older goose, or some future non-goose ACP agent): a plain
// JSON-RPC "Method not found" must come back as "no title, no error" — a
// missing name is a naming enhancement goose-runner should silently skip,
// never a reason to fail the turn.
func TestSessionInfo_MethodNotFound(t *testing.T) {
	const sessionID = "20260917_3"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		switch req.Method {
		case "session/new":
			s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":%q}}`, req.ID, sessionID))
		case "_goose/unstable/session/info":
			s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32601,"message":"Method not found"}}`, req.ID))
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	title, err := c.SessionInfo(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("SessionInfo: want a nil error for Method not found, got %v", err)
	}
	if title != "" {
		t.Errorf("title = %q, want empty", title)
	}
}

// TestSessionInfo_RespectsContextDeadlineOnAHungServer is SessionInfo's
// counterpart to TestPrompt_RespectsContextDeadlineOnAHungServer: this is
// the one ACP call in the codebase a caller can reach without going through
// executor's turnCtx/timeoutFor (see handler.Handle's sessionInfoTimeout,
// added specifically because this call used the handler's own long-lived
// consumer ctx before), so it needs the identical guarantee — a peer that
// never responds to `_goose/unstable/session/info` must not be able to
// block the caller past its own supplied deadline.
func TestSessionInfo_RespectsContextDeadlineOnAHungServer(t *testing.T) {
	const sessionID = "s"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	srv.onPost = standardSessionNew(sessionID)
	// No "_goose/unstable/session/info" case at all: accepted (202) by the
	// generic onPost fallthrough, then never answered on the session stream.
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := c.SessionInfo(ctx, sessionID)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("SessionInfo: want a context-deadline error against a server that never responds, got nil")
	}
	if elapsed > 2*time.Second {
		t.Errorf("SessionInfo took %s to return after a 300ms context deadline — it isn't actually bounded by the context", elapsed)
	}
}

func TestPrompt_AgentMessageChunk(t *testing.T) {
	const sessionID = "20260810_1"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	newSession := standardSessionNew(sessionID)
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		newSession(s, req, hdrSessionID)
		if req.Method != "session/prompt" {
			return
		}
		// Captured verbatim.
		s.enqueueSession(sessionID, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"20260810_1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Spike confirmed: ACP session/prompt round-trip through goose serve works."}}}}`)
		s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, req.ID))
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	var events []Event
	stopReason, _, err := c.Prompt(context.Background(), sessionID, []ContentBlock{TextBlock("hi")}, 0, func(e Event) {
		events = append(events, e)
	})
	if err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	if stopReason != "end_turn" {
		t.Errorf("stopReason = %q, want end_turn", stopReason)
	}
	if len(events) != 1 || events[0].Kind != UpdateAgentMessageChunk {
		t.Fatalf("events = %+v, want exactly one agent_message_chunk", events)
	}
	var chunk AgentMessageChunk
	if err := json.Unmarshal(events[0].Raw, &chunk); err != nil {
		t.Fatalf("decoding AgentMessageChunk: %v", err)
	}
	if chunk.Content.Text != "Spike confirmed: ACP session/prompt round-trip through goose serve works." {
		t.Errorf("chunk text = %q", chunk.Content.Text)
	}
}

func TestPrompt_ToolCallSequence(t *testing.T) {
	const sessionID = "20260810_1"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	newSession := standardSessionNew(sessionID)
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		newSession(s, req, hdrSessionID)
		if req.Method != "session/prompt" {
			return
		}
		// Captured verbatim, post-cwd-fix (real "completed" shell run).
		s.enqueueSession(sessionID, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"20260810_1","update":{"sessionUpdate":"tool_call","toolCallId":"call_fake_1","title":"Developer: Shell"}}}`)
		s.enqueueSession(sessionID, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"20260810_1","update":{"sessionUpdate":"tool_call_update","toolCallId":"call_fake_1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"hello-from-goose-acp-spike"}}]}}}`)
		s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, req.ID))
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	var events []Event
	stopReason, _, err := c.Prompt(context.Background(), sessionID, []ContentBlock{TextBlock("run echo")}, 5, func(e Event) {
		events = append(events, e)
	})
	if err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	if stopReason != "end_turn" {
		t.Errorf("stopReason = %q, want end_turn", stopReason)
	}
	if len(events) != 2 || events[0].Kind != UpdateToolCall || events[1].Kind != UpdateToolCallUpdate {
		t.Fatalf("events = %+v, want [tool_call, tool_call_update]", events)
	}
	var update ToolCallUpdate
	if err := json.Unmarshal(events[1].Raw, &update); err != nil {
		t.Fatalf("decoding ToolCallUpdate: %v", err)
	}
	if update.Status != "completed" {
		t.Errorf("status = %q, want completed", update.Status)
	}
	if update.Text() != "hello-from-goose-acp-spike" {
		t.Errorf("Text() = %q, want hello-from-goose-acp-spike", update.Text())
	}
}

// TestPrompt_UsageUpdateAndPromptResponseUsage covers the two usage-carrying
// wire shapes handler.Handler relies on for token/cost accounting: a
// "usage_update" session/update notification (forwarded to onEvent like any
// other notification kind — see UpdateUsage's doc comment on why its Cost is
// session-cumulative) and session/prompt's own terminal result carrying a
// "usage" object (this-turn-only tokens — see promptResult.Usage's doc
// comment). Shapes below mirror ACP's real schema field names, not guessed.
func TestPrompt_UsageUpdateAndPromptResponseUsage(t *testing.T) {
	const sessionID = "s"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	newSession := standardSessionNew(sessionID)
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		newSession(s, req, hdrSessionID)
		if req.Method != "session/prompt" {
			return
		}
		s.enqueueSession(sessionID, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"usage_update","used":1200,"size":128000,"cost":{"amount":0.0034,"currency":"USD"}}}}`)
		s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn","usage":{"totalTokens":120,"inputTokens":80,"outputTokens":40}}}`, req.ID))
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	var events []Event
	stopReason, usage, err := c.Prompt(context.Background(), sessionID, []ContentBlock{TextBlock("hi")}, 0, func(e Event) {
		events = append(events, e)
	})
	if err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	if stopReason != "end_turn" {
		t.Errorf("stopReason = %q, want end_turn", stopReason)
	}

	if len(events) != 1 || events[0].Kind != UpdateUsage {
		t.Fatalf("events = %+v, want exactly one usage_update", events)
	}
	var update UsageUpdate
	if err := json.Unmarshal(events[0].Raw, &update); err != nil {
		t.Fatalf("decoding UsageUpdate: %v", err)
	}
	if update.Used != 1200 || update.Size != 128000 {
		t.Errorf("UsageUpdate.{Used,Size} = {%d,%d}, want {1200,128000}", update.Used, update.Size)
	}
	if update.Cost == nil || update.Cost.Amount != 0.0034 || update.Cost.Currency != "USD" {
		t.Errorf("UsageUpdate.Cost = %+v, want {0.0034 USD}", update.Cost)
	}

	if usage == nil {
		t.Fatal("Prompt returned nil usage, want promptResult.usage decoded")
	}
	if usage.TotalTokens != 120 || usage.InputTokens != 80 || usage.OutputTokens != 40 {
		t.Errorf("usage = %+v, want {120 80 40}", usage)
	}
}

// TestPrompt_MaxToolCallsExceeded reproduces the spike's runaway-loop
// scenario (a non-converging scripted reply produced 600+ tool-call cycles
// with no server-side cap) and asserts the client's own limit actually cuts
// the turn off instead of reading forever.
func TestPrompt_MaxToolCallsExceeded(t *testing.T) {
	const sessionID = "s"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	newSession := standardSessionNew(sessionID)
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		newSession(s, req, hdrSessionID)
		if req.Method != "session/prompt" {
			return
		}
		// Never sends a terminal response — same shape as the spike's
		// non-converging loop. The client must give up on its own.
		for range 50 {
			s.enqueueSession(sessionID, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"call_fake_1","title":"Developer: Shell"}}}`)
			s.enqueueSession(sessionID, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"call_fake_1","status":"completed","content":[]}}}`)
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	toolCalls := 0
	_, _, err := c.Prompt(ctx, sessionID, []ContentBlock{TextBlock("loop forever")}, 3, func(e Event) {
		if e.Kind == UpdateToolCall {
			toolCalls++
		}
	})
	if err != ErrMaxToolCalls {
		t.Fatalf("err = %v, want ErrMaxToolCalls", err)
	}
	if toolCalls != 3 {
		// Prompt checks the counter before dispatching to onEvent, so the
		// 4th (limit-tripping) tool_call is never delivered to the
		// callback — only the 3 allowed ones are.
		t.Errorf("toolCalls = %d, want 3 (the 4th trips the limit before it's delivered to onEvent)", toolCalls)
	}
}

// TestPrompt_RespectsContextDeadlineOnAHungServer is the mechanism
// executor.go's turn-level timeout actually relies on (see its
// defaultTimeoutMinutes doc comment): a server that never sends a terminal
// response on the session stream reproduces, in miniature, the real bug
// found while building the sandbox image — a wrong mcpServers wire format
// made a real goose serve's session/new hang forever rather than return an
// ACP error. Confirms Prompt actually returns once the caller's context
// expires, instead of blocking for however long the server chooses never to
// respond.
func TestPrompt_RespectsContextDeadlineOnAHungServer(t *testing.T) {
	const sessionID = "s"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	srv.onPost = standardSessionNew(sessionID)
	// No "session/prompt" case at all: the session's SSE stream (already
	// opened by NewSession, before this Prompt call even starts) accepts
	// the connection and then never delivers anything — the server-side
	// shape of the real hang, independent of whatever upstream cause
	// produced it that day.
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, _, err := c.Prompt(ctx, sessionID, []ContentBlock{TextBlock("hello")}, 0, nil)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Prompt: want a context-deadline error against a server that never responds, got nil")
	}
	if elapsed > 2*time.Second {
		t.Errorf("Prompt took %s to return after a 300ms context deadline — it isn't actually bounded by the context", elapsed)
	}
}

// TestPrompt_CancelledMidBacklogReturnsPromptly reproduces the actual live
// bug found running this against a real goose serve driving a
// non-converging tool-call loop: the server writes a burst of frames
// rapidly, several land in the client's read buffer before it's even
// consumed the first one, and — if ctx is only checked when the frame
// source itself signals an error, not on every loop iteration —
// cancelling mid-backlog had no effect until every already-buffered frame
// was processed first. Against the real server, with onEvent's two
// blocking Redis calls per event, that turned a "stop" button press into a
// ~30s delay. This confirms Prompt actually bails out between frames
// instead.
func TestPrompt_CancelledMidBacklogReturnsPromptly(t *testing.T) {
	const sessionID = "s"
	const backlogSize = 300
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	newSession := standardSessionNew(sessionID)
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		newSession(s, req, hdrSessionID)
		if req.Method != "session/prompt" {
			return
		}
		// Enqueued as fast as this handler can push them — by the time a
		// slow-consuming client reads its first frame, most or all of this
		// is already sitting in the client's own channel buffer, not
		// pending on the network. No terminal response ever follows.
		for range backlogSize {
			s.enqueueSession(sessionID, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"call_fake_1","title":"Developer: Shell"}}}`)
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	// A slow onEvent, standing in for onEvent's two blocking Redis calls in
	// the real handler.Handler — see the doc comment above.
	start := time.Now()
	_, _, err := c.Prompt(ctx, sessionID, []ContentBlock{TextBlock("hello")}, 0, func(Event) {
		time.Sleep(20 * time.Millisecond)
	})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Prompt: want an error from the cancelled context, got nil")
	}
	// backlogSize * 20ms would be 6s if every buffered frame had to drain
	// through the slow callback before cancellation was noticed — the
	// actual bug this test reproduces. A generous bound well under that,
	// not a tight one, since this is timing-sensitive by nature.
	if elapsed > 2*time.Second {
		t.Errorf("Prompt took %s to return after cancelling 20ms in — wants roughly one onEvent call's worth of delay, not the whole %d-frame backlog (%s worth at 20ms/frame)",
			elapsed, backlogSize, time.Duration(backlogSize)*20*time.Millisecond)
	}
}

// Regression guard for a Stop followed by a new message in the same chat
// ending that conversation `failed` with "session already has active run
// `<id>`; use _goose/unstable/session/steer". goose keeps executing a prompt
// after Prompt stops waiting for it, so a stop that only abandons the call
// leaves the run active — and that run rejects the session's *next*
// session/prompt with -32602 (reproduced live against goose 1.50.1, where
// session/cancel cleared the run again in ~2s). Prompt therefore cancels on
// every exit that did not receive the turn's terminal response, as a
// notification: no id, which is the only form goose's on_cancel handles.
func TestPrompt_CancelledSendsSessionCancel(t *testing.T) {
	const sessionID = "s"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	newSession := standardSessionNew(sessionID)
	var mu sync.Mutex
	var cancels []rpcRequest
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		newSession(s, req, hdrSessionID)
		switch req.Method {
		case "session/cancel":
			mu.Lock()
			cancels = append(cancels, req)
			mu.Unlock()
		case "session/prompt":
			// A run that never ends on its own, as far as this client can
			// see: no terminal response is ever enqueued.
			s.enqueueSession(sessionID, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"call_fake_1","title":"Developer: Shell"}}}`)
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	if _, _, err := c.Prompt(ctx, sessionID, []ContentBlock{TextBlock("hello")}, 0, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Prompt err = %v, want context.Canceled", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(cancels) != 1 {
		t.Fatalf("session/cancel sent %d times, want exactly 1 (an abandoned run left active rejects the session's next prompt)", len(cancels))
	}
	if cancels[0].ID != 0 {
		t.Errorf("session/cancel carried id %d, want none — goose only handles the notification form", cancels[0].ID)
	}
	params, _ := json.Marshal(cancels[0].Params)
	if !strings.Contains(string(params), sessionID) {
		t.Errorf("session/cancel params = %s, want the cancelled sessionId", params)
	}
}

// A session/cancel lands asynchronously as far as goose is concerned: it
// answers 202 and unwinds the run on its own, which took 1.8-3.8s with a tool
// call in flight (measured against goose 1.50.1). A message the user types
// immediately after pressing Stop can therefore still arrive while the
// previous run is unwinding, so Prompt cancels and re-sends that message
// instead of failing the turn it was just given.
func TestPrompt_RetriesAfterActiveRunRejection(t *testing.T) {
	const sessionID = "s"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	newSession := standardSessionNew(sessionID)
	var mu sync.Mutex
	prompts, cancels := 0, 0
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		newSession(s, req, hdrSessionID)
		mu.Lock()
		defer mu.Unlock()
		switch req.Method {
		case "session/cancel":
			cancels++
		case "session/prompt":
			prompts++
			if prompts == 1 {
				// Captured verbatim from goose 1.50.1.
				s.enqueueSession(sessionID, fmt.Sprintf(
					`{"jsonrpc":"2.0","id":%d,"error":{"code":-32602,"message":"Invalid params","data":"session already has active run %s; use _goose/unstable/session/steer"}}`,
					req.ID, "`run_58072af2-5693-44d0-b5f4-b2420dd531ad`"))
				return
			}
			s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, req.ID))
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	oldDelay := runActiveRetryDelay
	runActiveRetryDelay = 10 * time.Millisecond
	defer func() { runActiveRetryDelay = oldDelay }()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	stopReason, _, err := c.Prompt(context.Background(), sessionID, []ContentBlock{TextBlock("second message")}, 0, nil)
	if err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	if stopReason != "end_turn" {
		t.Errorf("stopReason = %q, want end_turn", stopReason)
	}
	mu.Lock()
	defer mu.Unlock()
	if prompts != 2 {
		t.Errorf("session/prompt sent %d times, want 2 (one rejected by the active run, one retry)", prompts)
	}
	if cancels != 1 {
		t.Errorf("session/cancel sent %d times, want 1 before the retry", cancels)
	}
}

// The retry budget is bounded, and a run that never clears must still fail
// this turn with goose's own error rather than waiting forever: three
// attempts (initial + maxRunActiveRetries), a cancel before each retry and
// one more as Prompt gives up — a turn must never leave its run active.
func TestPrompt_GivesUpAfterTheRetryBudget(t *testing.T) {
	const sessionID = "s"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	newSession := standardSessionNew(sessionID)
	var mu sync.Mutex
	prompts, cancels := 0, 0
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		newSession(s, req, hdrSessionID)
		mu.Lock()
		defer mu.Unlock()
		switch req.Method {
		case "session/cancel":
			cancels++
		case "session/prompt":
			prompts++
			s.enqueueSession(sessionID, fmt.Sprintf(
				`{"jsonrpc":"2.0","id":%d,"error":{"code":-32602,"message":"Invalid params","data":"session already has active run %s; use _goose/unstable/session/steer"}}`,
				req.ID, "`run_58072af2-5693-44d0-b5f4-b2420dd531ad`"))
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	oldDelay := runActiveRetryDelay
	runActiveRetryDelay = 10 * time.Millisecond
	defer func() { runActiveRetryDelay = oldDelay }()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	if _, _, err := c.Prompt(context.Background(), sessionID, []ContentBlock{TextBlock("second message")}, 0, nil); err == nil {
		t.Fatal("Prompt: want goose's active-run error once the retry budget is spent, got nil")
	}
	mu.Lock()
	defer mu.Unlock()
	if want := maxRunActiveRetries + 1; prompts != want {
		t.Errorf("session/prompt sent %d times, want %d (initial + %d retries)", prompts, want, maxRunActiveRetries)
	}
	if want := maxRunActiveRetries + 1; cancels != want {
		t.Errorf("session/cancel sent %d times, want %d (one before each retry, one on giving up)", cancels, want)
	}
}

// The inverse, and the reason the cancel above hangs off a flag rather than
// being unconditional: a turn that ends normally must not cancel anything —
// on a chat conversation the next turn reuses this same session.
func TestPrompt_SuccessSendsNoSessionCancel(t *testing.T) {
	const sessionID = "s"
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	newSession := standardSessionNew(sessionID)
	var mu sync.Mutex
	cancels := 0
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		newSession(s, req, hdrSessionID)
		mu.Lock()
		defer mu.Unlock()
		switch req.Method {
		case "session/cancel":
			cancels++
		case "session/prompt":
			s.enqueueSession(sessionID, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"stopReason":"end_turn"}}`, req.ID))
		}
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if _, err := c.NewSession(context.Background(), "/home/goose", nil); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if stopReason, _, err := c.Prompt(context.Background(), sessionID, []ContentBlock{TextBlock("hi")}, 0, nil); err != nil || stopReason != "end_turn" {
		t.Fatalf("Prompt = %q, %v; want end_turn, nil", stopReason, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if cancels != 0 {
		t.Errorf("session/cancel sent %d times after a normal turn, want none", cancels)
	}
}

// TestNewSession_HTTPServerCarriesTypeDiscriminator is the regression guard
// for the ACP wire contract that broke agent conversations with an http MCP
// server: agent-client-protocol-schema v1.5.0 (goose 1.50.1) tags the
// http/sse arms of McpServer and leaves only stdio untagged, so an http
// entry without "type":"http" matches no arm at all and session/new fails
// with "enabledExtensions: data did not match any variant of untagged enum
// McpServer". Asserted on the marshalled wire shape, since that is exactly
// what the server deserializes.
func TestNewSession_HTTPServerCarriesTypeDiscriminator(t *testing.T) {
	srv := newACPMockServer(t)
	srv.onInitialize = initializeOK
	var wire string
	srv.onPost = func(s *acpMockServer, req rpcRequest, hdrSessionID string) {
		if req.Method != "session/new" {
			return
		}
		raw, _ := json.Marshal(req)
		wire = string(raw)
		s.enqueueConn(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"sessionId":"20261019_1","modes":{"currentModeId":"auto"}}}`, req.ID))
	}
	ts := httptest.NewServer(srv.handler())
	defer ts.Close()

	c := NewClient(ts.URL, testSecret, nil)
	defer c.Close()
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	headers := []HTTPHeader{}
	servers := []MCPServerConfig{{
		Type:    McpServerHTTP,
		Name:    "platform-knowledge",
		URL:     "http://sgc-platform-knowledge-mcp.example.svc:4000",
		Headers: &headers,
	}}
	if _, err := c.NewSession(context.Background(), "/home/goose", servers); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if !strings.Contains(wire, `"type":"http"`) {
		t.Fatalf("session/new body is missing the http transport discriminator: %s", wire)
	}
	if strings.Contains(wire, `"command"`) {
		t.Errorf("http extension must not carry a command field: %s", wire)
	}
}

// A stdio extension must stay untagged: ACP's stdio arm is the untagged
// fallback, so a "type" here would have to match the tagged arms instead.
func TestBuildEnabledExtensions_StdioServerHasNoTypeTag(t *testing.T) {
	args := []string{"-y", "@modelcontextprotocol/server-filesystem", "/tmp"}
	env := []EnvVariable{}
	exts := buildEnabledExtensions([]MCPServerConfig{{
		Type: McpServerStdio, Name: "filesystem", Command: "npx", Args: &args, Env: &env,
	}})
	if len(exts) != 2 {
		t.Fatalf("extensions = %+v, want [skills, filesystem]", exts)
	}
	server := exts[1].Server
	if server == nil || server.Type != "" {
		t.Fatalf("stdio extension server = %+v, want no type tag", server)
	}
	if server.Command != "npx" || server.Args == nil || len(*server.Args) != 3 {
		t.Fatalf("stdio extension server = %+v, want the command and args preserved", server)
	}
}
