package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

func (c *Client) post(ctx context.Context, id int64, method string, params any, sessionID string) error {
	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return fmt.Errorf("encoding request: %w", err)
	}
	return c.send(ctx, body, sessionID)
}

// notify sends one JSON-RPC notification — the same POST endpoint, an
// envelope with no id, so goose never answers it (202 and nothing else).
// session/cancel is the only one this Client sends.
func (c *Client) notify(ctx context.Context, method string, params any, sessionID string) error {
	body, err := json.Marshal(rpcNotification{JSONRPC: "2.0", Method: method, Params: params})
	if err != nil {
		return fmt.Errorf("encoding notification: %w", err)
	}
	return c.send(ctx, body, sessionID)
}

// send POSTs one already-encoded JSON-RPC message and confirms goose
// accepted it. Accept is application/json only (not text/event-stream) since
// a POST's own response is now always a bare status with no body worth
// negotiating a format for.
func (c *Client) send(ctx context.Context, body []byte, sessionID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/acp", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Secret-Key", c.secretKey)
	req.Header.Set("Acp-Connection-Id", c.connectionID)
	if sessionID != "" {
		req.Header.Set("Acp-Session-Id", sessionID)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("sending request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusAccepted && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("unexpected status %d: %s", resp.StatusCode, msg)
	}
	return nil
}

// awaitResponse blocks until the frame matching id arrives on stream,
// silently discarding anything else along the way — used by NewSession
// (which never expects any notifications first) and LoadSession (which
// does, its history-replay session/update notifications, deliberately
// discarded here rather than forwarded anywhere; see LoadSession's own doc
// comment), unlike Prompt, which forwards every notification to its
// caller's onEvent.
func (c *Client) awaitResponse(ctx context.Context, id int64, stream *frameStream) (rpcFrame, error) {
	for {
		if ctx.Err() != nil {
			return rpcFrame{}, ctx.Err()
		}
		select {
		case frame, ok := <-stream.Frames:
			if !ok {
				return rpcFrame{}, fmt.Errorf("connection stream ended before a response for id=%d: %w", id, stream.Err())
			}
			if frame.isResponse() && frame.ID != nil && frame.ID.equalNumber(id) {
				return frame, nil
			}
			// Not expected on a fresh connection stream with exactly one
			// pending request, but tolerated rather than treated as fatal —
			// same rationale as Prompt's identical default case.
		case <-ctx.Done():
			return rpcFrame{}, ctx.Err()
		}
	}
}

// frameStream reads SSE-framed JSON-RPC messages off a long-lived `GET
// /acp` request in the background, forwarding each decoded frame on
// Frames. Frames is closed once the stream ends for any reason (server
// close, network error, or ctx cancellation) — Err returns why, and is
// only meaningful once Frames has been drained and found closed.
type frameStream struct {
	Frames chan rpcFrame

	done chan struct{}
	err  error
}

// Err returns the reason this stream ended. Only valid to call after
// Frames has been observed closed (reading it any earlier is a data race
// with the goroutine that still owns it).
func (s *frameStream) Err() error {
	<-s.done
	return s.err
}

// startStream opens the connection-scoped (sessionID == "") or
// session-scoped SSE stream and reads it in the background until ctx is
// done or the stream itself ends. goose's ACP HTTP transport allows
// exactly one active subscriber per logical stream — a second concurrent
// GET for the same scope gets 409 Conflict — so callers must not call this
// twice for the same connection/session.
func (c *Client) startStream(ctx context.Context, sessionID string) *frameStream {
	s := &frameStream{Frames: make(chan rpcFrame), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		defer close(s.Frames)

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/acp", nil)
		if err != nil {
			s.err = fmt.Errorf("acp: stream: building request: %w", err)
			return
		}
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("X-Secret-Key", c.secretKey)
		req.Header.Set("Acp-Connection-Id", c.connectionID)
		if sessionID != "" {
			req.Header.Set("Acp-Session-Id", sessionID)
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			s.err = fmt.Errorf("acp: stream: sending request: %w", err)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			s.err = fmt.Errorf("acp: stream: unexpected status %d: %s", resp.StatusCode, msg)
			return
		}

		sse := newSSEReader(resp.Body)
		for {
			data, readErr := sse.Next()
			if len(data) > 0 {
				var frame rpcFrame
				if jsonErr := json.Unmarshal(data, &frame); jsonErr != nil {
					s.err = fmt.Errorf("acp: stream: decoding frame: %w", jsonErr)
					return
				}
				select {
				case s.Frames <- frame:
				case <-ctx.Done():
					s.err = ctx.Err()
					return
				}
			}
			if readErr != nil {
				switch {
				case errors.Is(readErr, io.EOF):
					s.err = errors.New("acp: stream: closed by server")
				case ctx.Err() != nil:
					s.err = ctx.Err()
				default:
					s.err = fmt.Errorf("acp: stream: reading stream: %w", readErr)
				}
				return
			}
		}
	}()
	return s
}
