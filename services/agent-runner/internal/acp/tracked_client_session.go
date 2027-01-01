package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// NewSession opens a new ACP conversation session inside the container and
// returns its sessionId, used in every subsequent Prompt call. cwd must be
// a directory the container's own user can access — /root is a common trap
// on the stock goose image (uid 1000, user "goose"); see the migration
// doc's session/new gotcha.
func (c *Client) NewSession(ctx context.Context, cwd string, mcpServers []MCPServerConfig) (string, error) {
	if c.connectionID == "" {
		return "", errors.New("acp: NewSession called before Initialize")
	}
	id := c.nextID.Add(1)
	params := NewSessionParams{
		Cwd:        cwd,
		MCPServers: []MCPServerConfig{},
		Meta:       &NewSessionMeta{EnabledExtensions: buildEnabledExtensions(mcpServers)},
	}
	if err := c.post(ctx, id, "session/new", params, ""); err != nil {
		return "", fmt.Errorf("acp: session/new: %w", err)
	}

	frame, err := c.awaitResponse(ctx, id, c.connStream)
	if err != nil {
		return "", fmt.Errorf("acp: session/new: %w", err)
	}
	if frame.Error != nil {
		return "", fmt.Errorf("acp: session/new: %w", frame.Error)
	}
	var result newSessionResult
	if err := json.Unmarshal(frame.Result, &result); err != nil {
		return "", fmt.Errorf("acp: session/new: decoding result: %w", err)
	}
	if result.SessionID == "" {
		return "", errors.New("acp: session/new: empty sessionId in result")
	}

	// session/prompt's response and every session/update notification for
	// this session arrive on this session's own stream, never the
	// connection-scoped one — must be established before the first Prompt
	// call, so do it now rather than lazily.
	c.sessionID = result.SessionID
	c.attachSessionStream(result.SessionID)
	return result.SessionID, nil
}

// LoadSession resumes sessionID (a value NewSession previously returned,
// persisted by the caller across this Client's own lifetime — see
// executor.Executor.attachEnvironmentSession) instead of starting a blank
// one, giving goose its own conversation memory back across turns rather
// than a fresh, context-less session every time.
//
// Requires goose to have advertised initialize's agentCapabilities.
// loadSession as true (it does, as of goose 1.46.0 — verified directly
// against a real goose serve instance, not assumed from the ACP spec
// alone; re-confirmed live against goose 1.50.1 on 2026-09-15, see
// types.go's package doc comment) — checked explicitly here rather than
// just letting a non-supporting agent's session/load response come back
// some unpredictable way.
//
// Per the ACP spec (and verified the same way against 1.46.0 — not
// independently re-exercised on 1.50.1, which only re-checked initialize's
// capability flag above, not this deeper replay behavior — see types.go's
// doc comment), including that it works from a *different* connection than
// the one that originally created the session — the expected shape here,
// since every turn builds a fresh Client/connection — the Agent replays
// the session's entire history as
// session/update notifications on the session-scoped stream before
// responding on that same stream — never the connection-scoped one, unlike
// session/new's response (there is no session-scoped stream yet at that
// point; here there already is, since the caller supplies the id instead
// of receiving one back). Those replayed notifications are intentionally
// discarded (this call doesn't accept an onEvent callback the way Prompt
// does): they're goose's own internal context rebuild, not new activity,
// and every one of those turns' events is already persisted in Paca's own
// agent_conversation_events from when they first actually happened —
// awaitResponse already skips anything that isn't the matching response
// id, the same way it does for NewSession.
func (c *Client) LoadSession(ctx context.Context, sessionID, cwd string, mcpServers []MCPServerConfig) error {
	if c.connectionID == "" {
		return errors.New("acp: LoadSession called before Initialize")
	}
	if !c.supportsLoadSession {
		return errors.New("acp: LoadSession: agent did not advertise the loadSession capability at initialize")
	}

	stream := c.attachSessionStream(sessionID)

	id := c.nextID.Add(1)
	params := LoadSessionParams{
		SessionID:  sessionID,
		Cwd:        cwd,
		MCPServers: []MCPServerConfig{},
		Meta:       &NewSessionMeta{EnabledExtensions: buildEnabledExtensions(mcpServers)},
	}
	if err := c.post(ctx, id, "session/load", params, sessionID); err != nil {
		return fmt.Errorf("acp: session/load: %w", err)
	}

	frame, err := c.awaitResponse(ctx, id, stream)
	if err != nil {
		return fmt.Errorf("acp: session/load: %w", err)
	}
	if frame.Error != nil {
		return fmt.Errorf("acp: session/load: %w", frame.Error)
	}

	c.sessionID = sessionID
	return nil
}

