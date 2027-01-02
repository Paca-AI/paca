package handler

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/chatsandbox"
	"github.com/Paca-AI/agent-runner/internal/messaging"
	"github.com/Paca-AI/agent-runner/internal/registry"
)

// HandleControl processes a stop/pause/heartbeat directive for a
// conversation. For stop/pause, if a turn is actually in flight on this
// replica, the real work (the "stopped"/"paused" status write and its
// publishes) happens in Handle itself once it observes runCtx cancel —
// HandleControl's job there is only to make that cancellation happen, with
// the right InterruptReason so Handle knows which one fired.
//
// Stop has a second case Handle can never see: a chat conversation *paused
// between turns*, with no turn in flight at all — mirrors worker.py's
// _handle_control falling through to teardown_paused_chat_sandbox when
// stop_events has no entry for this conversation.
func (h *Handler) HandleControl(ctx context.Context, c messaging.Control) error {
	switch c.Type {
	case messaging.ControlStop:
		if h.InFlight.InterruptWithReason(c.ConversationID, registry.ReasonStop) {
			return nil
		}
		if h.dispatchACPControl(ctx, c.ConversationID, "stop_turn") {
			return nil
		}
		if h.TeardownPausedChatSandbox(ctx, c.ConversationID) {
			h.Log.Info("agent-runner: stopped a paused chat sandbox via control message",
				"conversation_id", c.ConversationID)
			return nil
		}
		if h.TeardownIdleProviderCLIClient(c.ConversationID) {
			h.Log.Info("agent-runner: closed an idle provider_cli client via control message",
				"conversation_id", c.ConversationID)
			return nil
		}
		h.Log.Info("agent-runner: control message for a conversation not running on this replica",
			"conversation_id", c.ConversationID, "type", c.Type)

	case messaging.ControlPause:
		if h.InFlight.InterruptWithReason(c.ConversationID, registry.ReasonPause) {
			return nil
		}
		if h.dispatchACPControl(ctx, c.ConversationID, "pause_turn") {
			return nil
		}
		// No-op if nothing is running — this is the assistant-UI stop
		// button; a chat conversation already paused between turns has
		// nothing further to interrupt (mirrors worker.py's pause
		// branch, which has no teardown_paused_chat_sandbox-equivalent
		// fallback).
		h.Log.Info("agent-runner: control message for a conversation not running on this replica",
			"conversation_id", c.ConversationID, "type", c.Type)

	case messaging.ControlHeartbeat:
		// Refreshes a paused chat sandbox's idle timer — see
		// chatsandbox.Registry.Touch and the idle reaper in
		// cmd/agent-runner/main.go. A no-op (nothing to refresh) for every
		// other case: no chat sandbox for this conversation, or a mismatched
		// project_id (Touch's own cross-check).
		h.ChatSandboxes.Touch(c.ConversationID, c.ProjectID)

	case messaging.ControlPermissionAnswer:
		// The request stays open when the bridge is away: it is the bridge
		// that closes it, so the person can answer again.
		if !h.dispatchToACPBridge(ctx, c.ConversationID, map[string]any{
			"type":        "permission_answer",
			"request_id":  c.Answer.RequestID,
			"option_id":   c.Answer.OptionID,
			"answered_by": c.Answer.AnsweredBy,
		}) {
			h.Log.Warn("agent-runner: permission answer not delivered: the agent's bridge is not connected",
				"conversation_id", c.ConversationID)
		}
	}
	return nil
}

