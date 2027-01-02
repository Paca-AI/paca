package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
)

// Event is what Prompt hands back to its callback for every session/update
// notification received during a turn — the Go analog of services/ai-agent's
// make_event_callback, meant to be forwarded as-is into
// AgentConversationEvent.Payload on the paca:agent:events stream.
type Event struct {
	Kind SessionUpdateKind
	Raw  json.RawMessage // the full "update" object, e.g. {"sessionUpdate":"tool_call",...}
}

// ErrMaxToolCalls is returned by Prompt when a turn is cancelled for
// exceeding maxToolCalls. Goose enforces no turn/iteration cap of its own —
// confirmed in the spike, where a non-terminating scripted reply produced
// 600+ tool-call cycles with no backoff in 20 seconds — so this client owns
// that limit, mirroring what agent_config.MaxIterations enforces today via
// OpenHands' conversation.run(max_iterations=...).
var ErrMaxToolCalls = errors.New("acp: exceeded max tool calls for this turn")

// Client is a single conversation's connection to one container's
// `goose serve --host "[::]" --port <p>` instance (see sandbox.GooseServeHost
// for why the bind host is the bracketed IPv6 wildcard).
//
// Not safe for concurrent use — mirrors the one-container-per-conversation
// model already in place for OpenHands (see docker_workspace.py), so
// there's exactly one caller driving one Client for the container's
// lifetime.
//
// Since goose switched its ACP HTTP transport to the official
// agent-client-protocol-http crate (see types.go's doc comment on the
// goose version this was re-verified against), a POST no longer carries its
// own response inline: `initialize` alone still gets a synchronous JSON
// body, but every other call gets back a bare `202 Accepted` and its actual
// response (and, for session/prompt, every session/update notification
// along the way) arrives asynchronously over a *separate*, long-lived SSE
// stream opened via `GET /acp` — one connection-scoped stream (no
// Acp-Session-Id header) established right after Initialize, and one
// session-scoped stream (with Acp-Session-Id) established once NewSession's
// result is observed to carry a sessionId. Frames are correlated back to
// the request that's waiting for them by JSON-RPC id. Verified directly
// against both a real running container and the exact pinned commit of
// github.com/agentclientprotocol/rust-sdk goose depends on (its own
// client.rs and http_server.rs) — not guessed from the "202" status code
// alone.
//
// Both streams are read by a background goroutine each (started in
// Initialize and NewSession respectively) that outlives any single turn —
// necessary because a chat conversation reattaches to the same Client
// across multiple turns (see chatsandbox.State) without calling Initialize
// or NewSession again. Close tears them down; callers must call it once
// this Client is done for good (see internal/handler's tearDownSandbox and
// TeardownPausedChatSandbox).
type Client struct {
	baseURL    string
	secretKey  string
	httpClient *http.Client

	// connectionID is the Acp-Connection-Id returned by initialize's
	// response header — required on every following request and on the
	// connection-scoped SSE stream. Distinct from the ACP-level sessionId
	// returned by session/new; see the migration doc's "two distinct
	// session concepts" note.
	connectionID string
	// supportsLoadSession records initialize's agentCapabilities.loadSession
	// — see LoadSession's own doc comment for why this is checked rather
	// than assumed to be true.
	supportsLoadSession bool
	// supportsCloseSession records initialize's
	// agentCapabilities.sessionCapabilities.close — see CloseSession's own
	// doc comment for what it enables.
	supportsCloseSession bool
	// sessionID/sessionStream are set once, by NewSession or LoadSession —
	// this Client only ever drives exactly one ACP session for its
	// container's whole lifetime (including across resumed chat turns),
	// never session/fork or multiple concurrent sessions, so a single field
	// each is enough; no need for the map-of-sessions generality the
	// reference client needs.
	sessionID     string
	sessionStream *frameStream
	// cancelSession tears down just sessionStream's underlying GET request
	// — see attachSessionStream's own doc comment for why this Client
	// needs to be able to replace that stream (a failed LoadSession falling
	// back to a fresh NewSession) without cancelStreams' whole-Client
	// teardown.
	cancelSession context.CancelFunc

	// connStream is the connection-scoped SSE stream established by
	// Initialize — carries session/new's response (and, in principle, any
	// other connection-scoped traffic, though this Client never sends any).
	connStream *frameStream

	// cancelStreams bounds the connection stream's lifetime. The session
	// stream has its own cancellation function and is stopped by Close too.
	cancelStreams context.CancelFunc

	permissionGate *PermissionGate

	nextID atomic.Int64
}

// NewClient builds a client for a container reachable at baseURL (e.g.
// "http://172.18.0.5:3284"), authenticated with the same secret passed to
// that container as GOOSE_SERVER__SECRET_KEY.
func NewClient(baseURL, secretKey string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL:       baseURL,
		secretKey:     secretKey,
		httpClient:    httpClient,
		cancelStreams: func() {},
	}
}

// Close ends this client's background SSE streams. Safe to call on a nil
// *Client (no-op, so callers don't need a separate nil check at every
// teardown call site) and safe to call more than once.
func (c *Client) Close() {
	if c == nil {
		return
	}
	c.cancelStreams()
	if c.cancelSession != nil {
		c.cancelSession()
	}
}

// Initialize performs the ACP handshake and captures the connection id.
// Must be called exactly once, before NewSession. Unlike every other call
// in this package, initialize's response arrives synchronously in this
// POST's own body (still plain JSON, not SSE-framed) — see the package doc
// comment on Client for why every other call differs.
func (c *Client) Initialize(ctx context.Context) error {
	id := c.nextID.Add(1)
	body, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  "initialize",
		Params:  initializeParams{ProtocolVersion: 1, ClientCapabilities: map[string]any{}},
	})
	if err != nil {
		return fmt.Errorf("acp: initialize: encoding request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/acp", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("acp: initialize: building request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	// application/json only, not "application/json, text/event-stream" —
	// initialize's response is never SSE-framed regardless of what's
	// accepted here, and every other call in this package sends the same
	// application/json-only Accept (see post's doc comment).
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Secret-Key", c.secretKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("acp: initialize: sending request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	connectionID := resp.Header.Get("Acp-Connection-Id")

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("acp: initialize: unexpected status %d: %s", resp.StatusCode, msg)
	}

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxMessageBytes+1))
	if err != nil {
		return fmt.Errorf("acp: initialize: reading response: %w", err)
	}
	if len(respBody) > maxMessageBytes {
		return fmt.Errorf("acp: initialize: reading response: %w", errMessageTooLarge)
	}
	var frame rpcFrame
	if err := json.Unmarshal(respBody, &frame); err != nil {
		return fmt.Errorf("acp: initialize: decoding response: %w", err)
	}
	if frame.Error != nil {
		return fmt.Errorf("acp: initialize: %w", frame.Error)
	}
	if connectionID == "" {
		return errors.New("acp: initialize response missing Acp-Connection-Id header")
	}

	// Best-effort: a decode failure here (an unexpected result shape from
	// some future goose version) leaves both capabilities false rather than
	// failing Initialize itself — the caller still gets a working
	// connection, just one LoadSession/CloseSession correctly refuses to
	// use.
	var result initializeResult
	_ = json.Unmarshal(frame.Result, &result)
	c.supportsLoadSession = result.AgentCapabilities.LoadSession
	c.supportsCloseSession = result.AgentCapabilities.SessionCapabilities.Close != nil
	c.connectionID = connectionID

	streamCtx, cancel := context.WithCancel(context.Background())
	c.cancelStreams = cancel
	c.connStream = c.startStream(streamCtx, "")
	return nil
}
