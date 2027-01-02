package handler

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// StartConversationHeartbeat touches a running conversation immediately and periodically until stopped.
func (h *Handler) StartConversationHeartbeat(ctx context.Context, conversationID uuid.UUID) func() {
	if h.ConvRepo == nil {
		return func() {}
	}
	if err := h.ConvRepo.TouchRunningConversation(ctx, conversationID); err != nil && h.Log != nil {
		h.Log.Warn("agent-runner: failed to heartbeat running conversation", "conversation_id", conversationID, "error", err)
	}
	hbCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runConversationHeartbeat(hbCtx, conversationHeartbeatInterval, func(touchCtx context.Context) error {
			return h.ConvRepo.TouchRunningConversation(touchCtx, conversationID)
		}, func(err error) {
			if h.Log != nil {
				h.Log.Warn("agent-runner: failed to heartbeat running conversation", "conversation_id", conversationID, "error", err)
			}
		})
	}()
	return func() { cancel(); <-done }
}

func runConversationHeartbeat(ctx context.Context, interval time.Duration, touch func(context.Context) error, onErr func(error)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := touch(ctx); err != nil && ctx.Err() == nil && onErr != nil {
				onErr(err)
			}
		}
	}
}