// CloseSession asks goose to close sessionID, releasing the in-memory agent
// and any MCP server subprocesses spawned for that session. A static
// environment's container keeps `goose serve` alive across conversations,
// so without this call every conversation's session and MCP children stay
// resident until the container is recreated or runs out of memory; ephemeral
// sandboxes never noticed because their container is stopped after the turn.
//
// No-op when goose did not advertise agentCapabilities.sessionCapabilities.
// close in initialize (older or non-goose ACP agents). Per ACP's
// session/close contract, an unknown/not-active session (-32002) is treated
// as success because closing is idempotent. Callers still need a bounded
// context; Client has no timeout of its own.
func (c *Client) CloseSession(ctx context.Context, sessionID string) error {
	if c.connectionID == "" {
		return errors.New("acp: CloseSession called before Initialize")
	}
	if !c.supportsCloseSession {
		return nil
	}
	if sessionID == "" {
		return errors.New("acp: CloseSession called with empty session id")
	}
	if c.sessionStream == nil {
		return errors.New("acp: CloseSession called before NewSession/LoadSession")
	}
	id := c.nextID.Add(1)
	if err := c.post(ctx, id, "session/close", closeSessionParams{SessionID: sessionID}, sessionID); err != nil {
		return fmt.Errorf("acp: session/close: %w", err)
	}
	frame, err := c.awaitResponse(ctx, id, c.sessionStream)
	if err != nil {
		return fmt.Errorf("acp: session/close: %w", err)
	}
	if frame.Error != nil {
		if frame.Error.Code == -32002 {
			return nil
		}
		return fmt.Errorf("acp: session/close: %w", frame.Error)
	}
	return nil
}

// SessionInfo fetches goose's own current title for sessionID via the
// goose-specific "_goose/unstable/session/info" extension method — see
// GooseNewSessionDefaultTitle's doc comment for how this was verified; there
// is no equivalent in the standard ACP spec. Returns "" (with a nil error)
// both when goose hasn't named the session yet (still
// GooseNewSessionDefaultTitle — this method returns it as-is, leaving that
// comparison to the caller) and when the peer doesn't support the method at
// all (JSON-RPC "Method not found", -32601 — an older goose, or some future
// non-goose ACP peer): naming is a best-effort enhancement, never something
// a caller should treat as fatal to the turn.
func (c *Client) SessionInfo(ctx context.Context, sessionID string) (string, error) {
	if c.sessionStream == nil {
		return "", errors.New("acp: SessionInfo called before NewSession/LoadSession")
	}
	id := c.nextID.Add(1)
	if err := c.post(ctx, id, "_goose/unstable/session/info", map[string]string{"sessionId": sessionID}, sessionID); err != nil {
		return "", fmt.Errorf("acp: session/info: %w", err)
	}
	frame, err := c.awaitResponse(ctx, id, c.sessionStream)
	if err != nil {
		return "", fmt.Errorf("acp: session/info: %w", err)
	}
	if frame.Error != nil {
		if frame.Error.Code == -32601 {
			return "", nil
		}
		return "", fmt.Errorf("acp: session/info: %w", frame.Error)
	}
	var result sessionInfoResult
	if err := json.Unmarshal(frame.Result, &result); err != nil {
		return "", fmt.Errorf("acp: session/info: decoding result: %w", err)
	}
	return result.Session.Title, nil
}

// attachSessionStream (re)establishes this Client's one session-scoped SSE
// stream for sessionID, tearing down any previous one first via
// cancelSession — needed because a caller can fall back from a failed
// LoadSession to a fresh NewSession on the same Client (see
// executor.Executor.attachEnvironmentSession): without explicitly closing
// the abandoned stream first, its still-open GET request would leak for
// this Client's entire remaining lifetime, since goose's ACP transport
// allows only one active subscriber per session scope — the old stream
// can't just be silently replaced, it has to actually be torn down.
// Derives its own context from streamCtx (not a plain streamCtx reuse the
// way connStream gets away with, since connStream is only ever established
// once) so that teardown is possible without cancelling connStream or
// requiring the whole Client to Close.
func (c *Client) attachSessionStream(sessionID string) *frameStream {
	if c.cancelSession != nil {
		c.cancelSession()
	}
	sessionCtx, cancel := context.WithCancel(context.Background())
	c.cancelSession = cancel
	c.sessionStream = c.startStream(sessionCtx, sessionID)
	return c.sessionStream
}

// buildEnabledExtensions turns mcpServers into session/new's
// _meta.enabledExtensions, always prepending the "skills" platform
// extension — see GooseExtension's doc comment for why both must travel
// together here instead of mcpServers going through the plain top-level
// field.