// TeardownPausedChatSandbox tears down conversationID's paused chat sandbox
// if one is registered — mirrors executor.py's teardown_paused_chat_sandbox.
// Returns false (nothing to do) if none is found, which HandleControl's
// stop case treats as "not running on this replica" the same as before this
// existed. Exported so cmd/agent-runner/main.go's idle reaper can call the
// same teardown HandleControl's stop path uses, instead of a second
// hand-copied version drifting out of sync with it.
//
// Safe against the race teardown_paused_chat_sandbox's own docstring calls
// out (a turn for this conversation starting concurrently on this replica):
// Handle registers with InFlight *before* it reads ChatSandboxes.Get (see
// Handle's own comment on that ordering), so the InFlight.IsRegistered check
// below reliably catches an in-progress turn that has already started
// relying on this sandbox and refuses to tear it down out from under it —
// callers (the idle reaper, HandleControl's stop path) get false back and
// simply treat that conversation as "not idle"/"nothing to stop" this time
// around. If no turn has registered yet, Pop still only succeeds once, so at
// most one of "a turn starts and reattaches" or "this stop tears it down"
// wins, never both partially.
//
// That "IsRegistered reliably catches it" claim only holds because the
// check and the Pop below share resumeLock with Handle's own
// Register-then-Get sequence: on its own, IsRegistered-then-Pop is just as
// much a check-then-act race as Register-then-Get is — a concurrent Handle
// call could Register and Get in the gap between this function's own check
// and its Pop, no less than this function could Pop in the gap Handle's
// comment describes. resumeLock makes the two sequences mutually exclusive
// per conversation_id instead of independently racy, so whichever of
// "resume" or "tear down" reaches the lock first is the one that actually
// happens.
func (h *Handler) TeardownPausedChatSandbox(ctx context.Context, conversationID uuid.UUID) bool {
	unlock := h.resumeLock().Lock(conversationID)
	registered := h.InFlight.IsRegistered(conversationID)
	var state *chatsandbox.State
	var ok bool
	if !registered {
		state, ok = h.ChatSandboxes.Pop(conversationID)
	}
	unlock()

	if registered || !ok {
		return false
	}
	state.Client.Close()
	if err := h.Executor.StopSandbox(context.WithoutCancel(ctx), state.Handle); err != nil {
		h.Log.Warn("agent-runner: failed to stop paused chat sandbox",
			"conversation_id", conversationID, "error", err)
	}
	if err := h.ConvRepo.UpdateStatus(ctx, conversationID, "stopped", nil); err != nil {
		h.Log.Warn("agent-runner: failed to record stopped status for paused chat sandbox",
			"conversation_id", conversationID, "error", err)
	}
	h.publishTerminalStatus(ctx, state.ProjectID, conversationID, state.ActorAccountID, "stopped", "agent.conversation.stopped")
	return true
}

// closeACPSession makes a bounded, best-effort ACP session/close call.
// context.WithoutCancel keeps it running when the turn's own context has
// already been cancelled or timed out, while preserving an earlier caller
// deadline (for example recordShutdownInterruption's detached budget) keeps
// shutdown teardown inside the shutdown drain window; otherwise
// sessionCloseTimeout caps an unresponsive goose serve. A nil client or
// empty session id is a no-op.
func closeACPSession(ctx context.Context, client *acp.Client, sessionID string) error {
	if client == nil || sessionID == "" {
		return nil
	}
	deadline := time.Now().Add(sessionCloseTimeout)
	if callerDeadline, ok := ctx.Deadline(); ok && callerDeadline.Before(deadline) {
		deadline = callerDeadline
	}
	closeCtx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	defer cancel()
	return client.CloseSession(closeCtx, sessionID)
}

// TeardownIdleProviderCLIClient closes conversationID's idle-cached ACP
// client, if one is registered — the ProviderCLIEnvClients counterpart to
// TeardownPausedChatSandbox above, called by the idle reaper
// (cmd/agent-runner/main.go's reapIdleProviderCLIClients).
//
// Deliberately much thinner than TeardownPausedChatSandbox: closing this
// client is an internal connection-pooling cleanup, invisible to the
// conversation itself — unlike a paused *chat* sandbox (whose container is
// actually running and costing resources, and whose "paused" status is
// user-visible), the underlying environment container here keeps running
// regardless (docs/ai-agent/environment-management.md's "Conversation
// attach path" — never this registry's to stop), and the conversation's own
// status is already "finished" from its last real turn. So there is no
// sandbox to stop and no status to change: the next turn just reattaches
// fresh via a plain session/new the same way it always did before this
// registry existed, exactly as if this conversation had never been kept
// warm at all — the only thing lost is the connection-reuse optimization
// this idle entry existed to provide, not any conversation-visible state.
//
// Same InFlight/resumeLock race-safety reasoning as
// TeardownPausedChatSandbox — see its own doc comment. The lock is held
// across Pop, session/close, and Client.Close: releasing it before the close
// lets a new trigger register and attach a fresh session with the same id,
// which goose's server-wide on_close_session would then cancel.
func (h *Handler) TeardownIdleProviderCLIClient(conversationID uuid.UUID) bool {
	unlock := h.resumeLock().Lock(conversationID)
	defer unlock()

	if h.InFlight.IsRegistered(conversationID) {
		return false
	}
	state, ok := h.ProviderCLIEnvClients.Pop(conversationID)
	if !ok {
		return false
	}
	if err := closeACPSession(context.Background(), state.Client, state.SessionID); err != nil && h.Log != nil {
		h.Log.Warn("agent-runner: failed to close idle provider_cli acp session",
			"conversation_id", conversationID,
			"session_id", state.SessionID,
			"error", err)
	}
	state.Client.Close()
	return true
}
