// Package bridge is the WebSocket client half of the daemon: it connects to
// Paca's ACP bridge endpoint, reconnects with backoff, and dispatches
// start_turn/stop_turn/pause_turn/permission_answer messages to a Handler. Port of the old
// Python bridge's bridge_client.py — none of this depends on OpenHands or
// even on ACP; it's purely the wire protocol described in
// services/agent-runner/internal/acpbridge/server.go.
package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	heartbeatInterval = 20 * time.Second
	initialBackoff    = 1 * time.Second
	maxBackoff        = 30 * time.Second
	// sendRetryInterval is how long the sender loop waits between retries
	// of the head-of-line outbox message while disconnected (or right after
	// a send attempt failed) — short enough to pick up a reconnect
	// quickly, long enough not to spin tightly.
	sendRetryInterval = 500 * time.Millisecond
	// outboxSize bounds the outbox so a long disconnect during an
	// event-heavy conversation can't grow it without limit. Send still
	// blocks rather than dropping on overflow (deliberate backpressure on
	// the caller instead of unbounded memory growth).
	outboxSize = 5000
	// messageReadLimit overrides coder/websocket's 32KiB default (see
	// connectOnce) — this daemon routinely sends "event" frames larger than
	// that (a verbose command's output, a sizeable file diff, forwarded
	// through from a raw ACP session/update almost verbatim), which
	// otherwise gets the connection killed by the server with a
	// StatusMessageTooBig close frame. Set here too, symmetrically, in case
	// the server ever needs to send something this large back. Must match
	// services/agent-runner/internal/acpbridge/server.go's
	// bridgeMessageReadLimit — a mismatch just means whichever side has the
	// smaller limit is still the one that can get disconnected.
	messageReadLimit = 10 * 1024 * 1024 // 10 MiB
)

// SendFunc enqueues one outbound message (an "event" or "turn_status"
// frame). It blocks if the outbox is full, and returns ctx.Err() if ctx is
// done first.
type SendFunc func(ctx context.Context, msg map[string]any) error

// Handler reacts to messages the server sends down the bridge connection.
// Both methods must return quickly — they're called inline from the
// connection's read loop, so any real work (spawning a subprocess, driving
// an ACP turn) belongs on a goroutine each kicks off itself, not inline.
type Handler interface {
	StartTurn(ctx context.Context, msg map[string]any)
	// Interrupt cancels the in-flight turn. pause is true for pause_turn (the
	// composer's stop button), where the server expects the bridge to report
	// the resulting "finished" status; false for stop_turn, which the API has
	// already recorded as "stopped".
	Interrupt(conversationID string, pause bool)
	// AnswerPermission hands over a person's answer to a permission request
	// the Handler reported.
	AnswerPermission(msg map[string]any)
	// Waiting names the conversations whose agent waits for such an answer.
	Waiting() []string
}

// capabilities tells the server what this bridge can do beyond the first
// version of the protocol. "permission_requests": it honors
// start_turn's acp_auto_approve and reports what the agent asks.
var capabilities = []string{"permission_requests"}

// Credential returns the fields that prove who is connecting, for the hello
// frame of one connection.
type Credential func(ctx context.Context) (map[string]string, error)

// Token is the agent's local-bridge token.
func Token(token string) Credential {
	return func(context.Context) (map[string]string, error) {
		return map[string]string{"token": token}, nil
	}
}

// fatal is an error that reconnecting cannot fix.
type fatal struct{ error }

func (f fatal) Unwrap() error { return f.error }

// Fatal marks a Credential error that must stop the bridge, such as a revoked
// sign-in.
func Fatal(err error) error { return fatal{err} }

// Client is the bridge daemon's connection to one Paca instance.
type Client struct {
	// AllowInsecure permits an unencrypted connection to another machine;
	// see CheckServerURL. Set it before RunForever.
	AllowInsecure bool

	server     string
	url        string
	agentID    string
	credential Credential
	workspace  string
	handler    Handler
	log        *slog.Logger

	conn   atomic.Pointer[websocket.Conn]
	outbox chan map[string]any
}

// New builds a Client for the given Paca server, agent id, and credential. newHandler constructs the message handler, given this Client's own
// Send method — mirrors the old bridge_client.py wiring its
// ConversationRunner up with `self._send` before the object is otherwise
// complete.
func New(server, agentID string, credential Credential, workspace string, log *slog.Logger, newHandler func(SendFunc) Handler) *Client {
	if log == nil {
		log = slog.Default()
	}
	c := &Client{
		server:     server,
		url:        toBridgeWSURL(server),
		agentID:    agentID,
		credential: credential,
		workspace:  workspace,
		log:        log,
		outbox:     make(chan map[string]any, outboxSize),
	}
	c.handler = newHandler(c.Send)
	return c
}

// toBridgeWSURL turns a Paca base URL (http(s)://host) into the bridge
// WebSocket URL, matching bridge_client.py's to_bridge_ws_url exactly
// (including discarding any path component of server).
func toBridgeWSURL(server string) string {
	u, err := url.Parse(server)
	if err != nil {
		return server
	}
	scheme := "ws"
	if u.Scheme == "https" || u.Scheme == "wss" {
		scheme = "wss"
	}
	out := url.URL{Scheme: scheme, Host: u.Host, Path: "/agent-bridge/ws"}
	return out.String()
}

