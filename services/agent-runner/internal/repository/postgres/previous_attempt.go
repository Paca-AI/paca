package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/agent"
)

// How much of the predecessor's history is read. The prompt section caps the
// narrative's size itself; these only bound the queries.
const (
	previousChunkRows = 200
	previousToolCalls = 20
)

// GetPreviousAttempt returns what is stored about the run conversationID
// retries, or nil when it is not a retry.
func (r *ConversationRepository) GetPreviousAttempt(ctx context.Context, conversationID uuid.UUID) (*agent.PreviousAttempt, error) {
	var prev struct {
		ID              uuid.UUID `db:"id"`
		InterruptReason string    `db:"interrupt_reason"`
	}
	err := r.db.GetContext(ctx, &prev, `
		SELECT p.id, COALESCE(p.interrupt_reason, '') AS interrupt_reason
		FROM agent_conversations c
		JOIN agent_conversations p ON p.id = c.retry_of_conversation_id
		WHERE c.id = $1
	`, conversationID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: get previous attempt of conversation %s: %w", conversationID, err)
	}
	out := &agent.PreviousAttempt{InterruptReason: prev.InterruptReason}

	// UNION (not UNION ALL) so a cycle in the links cannot recurse forever.
	if err := r.db.SelectContext(ctx, &out.ChangeRequests, `
		WITH RECURSIVE chain (id, retry_of) AS (
			SELECT id, retry_of_conversation_id FROM agent_conversations WHERE id = $1
			UNION
			SELECT c.id, c.retry_of_conversation_id
			FROM agent_conversations c
			JOIN chain ON c.id = chain.retry_of
		)
		SELECT g.full_path, cr.number, cr.state, cr.head_ref
		FROM git_change_requests cr
		JOIN git_repositories g ON g.id = cr.repository_id
		WHERE cr.opened_conversation_id IN (SELECT id FROM chain)
		ORDER BY cr.created_at, cr.number
	`, prev.ID); err != nil {
		return nil, fmt.Errorf("postgres: list change requests before conversation %s: %w", conversationID, err)
	}

	var chunks []struct {
		Index int    `db:"event_index"`
		Text  string `db:"text"`
	}
	if err := r.db.SelectContext(ctx, &chunks, `
		SELECT event_index, COALESCE(payload->'content'->>'text', '') AS text
		FROM agent_conversation_events
		WHERE conversation_id = $1 AND event_type = 'agent_message_chunk'
		ORDER BY event_index DESC
		LIMIT $2
	`, prev.ID, previousChunkRows); err != nil {
		return nil, fmt.Errorf("postgres: list reply text of conversation %s: %w", prev.ID, err)
	}
	var narrative strings.Builder
	for i := len(chunks) - 1; i >= 0; i-- {
		// Consecutive rows are one reply split at paragraph breaks; a gap in
		// event_index means something else happened in between.
		if i < len(chunks)-1 && chunks[i].Index != chunks[i+1].Index+1 {
			text := strings.TrimRight(narrative.String(), "\n")
			narrative.Reset()
			narrative.WriteString(text + "\n\n")
		}
		narrative.WriteString(chunks[i].Text)
	}
	out.Narrative = strings.TrimSpace(narrative.String())

	// A title carries the call's arguments after " · " (goose's default
	// title), so prefer goose's own tool name and cut the title otherwise.
	if err := r.db.SelectContext(ctx, &out.ToolNames, `
		SELECT COALESCE(
			payload->'_meta'->'goose'->'toolCall'->>'toolName',
			split_part(payload->>'title', ' · ', 1),
			'')
		FROM agent_conversation_events
		WHERE conversation_id = $1 AND event_type = 'tool_call'
		ORDER BY event_index DESC
		LIMIT $2
	`, prev.ID, previousToolCalls); err != nil {
		return nil, fmt.Errorf("postgres: list tool calls of conversation %s: %w", prev.ID, err)
	}
	slices.Reverse(out.ToolNames)
	out.ToolNames = slices.DeleteFunc(out.ToolNames, func(name string) bool { return name == "" })

	return out, nil
}
