package postgres

import (
	"testing"
	"time"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

// TestConversationInterruptAndRetry_PG covers migration 000105's columns
// end to end against a real schema: the interrupted filter, the stored
// trigger round-trip, the retry link and the active-retry check.
func TestConversationInterruptAndRetry_PG(t *testing.T) {
	db := newIAMPGTestDB(t)
	f := newIAMFx(t, db)
	repo := NewAgentRepository(db)
	ctx := t.Context()

	project := f.project()
	agentID := f.agent(&project, false)
	user := f.user(false)
	member := f.member(project, user, false)

	newConv := func(status string, retryOf *uuid.UUID) *agentdom.AgentConversation {
		t.Helper()
		now := time.Now()
		c := &agentdom.AgentConversation{
			ID:                    uuid.New(),
			AgentID:               agentID,
			ProjectID:             project,
			TriggerType:           "automation_message",
			TriggeredByMemberID:   &member,
			Status:                status,
			RetryOfConversationID: retryOf,
			CreatedAt:             now,
			UpdatedAt:             now,
		}
		if err := repo.CreateConversation(ctx, c); err != nil {
			t.Fatalf("CreateConversation: %v", err)
		}
		return c
	}

	interrupted := newConv("failed", nil)
	plain := newConv("finished", nil)
	pgExec(t, db, `UPDATE agent_conversations SET interrupt_reason = 'runner_shutdown' WHERE id = $1`, interrupted.ID)

	t.Run("interrupt_reason is read back", func(t *testing.T) {
		got, err := repo.FindConversationByID(ctx, interrupted.ID)
		if err != nil {
			t.Fatalf("FindConversationByID: %v", err)
		}
		if got.InterruptReason == nil || *got.InterruptReason != agentdom.InterruptReasonRunnerShutdown {
			t.Fatalf("InterruptReason = %v, want %q", got.InterruptReason, agentdom.InterruptReasonRunnerShutdown)
		}
	})

	t.Run("interrupted filter", func(t *testing.T) {
		convs, _, err := repo.ListConversations(ctx, agentdom.ListConversationsFilter{ProjectID: &project, Interrupted: true}, 20)
		if err != nil {
			t.Fatalf("ListConversations: %v", err)
		}
		if len(convs) != 1 || convs[0].ID != interrupted.ID {
			t.Fatalf("interrupted list = %v, want only %s", convs, interrupted.ID)
		}
		all, _, err := repo.ListConversations(ctx, agentdom.ListConversationsFilter{ProjectID: &project}, 20)
		if err != nil {
			t.Fatalf("ListConversations: %v", err)
		}
		if len(all) != 2 {
			t.Fatalf("unfiltered list has %d conversations, want 2 (%s and %s)", len(all), interrupted.ID, plain.ID)
		}
	})

	t.Run("unknown interrupt reason is rejected", func(t *testing.T) {
		_, err := db.ExecContext(ctx, `UPDATE agent_conversations SET interrupt_reason = 'nope' WHERE id = $1`, plain.ID)
		if err == nil {
			t.Fatal("the CHECK constraint accepted an unknown interrupt_reason")
		}
	})

	t.Run("trigger round-trip", func(t *testing.T) {
		if _, _, ok, err := repo.FindConversationTrigger(ctx, plain.ID); err != nil || ok {
			t.Fatalf("FindConversationTrigger before save = ok %v, err %v; want not ok", ok, err)
		}
		payload := map[string]string{"task_id": "t", "message": "set it to Done when you finish"}
		if err := repo.SaveConversationTrigger(ctx, plain.ID, "agent.task_assigned", payload); err != nil {
			t.Fatalf("SaveConversationTrigger: %v", err)
		}
		topic, got, ok, err := repo.FindConversationTrigger(ctx, plain.ID)
		if err != nil || !ok {
			t.Fatalf("FindConversationTrigger = ok %v, err %v", ok, err)
		}
		if topic != "agent.task_assigned" || got["message"] != payload["message"] || got["task_id"] != "t" {
			t.Fatalf("FindConversationTrigger = %q %v, want %q %v", topic, got, "agent.task_assigned", payload)
		}
		if _, _, _, err := repo.FindConversationTrigger(ctx, uuid.New()); err != agentdom.ErrConversationNotFound {
			t.Fatalf("FindConversationTrigger(unknown) err = %v, want ErrConversationNotFound", err)
		}
	})

	t.Run("retry link and active retry", func(t *testing.T) {
		if active, err := repo.HasActiveRetry(ctx, interrupted.ID); err != nil || active {
			t.Fatalf("HasActiveRetry with no retry = %v, %v; want false", active, err)
		}
		retry := newConv("queued", &interrupted.ID)
		got, err := repo.FindConversationByID(ctx, retry.ID)
		if err != nil {
			t.Fatalf("FindConversationByID: %v", err)
		}
		if got.RetryOfConversationID == nil || *got.RetryOfConversationID != interrupted.ID {
			t.Fatalf("RetryOfConversationID = %v, want %s", got.RetryOfConversationID, interrupted.ID)
		}
		if active, err := repo.HasActiveRetry(ctx, interrupted.ID); err != nil || !active {
			t.Fatalf("HasActiveRetry with a queued retry = %v, %v; want true", active, err)
		}
		pgExec(t, db, `UPDATE agent_conversations SET status = 'failed' WHERE id = $1`, retry.ID)
		if active, err := repo.HasActiveRetry(ctx, interrupted.ID); err != nil || active {
			t.Fatalf("HasActiveRetry with a failed retry = %v, %v; want false", active, err)
		}
	})

	t.Run("claiming a conversation clears its interrupt reason", func(t *testing.T) {
		claimed, err := repo.ClaimConversationStatus(ctx, interrupted.ID, "failed", "queued")
		if err != nil || !claimed {
			t.Fatalf("ClaimConversationStatus = %v, %v", claimed, err)
		}
		got, err := repo.FindConversationByID(ctx, interrupted.ID)
		if err != nil {
			t.Fatalf("FindConversationByID: %v", err)
		}
		if got.InterruptReason != nil {
			t.Fatalf("InterruptReason after claim = %q, want nil", *got.InterruptReason)
		}
	})

	t.Run("run timeout fails a running conversation once", func(t *testing.T) {
		running := newConv("running", nil)
		failed, wasRunning, err := repo.FailTimedOutConversation(ctx, running.ID, "The run timed out.", agentdom.InterruptReasonTimeout)
		if err != nil || !failed || !wasRunning {
			t.Fatalf("FailTimedOutConversation = failed %v wasRunning %v err %v; want true, true, nil", failed, wasRunning, err)
		}
		got, err := repo.FindConversationByID(ctx, running.ID)
		if err != nil {
			t.Fatalf("FindConversationByID: %v", err)
		}
		if got.Status != "failed" || got.ErrorMessage == nil || *got.ErrorMessage != "The run timed out." ||
			got.InterruptReason == nil || *got.InterruptReason != agentdom.InterruptReasonTimeout {
			t.Fatalf("failed conversation = status %q error %v reason %v", got.Status, got.ErrorMessage, got.InterruptReason)
		}
		again, againRunning, err := repo.FailTimedOutConversation(ctx, running.ID, "The run timed out.", agentdom.InterruptReasonTimeout)
		if err != nil || again || againRunning {
			t.Fatalf("second FailTimedOutConversation = %v, %v, %v; want false, false, nil", again, againRunning, err)
		}
	})

	t.Run("run timeout fails queued conversation and removes pending trigger", func(t *testing.T) {
		queued := newConv("queued", nil)
		if err := repo.CreatePendingTrigger(ctx, &agentdom.PendingTrigger{
			ID:             uuid.New(),
			AgentID:        agentID,
			ConversationID: queued.ID,
			Topic:          "agent.automation_message",
			Payload:        map[string]string{"conversation_id": queued.ID.String()},
			CreatedAt:      time.Now(),
		}); err != nil {
			t.Fatalf("CreatePendingTrigger: %v", err)
		}
		failed, wasRunning, err := repo.FailTimedOutConversation(ctx, queued.ID, "The run timed out.", agentdom.InterruptReasonTimeout)
		if err != nil || !failed || wasRunning {
			t.Fatalf("FailTimedOutConversation = failed %v wasRunning %v err %v; want true, false, nil", failed, wasRunning, err)
		}
		pending, err := repo.DequeueOldestPendingTrigger(ctx, agentID)
		if err != nil || pending != nil {
			t.Fatalf("pending trigger after timeout = %+v, err %v; want nil", pending, err)
		}
	})
}
