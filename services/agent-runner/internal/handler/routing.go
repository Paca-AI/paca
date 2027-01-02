package handler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/executor"
)

// addPreviousAttempt tells a retry what the run it re-runs already did. Best
// effort: without the history the retry runs like any first attempt.
func (h *Handler) addPreviousAttempt(ctx context.Context, trigger *agent.Trigger) {
	prev, err := h.ConvRepo.GetPreviousAttempt(ctx, trigger.ConversationID)
	if err != nil {
		h.Log.Warn("agent-runner: failed to read the previous attempt, retrying without it",
			"conversation_id", trigger.ConversationID, "error", err)
		return
	}
	if prev != nil {
		trigger.PreviousAttempt = executor.FormatPreviousAttempt(*prev)
	}
}

// dispatchACP hands trigger off to its acp-type agent's connected local
// bridge — mirrors worker.py's _process_trigger branching to
// dispatch_acp_trigger. Returns nil (not found) the same way the caller's
// prior ErrNotLLMAgent no-op did if trigger.AgentID turns out not to name
// an acp-type agent either (a routing bug upstream, not something to
// surface as a retryable failure).
func (h *Handler) dispatchACP(ctx context.Context, trigger agent.Trigger) error {
	cfg, err := h.AgentRepo.FindACPByID(ctx, trigger.AgentID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("resolve acp agent %s: %w", trigger.AgentID, err)
	}
	return h.ACPDispatcher.DispatchTrigger(ctx, trigger, cfg)
}

// disallowedAgentMessage is the error_message of a conversation whose trigger
// Gate rejected. The UI shows this column verbatim.
const disallowedAgentMessage = "This agent is not in agent-runner's AGENT_RUNNER_ALLOWED_AGENT_IDS, so the turn " +
	"was not run. Allow the agent there, restart agent-runner, then retry."

// failDisallowed fails the conversation of a trigger Gate rejected, then acks
// it by returning nil. services/api marks the conversation "running" before it
// publishes the trigger, so dropping the trigger without a terminal status
// would hold the agent's parallelism slot forever. FailIfNotTerminal leaves a
// conversation the user stopped or paused in the meantime alone. Detached from
// ctx for the same reason as recordShutdownInterruption: a shutdown between the
// status write and its publication would leave the agent's queue stuck.
func (h *Handler) failDisallowed(ctx context.Context, trigger agent.Trigger) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownStatusTimeout)
	defer cancel()
	failed, err := h.ConvRepo.FailIfNotTerminal(ctx, trigger.ConversationID, disallowedAgentMessage, agent.InterruptError)
	if err != nil {
		return err
	}
	if !failed {
		return nil
	}
	h.Log.Warn("agent-runner: agent is not allowed on this runner; failing conversation",
		"conversation_id", trigger.ConversationID, "agent_id", trigger.AgentID)
	projectID, ownerAccountID, err := h.ConvRepo.GetConversationRealtimeContext(ctx, trigger.ConversationID)
	if err != nil {
		h.Log.Warn("agent-runner: failed to resolve realtime context for a disallowed agent's conversation",
			"conversation_id", trigger.ConversationID, "error", err)
	} else if err := h.Publisher.PublishRealtime(ctx, projectID, trigger.ConversationID, "agent.conversation.failed", nil, ownerAccountID); err != nil {
		h.Log.Warn("agent-runner: failed to publish realtime status",
			"conversation_id", trigger.ConversationID, "status", "failed", "error", err)
	}
	if err := h.Publisher.PublishConversationStatus(ctx, trigger.ConversationID, "failed"); err != nil {
		h.Log.Warn("agent-runner: failed to publish conversation status",
			"conversation_id", trigger.ConversationID, "status", "failed", "error", err)
	}
	return nil
}

// dispatchACPControl forwards a stop_turn/pause_turn control message to
// conversationID's owning agent's bridge, if that agent turns out to be
// acp-type — mirrors worker.py's _handle_control checking
// get_conversation_agent_type before falling through to
// acp_bridge.dispatch. Returns false (nothing dispatched) for an llm-type
// or unresolvable conversation, letting HandleControl's caller continue to
// its own next fallback.
func (h *Handler) dispatchACPControl(ctx context.Context, conversationID uuid.UUID, messageType string) bool {
	return h.dispatchToACPBridge(ctx, conversationID, map[string]any{"type": messageType})
}

// dispatchToACPBridge sends message, completed with the conversation's id, to
// the bridge of the conversation's agent. It reports whether that is an acp
// agent with a connected bridge.
func (h *Handler) dispatchToACPBridge(ctx context.Context, conversationID uuid.UUID, message map[string]any) bool {
	agentID, agentType, err := h.ConvRepo.GetConversationAgentType(ctx, conversationID)
	if err != nil {
		return false
	}
	if agentType != "acp" {
		return false
	}
	message["conversation_id"] = conversationID.String()
	dispatched, err := h.ACPRegistry.Dispatch(ctx, agentID, message)
	if err != nil {
		h.Log.Warn("agent-runner: failed to dispatch control message to acp bridge",
			"conversation_id", conversationID, "agent_id", agentID, "type", message["type"], "error", err)
		return false
	}
	return dispatched
}
