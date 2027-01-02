package handler

import (
	"context"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/agent"
)

// publishTerminalStatus mirrors run_conversation's post-turn publishing for
// a terminal (finished/failed/stopped) status: PublishRealtime so any
// connected client updates immediately, plus PublishConversationStatus so
// services/api's automation engine can durably resume a graph walk paused
// waiting on this conversation — see StreamAgentConversationStatus's doc
// comment for why that needs its own durable stream rather than reusing
// the pub/sub realtime path. Best-effort: a failure here is logged, not
// returned — the conversation's own DB status is already the source of
// truth and was written by the caller before this runs.
func (h *Handler) publishTerminalStatus(ctx context.Context, projectID, conversationID uuid.UUID, actorAccountID *uuid.UUID, status, realtimeEventType string) {
	if err := h.Publisher.PublishRealtime(
		ctx, projectID, conversationID, realtimeEventType, nil, actorAccountID,
	); err != nil {
		h.Log.Warn("agent-runner: failed to publish realtime status",
			"conversation_id", conversationID, "status", status, "error", err)
	}
	if err := h.Publisher.PublishConversationStatus(ctx, conversationID, status); err != nil {
		h.Log.Warn("agent-runner: failed to publish conversation status",
			"conversation_id", conversationID, "status", status, "error", err)
	}
}

// publishNonTerminalStatus is publishTerminalStatus's "paused" counterpart:
// PublishRealtime only, never PublishConversationStatus — "paused" isn't a
// terminal status (see agentdom.ConversationStatus.IsTerminal in
// services/api and PublishConversationStatus's own doc comment), so nothing
// should durably resume an automation graph walk on it the way a real
// terminal status does.
func (h *Handler) publishNonTerminalStatus(ctx context.Context, trigger agent.Trigger, realtimeEventType string) {
	if err := h.Publisher.PublishRealtime(
		ctx, trigger.ProjectID, trigger.ConversationID, realtimeEventType, nil, trigger.ActorAccountID,
	); err != nil {
		h.Log.Warn("agent-runner: failed to publish realtime status",
			"conversation_id", trigger.ConversationID, "event_type", realtimeEventType, "error", err)
	}
}
