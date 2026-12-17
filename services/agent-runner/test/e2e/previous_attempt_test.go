package e2e_test

import (
	"context"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
)

// Attempt 1 opens a pull request, attempt 2 times out, the pull request is
// merged before attempt 3 starts. Attempt 3 must see the merged state, with
// only attempt 2's notes and tool calls.
func TestPreviousAttempt_ThreeAttemptChain(t *testing.T) {
	env := newE2EEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	repo := postgres.NewConversationRepository(env.db)

	agentID := uuid.New()
	seedAgentAccount(t, env.db, agentID, "E2E Retry Agent")
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := env.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	exec(`INSERT INTO agents (id, project_id, handle, llm_provider, llm_model, llm_api_key_secret, system_prompt,
	        max_iterations, timeout_minutes, git_committer_name, git_committer_email, agent_type)
	      VALUES ($1, $2, 'e2e-retry', 'openai', 'fake', 'k', 'p', 5, 10, 'a', 'a@example.com', 'llm')`,
		agentID, env.projectID)

	conversation := func(retryOf *uuid.UUID, reason string) uuid.UUID {
		id := uuid.New()
		exec(`INSERT INTO agent_conversations
		        (id, agent_id, project_id, trigger_type, status, interrupt_reason, retry_of_conversation_id)
		      VALUES ($1, $2, $3, 'task_assigned', 'failed', NULLIF($4, ''), $5)`,
			id, agentID, env.projectID, reason, retryOf)
		return id
	}
	first := conversation(nil, "error")
	second := conversation(&first, "timeout")
	third := conversation(&second, "")

	indexes := map[uuid.UUID]int{}
	event := func(conv uuid.UUID, eventType, payload string) {
		exec(`INSERT INTO agent_conversation_events (conversation_id, event_index, event_type, event_source, payload)
		      VALUES ($1, $2, $3, 'agent', $4::jsonb)`, conv, indexes[conv], eventType, payload)
		indexes[conv]++
	}
	chunk := func(conv uuid.UUID, text string) {
		event(conv, "agent_message_chunk", `{"content":{"type":"text","text":`+strconv.Quote(text)+`}}`)
	}
	tool := func(conv uuid.UUID, payload string) { event(conv, "tool_call", payload) }

	chunk(first, "first attempt notes")
	tool(first, `{"title":"first tool"}`)
	// One reply streamed as two rows, then a tool call, then more text.
	chunk(second, "The PR is open. ")
	chunk(second, "Waiting on review.\n\n")
	tool(second, `{"title":"shell · git push --token s3cret","_meta":{"goose":{"toolCall":{"toolName":"developer__shell"}}}}`)
	chunk(second, "Running tests.")
	tool(second, `{"title":"read file · /etc/passwd"}`)

	repoID := uuid.New()
	exec(`INSERT INTO git_repositories (id, project_id, provider_id, host, full_path)
	      VALUES ($1, $2, 'github', 'github.com', 'acme/app')`, repoID, env.projectID)
	exec(`INSERT INTO git_change_requests (repository_id, number, state, head_ref, opened_conversation_id)
	      VALUES ($1, '12', 'open', 'feat/x', $2)`, repoID, first)
	// The merge webhook arrives after attempt 2 stopped.
	exec(`UPDATE git_change_requests SET state = 'merged' WHERE repository_id = $1`, repoID)

	got, err := repo.GetPreviousAttempt(ctx, third)
	if err != nil {
		t.Fatalf("GetPreviousAttempt: %v", err)
	}
	if got == nil {
		t.Fatal("GetPreviousAttempt = nil, want the second attempt")
	}
	if got.InterruptReason != "timeout" {
		t.Errorf("InterruptReason = %q, want timeout", got.InterruptReason)
	}
	wantCRs := []agent.PreviousChangeRequest{{Repository: "acme/app", Number: "12", State: "merged", HeadRef: "feat/x"}}
	if !reflect.DeepEqual(got.ChangeRequests, wantCRs) {
		t.Errorf("ChangeRequests = %+v, want %+v", got.ChangeRequests, wantCRs)
	}
	if want := "The PR is open. Waiting on review.\n\nRunning tests."; got.Narrative != want {
		t.Errorf("Narrative = %q, want %q", got.Narrative, want)
	}
	if want := []string{"developer__shell", "read file"}; !reflect.DeepEqual(got.ToolNames, want) {
		t.Errorf("ToolNames = %q, want %q", got.ToolNames, want)
	}

	// Not a retry: nothing to add.
	none, err := repo.GetPreviousAttempt(ctx, first)
	if err != nil || none != nil {
		t.Errorf("GetPreviousAttempt(first) = %+v, %v; want nil, nil", none, err)
	}
}
