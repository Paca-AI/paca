package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/executor"
)

func (h *Handler) finishConversation(ctx context.Context, trigger agent.Trigger, cfg *agent.Config, isChat bool, eventIndex int, latestCostUSD *float64, producedOutput bool, result executor.Result) error {
	// Carried into the UpdateStatus calls below (paused/finished) instead of
	// being persisted as a conversation_events row: it used to render as an
	// ordinary chat bubble, which looked inconsistent with a classified
	// provider error (see acp.ClassifyProviderError) — the exact same "out
	// of tokens/credits" cause renders as a plain message here but as a
	// distinct ConversationErrorBox there, purely because goose swallowed
	// this one internally instead of surfacing it as an ACP error. Routing
	// both through conversation.error_message unifies the presentation.
	var noOutputMsg *string
	if !producedOutput {
		msg := "I wasn't able to generate a reply for this message. This can happen if the LLM provider was rate-limited, out of credits, or had a temporary outage. Please try again in a moment."
		noOutputMsg = &msg
	}

	stopReasonJSON, _ := json.Marshal(map[string]string{"stopReason": result.StopReason})
	if err := h.ConvRepo.InsertEvent(
		ctx, uuid.New(), trigger.ConversationID, "turn_end", "system", eventIndex, stopReasonJSON, time.Now().UTC(),
	); err != nil {
		h.Log.Warn("agent-runner: failed to persist turn_end event",
			"conversation_id", trigger.ConversationID, "error", err)
	}
	if pubErr := h.Publisher.PublishEvent(
		ctx, trigger.ConversationID, trigger.ProjectID,
		"turn_end", "system", eventIndex, stopReasonJSON, "finished",
	); pubErr != nil {
		h.Log.Warn("agent-runner: failed to publish turn_end event",
			"conversation_id", trigger.ConversationID, "error", pubErr)
	}

	// A separate row from turn_end (not folded into its payload) so
	// services/api's conversationCols can sum input_tokens/output_tokens/
	// total_tokens and read the latest cost_usd across every turn via a
	// plain `event_type = 'turn_usage'` filter — mirrors iteration_count's
	// own live-computed-from-events pattern (see migration
	// 000026_drop_conversation_iteration_count.sql) rather than a stored,
	// incrementally-updated column on agent_conversations that could drift
	// out of sync the same way that dropped column did. Never published over
	// PublishRealtime — like turn_end, this has no place in the live chat
	// transcript.
	if result.Usage != nil || latestCostUSD != nil {
		eventIndex++
		usagePayload := map[string]any{}
		if result.Usage != nil {
			usagePayload["input_tokens"] = result.Usage.InputTokens
			usagePayload["output_tokens"] = result.Usage.OutputTokens
			usagePayload["total_tokens"] = result.Usage.TotalTokens
		}
		if latestCostUSD != nil {
			usagePayload["cost_usd"] = *latestCostUSD
		}
		usageJSON, _ := json.Marshal(usagePayload)
		if err := h.ConvRepo.InsertEvent(
			ctx, uuid.New(), trigger.ConversationID, "turn_usage", "system", eventIndex, usageJSON, time.Now().UTC(),
		); err != nil {
			h.Log.Warn("agent-runner: failed to persist turn_usage event",
				"conversation_id", trigger.ConversationID, "error", err)
		}
		if pubErr := h.Publisher.PublishEvent(
			ctx, trigger.ConversationID, trigger.ProjectID,
			"turn_usage", "system", eventIndex, usageJSON, "finished",
		); pubErr != nil {
			h.Log.Warn("agent-runner: failed to publish turn_usage event",
				"conversation_id", trigger.ConversationID, "error", pubErr)
		}
	}

	// Best-effort: copy goose's own current session title onto the
	// conversation, so the Conversations list (apps/web) can show a real
	// name instead of falling back to the agent's name. Never fails the
	// turn — a naming enhancement, not a correctness requirement — and
	// UpdateTitleFromGoose's own WHERE clause already no-ops once the user
	// has renamed the conversation directly, so no check is needed here.
	// GooseNewSessionDefaultTitle is goose's own placeholder for "nothing
	// has named this session yet" (see its doc comment) — skip persisting
	// that, so a still-unnamed conversation keeps using the frontend's
	// existing agent-name fallback instead of literally showing "New Chat".
	sessionInfoCtx, cancelSessionInfo := context.WithTimeout(ctx, sessionInfoTimeout)
	title, infoErr := result.Client.SessionInfo(sessionInfoCtx, result.SessionID)
	cancelSessionInfo()
	if infoErr != nil {
		h.Log.Warn("agent-runner: session/info failed, skipping title update",
			"conversation_id", trigger.ConversationID, "error", infoErr)
	} else if title != "" && title != acp.GooseNewSessionDefaultTitle {
		if err := h.ConvRepo.UpdateTitleFromGoose(ctx, trigger.ConversationID, title); err != nil {
			h.Log.Warn("agent-runner: failed to update conversation title from goose",
				"conversation_id", trigger.ConversationID, "error", err)
		}
	}

	if isChat && trigger.EnvironmentID == nil {
		// A natural finish for an ephemeral chat conversation pauses rather
		// than ends — mirrors _keep_sandbox_alive: is_chat && !errored &&
		// !shutdown is also true for an ordinary successful turn, not just
		// an interrupt-only pause.
		//
		// A chat conversation attached to a static environment skips this
		// and falls through to the finished/tearDownSandbox tail below
		// instead, exactly like an ACP conversation — which never reaches
		// "paused" at all (see SendChatMessage's own doc comment in
		// services/api). keepSandboxAlive's own EnvironmentID guard already
		// makes it a no-op for one of these regardless (there's no
		// in-memory resume handle to keep: every reply just re-attaches
		// fresh against the still-running container via
		// executor.coldStartEnvironment), so "paused" bought nothing here
		// but an extra, redundant non-terminal status hop before the user
		// could reply again.
		h.keepSandboxAlive(trigger, result)
		if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "paused", noOutputMsg); err != nil {
			return fmt.Errorf("mark conversation %s paused: %w", trigger.ConversationID, err)
		}
		h.publishNonTerminalStatus(ctx, trigger, "agent.conversation.paused")
		h.Log.Info("agent-runner: conversation paused (chat sandbox kept alive)",
			"conversation_id", trigger.ConversationID, "stop_reason", result.StopReason)
		return nil
	}

	// provider_cli keeps its ACP client alive across turns instead of
	// tearing it down here, same status outcome either way ("finished") —
	// see ProviderCLIEnvClients' own doc comment on why this is the one
	// agent type that needs it. Every other environment-attached agent type
	// (llm, acp) still tears down and reattaches fresh next turn, exactly as
	// before: their own provider replays history correctly on session/load
	// regardless of connection reuse, so a persistent connection would only
	// add complexity for no behavioral gain.
	if cfg.AgentType == agent.AgentTypeProviderCLI {
		h.keepProviderCLIClientAlive(ctx, trigger, result)
	} else {
		h.tearDownSandbox(ctx, trigger, result)
	}
	if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "finished", noOutputMsg); err != nil {
		return fmt.Errorf("mark conversation %s finished: %w", trigger.ConversationID, err)
	}
	h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "finished", "agent.conversation.finished")

	h.Log.Info("agent-runner: conversation finished",
		"conversation_id", trigger.ConversationID, "stop_reason", result.StopReason)
	return nil
}