// Send enqueues msg for delivery by the sender loop, retried across
// reconnects until it succeeds — see outboxSize's doc comment for why this
// blocks rather than drops on a full outbox.
func (c *Client) Send(ctx context.Context, msg map[string]any) error {
	select {
	case c.outbox <- msg:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RunForever connects, reconnects with exponential backoff on any failure,
// and dispatches inbound messages to the Handler until ctx is done.
func (c *Client) RunForever(ctx context.Context) error {
	if err := CheckServerURL(c.server, c.AllowInsecure); err != nil {
		return err
	}
	// The sender ends with this function, which can return before ctx is done.
	ctx, cancel := context.WithCancel(ctx)
	senderDone := make(chan struct{})
	go func() { defer close(senderDone); c.senderLoop(ctx) }()
	defer func() { cancel(); <-senderDone }()

	backoff := initialBackoff
	for {
		err := c.connectOnce(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var stop fatal
		if errors.As(err, &stop) {
			return stop.error
		}
		if err != nil {
			c.log.Warn("bridge: connection lost, reconnecting", "error", err, "backoff", backoff)
		} else {
			backoff = initialBackoff
		}
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return ctx.Err()
		}
		if next := backoff * 2; next <= maxBackoff {
			backoff = next
		} else {
			backoff = maxBackoff
		}
	}
}

func (c *Client) connectOnce(ctx context.Context) error {
	// Before dialing: the server gives a new connection only a few seconds
	// to say who it is.
	credential, err := c.credential(ctx)
	if err != nil {
		return fmt.Errorf("credential: %w", err)
	}
	hello := map[string]any{"type": "hello", "agent_id": c.agentID, "capabilities": capabilities}
	for name, value := range credential {
		hello[name] = value
	}
	c.log.Info("bridge: connecting", "url", c.url)
	conn, _, err := websocket.Dial(ctx, c.url, &websocket.DialOptions{
		HTTPClient: dialClient(c.AllowInsecure),
	})
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(messageReadLimit)

	if err := wsjson.Write(ctx, conn, hello); err != nil {
		return fmt.Errorf("sending hello: %w", err)
	}
	var ack map[string]any
	if err := wsjson.Read(ctx, conn, &ack); err != nil {
		return fmt.Errorf("reading hello_ack: %w", err)
	}
	if t, _ := ack["type"].(string); t != "hello_ack" {
		return fmt.Errorf("bridge rejected connection: %v", ack)
	}
	c.conn.Store(conn)
	defer c.conn.Store(nil)
	c.log.Info("bridge: connected — serving ACP conversations", "workspace", c.workspace)
	// Not only at the next heartbeat: a turn that was stopped while the bridge
	// was away keeps its session busy until the server repeats the stop.
	if len(c.handler.Waiting()) > 0 {
		if err := c.ping(ctx, conn); err != nil {
			return fmt.Errorf("sending ping: %w", err)
		}
	}

	heartbeatCtx, cancelHeartbeat := context.WithCancel(ctx)
	defer cancelHeartbeat()
	go c.heartbeatLoop(heartbeatCtx, conn)

	for {
		var msg map[string]any
		if err := wsjson.Read(ctx, conn, &msg); err != nil {
			return fmt.Errorf("reading message: %w", err)
		}
		c.handleMessage(ctx, msg)
	}
}

func (c *Client) heartbeatLoop(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if err := c.ping(ctx, conn); err != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

func (c *Client) ping(ctx context.Context, conn *websocket.Conn) error {
	msg := map[string]any{"type": "ping"}
	// The server answers with a stop for a turn whose stop got lost.
	if waiting := c.handler.Waiting(); len(waiting) > 0 {
		msg["waiting"] = waiting
	}
	return wsjson.Write(ctx, conn, msg)
}

func (c *Client) handleMessage(ctx context.Context, msg map[string]any) {
	msgType, _ := msg["type"].(string)
	switch msgType {
	case "start_turn":
		c.handler.StartTurn(ctx, msg)
	case "stop_turn", "pause_turn":
		convID, _ := msg["conversation_id"].(string)
		c.handler.Interrupt(convID, msgType == "pause_turn")
	case "permission_answer":
		c.handler.AnswerPermission(msg)
	case "pong":
		// no-op
	default:
		c.log.Warn("bridge: unknown message type from server", "type", msgType)
	}
}

// senderLoop drains the outbox in order, retrying a message across
// reconnects instead of dropping it. Runs for the lifetime of the process —
// one instance survives every individual WebSocket connection.
func (c *Client) senderLoop(ctx context.Context) {
	for {
		var msg map[string]any
		select {
		case msg = <-c.outbox:
		case <-ctx.Done():
			return
		}
		for {
			conn := c.conn.Load()
			if conn == nil {
				select {
				case <-time.After(sendRetryInterval):
					continue
				case <-ctx.Done():
					return
				}
			}
			if err := wsjson.Write(ctx, conn, msg); err != nil {
				c.log.Warn("bridge: failed to send, will retry once reconnected",
					"type", msg["type"], "error", err)
				select {
				case <-time.After(sendRetryInterval):
					continue
				case <-ctx.Done():
					return
				}
			}
			break
		}
	}
}
