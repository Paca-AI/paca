package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/chatsandbox"
)

func (h *Handler) runConversation(ctx context.Context, trigger agent.Trigger, cfg *agent.Config, runCtx context.Context, resume *chatsandbox.State, isChat bool) error {
	// Seeded from existing history, not always 0 — event_index is unique for
	// a conversation's entire lifetime, not just this turn. Only matters
	// once a conversation can span multiple turns (chat continuity), but
	// getting it right now avoids a silent duplicate-index bug the day that
	// lands. Mirrors executor.py's _AtomicCounter, seeded from
	// get_next_event_index.
	eventIndex, err := h.ConvRepo.NextEventIndex(ctx, trigger.ConversationID)
	if err != nil {
		return fmt.Errorf("get next event index for conversation %s: %w", trigger.ConversationID, err)
	}

	// Only the first turn: later turns already have it in their session.
	if eventIndex == 0 {
		h.addPreviousAttempt(ctx, &trigger)
	}

	// persistAndPublish writes one durable conversation_events row and
	// broadcasts it in full over realtime — the common path for the user's
	// own message, each paragraph of the agent's reply, tool calls, and
	// tool call updates. id/createdAt are generated once here (not left to
	// InsertEvent's own defaults) specifically so the exact same identity
	// goes out over realtime too — see InsertEvent's doc comment on why
	// that matters: without it, the frontend has no way to construct the
	// same AgentConversationEvent client-side that a later GET
	// .../events call would return, and has to re-fetch instead of
	// appending the live event directly.
	persistAndPublish := func(eventType, eventSource string, payload []byte) {
		id := uuid.New()
		createdAt := time.Now().UTC()
		// The durable record read back by services/api's
		// ListConversationEvents (agent_repository.go) — the frontend's
		// conversation history on page load/reload. Mirrors executor.py's
		// persist_conversation_event, which writes here directly rather
		// than via any stream (nothing consumes paca:agent:events for this
		// purpose — see PublishEvent's own doc comment). Without this call,
		// a conversation run by this service has no history to show once
		// nobody is watching it live.
		if err := h.ConvRepo.InsertEvent(
			ctx, id, trigger.ConversationID, eventType, eventSource, eventIndex, payload, createdAt,
		); err != nil {
			h.Log.Warn("agent-runner: failed to persist event",
				"conversation_id", trigger.ConversationID, "error", err)
		}
		if pubErr := h.Publisher.PublishEvent(
			ctx, trigger.ConversationID, trigger.ProjectID,
			eventType, eventSource, eventIndex, payload, "running",
		); pubErr != nil {
			h.Log.Warn("agent-runner: failed to publish event",
				"conversation_id", trigger.ConversationID, "error", pubErr)
		}
		// The actual live-UI-update path — see PublishEvent's doc comment
		// on why that call alone doesn't reach the frontend. Carries the
		// full row (id/event_type/event_source/payload/created_at), not
		// just event_index, so the frontend can append it directly to its
		// local event list instead of treating this as a mere "something
		// changed, go re-fetch" signal — that used to mean one HTTP GET per
		// realtime message, which added up fast across a whole streamed
		// reply. See apps/web/src/hooks/use-project-realtime.ts.
		if pubErr := h.Publisher.PublishRealtime(
			ctx, trigger.ProjectID, trigger.ConversationID,
			"agent."+strings.ToLower(eventType),
			map[string]any{
				"id":           id.String(),
				"event_index":  eventIndex,
				"event_type":   eventType,
				"event_source": eventSource,
				"payload":      json.RawMessage(payload),
				"created_at":   createdAt.Format(time.RFC3339Nano),
			},
			trigger.ActorAccountID,
		); pubErr != nil {
			h.Log.Warn("agent-runner: failed to publish realtime event",
				"conversation_id", trigger.ConversationID, "error", pubErr)
		}
		eventIndex++
	}

	// Records the user's own message as a conversation event before the
	// agent's reply starts. services/ai-agent's OpenHands SDK did this
	// automatically — every conversation.send_message call generated its
	// own MessageEvent; ACP has no equivalent (session/prompt is one-way,
	// so Goose never echoes back what it was asked), so this service has
	// to record it explicitly or a chat conversation's history never shows
	// what the user actually said. Every trigger type with real message
	// text gets one, not just chat_message — the empty-message default a
	// bare task-assignment trigger falls back to (see
	// prompt.buildInitialMessage's taskAssignedDefault) is deliberately
	// NOT recorded here, since no human actually said anything in that
	// case.
	if msg := strings.TrimSpace(trigger.Message); msg != "" {
		fields := map[string]any{"content": map[string]any{"type": "text", "text": msg}}
		if len(trigger.ContextItems) > 0 {
			fields["context_items"] = trigger.ContextItems
		}
		userPayload, _ := json.Marshal(fields)
		persistAndPublish("user_message", "user", userPayload)
	}

	// Buffers an in-progress reply's text across the many small ACP
	// notifications Goose streams it as, and only persists/broadcasts it a
	// paragraph at a time — see flushChunkBuf and onEvent below for where
	// a paragraph boundary is decided. Persisting (and, worse, broadcasting
	// over realtime) every individual chunk produced dozens of rows and
	// realtime messages for what a user experiences as one continuous
	// reply; this collapses them back down without losing anything, since
	// eventsToThreadMessages already concatenates consecutive
	// agent_message_chunk parts into one block regardless of how many rows
	// they came from.
	var chunkBuf strings.Builder
	flushChunkBuf := func() {
		if chunkBuf.Len() == 0 {
			return
		}
		text := chunkBuf.String()
		chunkBuf.Reset()
		payload, _ := json.Marshal(map[string]any{
			"content": map[string]any{"type": "text", "text": text},
		})
		persistAndPublish("agent_message_chunk", "agent", payload)
	}
	// Set on every event the turn produces (a reply chunk or a tool call) —
	// used below to detect a turn that ends with no runErr and stopReason
	// "end_turn" but zero visible content. That combination is reachable:
	// goose can exhaust its own internal retries against a failing LLM
	// provider (observed live: an OpenRouter account out of credits) and
	// still answer session/prompt as an ordinary successful, empty turn
	// with no ACP-level error to catch — see acp.ClassifyProviderError's
	// doc comment for the error-carrying case this doesn't cover. Without
	// this check, such a turn leaves the conversation looking like the
	// agent simply never replied, with no error surfaced anywhere in the UI.
	producedOutput := false
	// Captured from the last UpdateUsage notification seen during the turn
	// (there's normally at most one, near the turn's end) — see acp.
	// UpdateUsage's doc comment on why this is already the session's
	// cumulative cost, not a per-turn delta that needs summing the way
	// result.Usage's token counts do below.
	var latestCostUSD *float64
	onEvent := func(e acp.Event) {
		if e.Kind == acp.UpdateUsage {
			// Not routed through persistAndPublish: a usage snapshot has no
			// place in the chat transcript, and isn't itself the "turn
			// produced output" signal producedOutput exists to track (see
			// its own doc comment above) — recorded, but this must return
			// before that flag is set.
			var u acp.UsageUpdate
			if err := json.Unmarshal(e.Raw, &u); err != nil {
				h.Log.Warn("agent-runner: failed to decode usage_update",
					"conversation_id", trigger.ConversationID, "error", err)
				return
			}
			if u.Cost != nil {
				cost := u.Cost.Amount
				latestCostUSD = &cost
			}
			return
		}
		if e.Kind == acp.UpdateHookRun {
			flushChunkBuf()
			persistAndPublish("hook_run", "system", e.Raw)
			return
		}
		producedOutput = true
		if e.Kind == acp.UpdateAgentMessageChunk {
			var chunk acp.AgentMessageChunk
			if err := json.Unmarshal(e.Raw, &chunk); err != nil {
				h.Log.Warn("agent-runner: failed to decode agent_message_chunk",
					"conversation_id", trigger.ConversationID, "error", err)
				return
			}
			chunkBuf.WriteString(chunk.Content.Text)
			if replyDue(chunkBuf.Len(), chunk.Content.Text) {
				flushChunkBuf()
			}
			return
		}
		// A tool call (or any other event type) interrupts whatever
		// paragraph of reply text was accumulating — flush it first so
		// event_index ordering in the persisted history matches the order
		// things actually happened in.
		flushChunkBuf()
		persistAndPublish(string(e.Kind), "agent", e.Raw)
	}

	// Marks the point the frontend should stop showing "setting up your
	// environment" and switch to "thinking" — see executor.Run's onReady
	// doc comment. Persisted (not just published) like any other event so
	// it survives a page reload and stays visible even once older turns'
	// events page out of the frontend's loaded window.
	onReady := func() {
		persistAndPublish("environment_ready", "system", []byte("{}"))
	}

	// Whatever's still buffered when the turn ends — successfully,
	// interrupted, or failed — is a genuine partial reply, not scratch
	// state to discard; flush it unconditionally before any of the
	// branches below run, so it's never silently lost.
	flushChunkBuf()

	result, runErr := h.Executor.Run(runCtx, *cfg, trigger, resume, onEvent, onReady)
	flushChunkBuf()
	return h.handleConversationResult(ctx, trigger, cfg, isChat, eventIndex, latestCostUSD, producedOutput, flushChunkBuf, result, runErr)
}
