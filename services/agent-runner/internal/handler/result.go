package handler

import (
	"context"
	"errors"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/executor"
	"github.com/Paca-AI/agent-runner/internal/registry"
)

func (h *Handler) handleConversationResult(ctx context.Context, trigger agent.Trigger, cfg *agent.Config, isChat bool, eventIndex int, latestCostUSD *float64, producedOutput bool, flushChunkBuf func(), result executor.Result, runErr error) error {
	if runErr != nil {
		// The process itself is shutting down (SIGTERM from a rollout, an
		// eviction or a node drain): ctx, which every turn derives from, is
		// cancelled. Checked before anything else because none of the
		// branches below can record a status on a cancelled ctx, which used
		// to leave the row "running" until the next process's startup
		// reconciliation failed it as orphaned. Any pending control reason
		// is discarded: the turn is lost either way.
		if ctx.Err() != nil {
			h.InFlight.TakeReason(trigger.ConversationID)
			h.recordShutdownInterruption(ctx, trigger, result)
			return nil
		}

		// A canceled runCtx means HandleControl's Interrupt actually fired
		// for this conversation (agent.stop/agent.pause — see registry.
		// Conversations) — an intentional interruption, not a failure. (The
		// process shutting down cancels it too, but that case is handled by
		// the ctx.Err() check above.)
		//
		// A DeadlineExceeded runCtx is executor.go's own turn timeout (see
		// defaultTimeoutMinutes) — deliberately marked "failed" here rather
		// than mirroring executor.py's _post_turn_status, which maps an
		// analogous polling timeout to a *successful* "finished" status.
		// That read as more confusing than useful to carry forward: a
		// timed-out turn that never actually completed looks identical to
		// one that did, from the conversation's own status field.
		if errors.Is(runErr, context.Canceled) {
			// Which control message actually fired — see registry.
			// Conversations.TakeReason. Must be read before InFlight.
			// Unregister (deferred above) clears it; "not found" fails safe
			// to a full stop rather than assuming a pause and leaving a
			// container no one will ever reattach to.
			reason, ok := h.InFlight.TakeReason(trigger.ConversationID)
			if !ok {
				reason = registry.ReasonStop
			}

			if isChat && trigger.EnvironmentID == nil && reason == registry.ReasonPause {
				// Interrupt-only pause — mirrors _keep_sandbox_alive's
				// is_chat && !errored && !shutdown case (a pause is never
				// "errored" or "shutdown"): keep the sandbox alive for the
				// conversation's next reply instead of tearing it down.
				//
				// Scoped to EnvironmentID == nil like the natural-finish
				// branch below: a chat conversation attached to a static
				// environment must still end this turn in a terminal status
				// (see that branch's own doc comment), so an interrupt for
				// one of these falls through to the full stop below instead.
				h.keepSandboxAlive(trigger, result)
				if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "paused", nil); err != nil {
					h.Log.Warn("agent-runner: failed to record paused status",
						"conversation_id", trigger.ConversationID, "error", err)
				}
				h.publishNonTerminalStatus(ctx, trigger, "agent.conversation.paused")
				h.Log.Info("agent-runner: conversation paused (chat sandbox kept alive)",
					"conversation_id", trigger.ConversationID)
				return nil
			}

			h.tearDownSandbox(ctx, trigger, result)
			stopped, err := h.ConvRepo.StopRunningConversation(ctx, trigger.ConversationID)
			if err != nil {
				h.Log.Warn("agent-runner: failed to record stopped status",
					"conversation_id", trigger.ConversationID, "error", err)
			} else if stopped {
				h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "stopped", "agent.conversation.stopped")
			}
			h.Log.Info("agent-runner: conversation stopped",
				"conversation_id", trigger.ConversationID)
			return nil
		}

		h.tearDownSandbox(ctx, trigger, result)
		errMsg := runErr.Error()
		interruptReason := interruptReasonFor(runErr)
		// A rate-limit or out-of-credits response from the LLM provider
		// reads, in its raw wrapped form, as an unhelpful blob of relayed
		// HTTP status/JSON (see acp.ClassifyProviderError's doc comment) —
		// swap it for a plain-language message so the user sees what
		// actually happened instead of a generic failure. The raw error is
		// still captured below via h.Log.Error for debugging.
		kind, classified := acp.ClassifyProviderError(runErr)
		if classified {
			errMsg = kind.FriendlyMessage()
		}

		// A classified provider error is something the user can fix outside
		// this conversation (top up billing, wait out a rate limit) and
		// then just retry — unlike an unrecognized failure, it shouldn't
		// dead-end the conversation the way "failed" does (canReply goes
		// false once a conversation is terminal). Left "paused" instead, the
		// same non-terminal status a normal successful turn ends on, so the
		// composer stays enabled; the next message cold-starts a fresh
		// sandbox exactly like a brand new conversation would, since this
		// turn's (broken) sandbox was already torn down above and never
		// registered in ChatSandboxes. Scoped to isChat: "paused" and
		// canReply are chat-specific concepts (see the natural-finish
		// branch below) — a task-triggered conversation has no retry path
		// through the UI regardless of status.
		//
		// Also scoped to EnvironmentID == nil, same as the natural-finish
		// branch below: canReplyToConversation already treats every
		// environment-attached conversation as always replyable regardless
		// of status (see its own doc comment), so "paused" buys nothing
		// there and would only break the "ends every turn in a terminal
		// status" invariant those conversations otherwise hold.
		if classified && isChat && trigger.EnvironmentID == nil {
			if err := h.ConvRepo.UpdateStatusInterrupted(ctx, trigger.ConversationID, "paused", &errMsg, interruptReason); err != nil {
				h.Log.Warn("agent-runner: failed to record paused-after-provider-error status",
					"conversation_id", trigger.ConversationID, "error", err)
			}
			h.publishNonTerminalStatus(ctx, trigger, "agent.conversation.paused")
			h.Log.Warn("agent-runner: conversation turn hit a recoverable provider error, left paused for retry",
				"conversation_id", trigger.ConversationID, "kind", kind, "error", runErr)
			return nil
		}

		if err := h.ConvRepo.UpdateStatusInterrupted(ctx, trigger.ConversationID, "failed", &errMsg, interruptReason); err != nil {
			h.Log.Warn("agent-runner: failed to record failure status",
				"conversation_id", trigger.ConversationID, "error", err)
		}
		h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "failed", "agent.conversation.failed")
		// The run itself failing isn't a transient infra condition to
		// retry — the failure is already recorded, so ack (return nil)
		// rather than leave it stuck redelivering forever.
		h.Log.Error("agent-runner: conversation failed",
			"conversation_id", trigger.ConversationID, "interrupt_reason", interruptReason, "error", runErr)
		return nil
	}
	return h.finishConversation(ctx, trigger, cfg, isChat, eventIndex, latestCostUSD, producedOutput, result)
}
