package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Prompt sends a message to an ACP session and waits for its terminal result.
func (c *Client) Prompt(
	ctx context.Context,
	sessionID string,
	prompt []ContentBlock,
	maxToolCalls int,
	onEvent func(Event),
) (stopReason string, usage *Usage, err error) {
	if c.connectionID == "" {
		return "", nil, errors.New("acp: Prompt called before Initialize")
	}
	if c.sessionStream == nil {
		return "", nil, errors.New("acp: Prompt called before NewSession/LoadSession")
	}
	stream := c.sessionStream

	answered := false
	defer func() {
		if !answered {
			_ = c.cancelRun(sessionID)
		}
	}()

	for attempt := 0; ; attempt++ {
		id := c.nextID.Add(1)
		if postErr := c.post(ctx, id, "session/prompt", promptParams{SessionID: sessionID, Prompt: prompt}, sessionID); postErr != nil {
			return "", nil, fmt.Errorf("acp: session/prompt: %w", postErr)
		}
		stopReason, usage, err = c.awaitTurn(ctx, stream, id, maxToolCalls, onEvent)
		if err == nil {
			answered = true
			return stopReason, usage, nil
		}
		// The previous turn's run was still active when this prompt landed.
		// Cancel it, give goose a moment to clear it, then send this turn's
		// message again — the alternative is failing the user's message for
		// a run nobody is waiting on any more. A rejected prompt costs
		// nothing (goose answers -32602 immediately, no model call), so the
		// budget is spent on waiting, not on retries.
		if attempt >= maxRunActiveRetries || !isRunActiveError(err) || c.cancelRun(sessionID) != nil {
			return "", nil, err
		}
		select {
		case <-time.After(runActiveRetryDelay):
		case <-ctx.Done():
			return "", nil, ctx.Err()
		}
	}
}

// runActiveRetryDelay is how long Prompt waits, after cancelling a run that
// was still active when its prompt landed, before sending that prompt again;
// maxRunActiveRetries is how many such waits a single turn may spend.
// Measured against goose 1.50.1 with a `sleep 60` tool call in flight:
// session/cancel cleared the run such that the next prompt was accepted
// 1.8–3.8s later (the probe polled every 2s, so that is the interval, not an
// upper bound), hence two retries rather than one — a single 2s wait still
// loses the message for a run on the slow side of that range.
var runActiveRetryDelay = 2 * time.Second

const maxRunActiveRetries = 2

// cancelTimeout bounds cancelRun's own request — the caller's context is
// usually already cancelled on the paths that reach it.
const cancelTimeout = 5 * time.Second

// cancelRun asks goose to stop sessionID's in-flight run over
// session/cancel, the same call apps/cli's Runner.Interrupt makes.
// goose answers 202 immediately and unwinds the run on its own, ending it
// with stopReason "cancelled"; cancelling a session with no active run is a
// no-op there. Errors are only transport-level and, on every caller here,
// not actionable — the sandbox teardown that follows a stop drops the
// connection anyway.
func (c *Client) cancelRun(sessionID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cancelTimeout)
	defer cancel()
	if err := c.notify(ctx, "session/cancel", cancelParams{SessionID: sessionID}, sessionID); err != nil {
		return fmt.Errorf("acp: session/cancel: %w", err)
	}
	return nil
}

// isRunActiveError reports whether err is goose's -32602 for a
// session/prompt sent while the same session still has a run active.
func isRunActiveError(err error) bool {
	var rpcErr *rpcError
	return errors.As(err, &rpcErr) && rpcErr.Code == -32602 &&
		strings.Contains(rpcErr.Error(), "session already has active run")
}

// awaitTurn reads stream until id's terminal response arrives, forwarding
// every session/update notification along the way to onEvent and enforcing
// maxToolCalls — see Prompt's doc comments for both. Returns the turn's
// stopReason and usage on success, or the reason it stopped waiting
// (ctx.Err(), a goose error frame, or a dead stream).
func (c *Client) awaitTurn(
	ctx context.Context,
	stream *frameStream,
	id int64,
	maxToolCalls int,
	onEvent func(Event),
) (stopReason string, usage *Usage, err error) {
	toolCalls := 0
	toolNames := make(map[string]gooseToolIdentity)
	afterFired := make(map[string]bool)
	for {
		// Checked at the top of every iteration, not only when a channel
		// receive itself fails — mirrors the previous single-stream
		// client's identical guard (see its history): a channel receive
		// racing against an already-cancelled ctx isn't guaranteed to pick
		// the ctx.Done() case first if a frame is also immediately
		// available, which previously (against a real non-converging
		// server producing frames faster than onEvent's own blocking Redis
		// publishes could drain them) turned a "stop" press into a ~30s
		// delay.
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}

		select {
		case frame, ok := <-stream.Frames:
			if !ok {
				return "", nil, fmt.Errorf("session stream ended before a terminal response for id=%d: %w", id, stream.Err())
			}

			switch {
			case frame.isNotification() && frame.Method == "session/update":
				var note sessionUpdateNotification
				if err := json.Unmarshal(frame.Params, &note); err != nil {
					return "", nil, fmt.Errorf("decoding session/update: %w", err)
				}
				if callID, identity := toolIdentityFromUpdate(note.Update.raw); callID != "" && identity.ToolName != "" {
					toolNames[callID] = identity
				}
				if note.Update.Kind == UpdateToolCall {
					toolCalls++
					if maxToolCalls > 0 && toolCalls > maxToolCalls {
						return "", nil, ErrMaxToolCalls
					}
				}
				if note.Update.Kind == UpdateToolCallUpdate {
					// Before onEvent below, so executor-side enrichment
					// (diffs) observes any files the hook touched.
					c.runToolCallAfterHooks(ctx, note.Update.raw, id, toolCalls, toolNames, afterFired)
				}
				if onEvent != nil {
					onEvent(Event{Kind: note.Update.Kind, Raw: note.Update.raw})
				}

			case isIncomingRequest(frame):
				if err := c.handleServerRequest(ctx, frame, id, toolCalls, toolNames); err != nil {
					if ctx.Err() != nil {
						return "", nil, ctx.Err()
					}
					return "", nil, fmt.Errorf("acp: replying to %s: %w", frame.Method, err)
				}

			case frame.isResponse() && frame.ID != nil && frame.ID.equalNumber(id):
				if frame.Error != nil {
					return "", nil, fmt.Errorf("%w", frame.Error)
				}
				var result promptResult
				if err := json.Unmarshal(frame.Result, &result); err != nil {
					return "", nil, fmt.Errorf("decoding result: %w", err)
				}
				return result.StopReason, result.Usage, nil

			default:
				// A response to some other (e.g. an earlier, since-abandoned)
				// request id, or any other unrecognized shape — not expected
				// given this Client drives exactly one request at a time per
				// session, but not fatal either; keep waiting for the
				// response that matters.
			}

		case <-ctx.Done():
			return "", nil, ctx.Err()
		}
	}
}

// post sends one JSON-RPC request over POST and confirms goose accepted it
// — the actual response arrives asynchronously on the relevant stream
// (connection-scoped for session/new, session-scoped for everything else),
// never in this call's own HTTP response body.
