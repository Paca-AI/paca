package postgres

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

// Simultaneous retry requests all pass the service's HasActiveRetry check
// before any of them inserts, so the insert itself must let only one through.
func TestCreateConversation_ConcurrentRetries_PG(t *testing.T) {
	db := newIAMPGTestDB(t)
	f := newIAMFx(t, db)
	repo := NewAgentRepository(db)
	ctx := t.Context()

	project := f.project()
	agentID := f.agent(&project, false)

	newConv := func(status string, retryOf *uuid.UUID) *agentdom.AgentConversation {
		now := time.Now()
		return &agentdom.AgentConversation{
			ID:                    uuid.New(),
			AgentID:               agentID,
			ProjectID:             project,
			TriggerType:           "automation_message",
			Status:                status,
			RetryOfConversationID: retryOf,
			CreatedAt:             now,
			UpdatedAt:             now,
		}
	}

	for round := range 10 {
		orig := newConv("failed", nil)
		if err := repo.CreateConversation(ctx, orig); err != nil {
			t.Fatalf("CreateConversation: %v", err)
		}

		errs := make([]error, 8)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs[i] = repo.CreateConversation(ctx, newConv("queued", &orig.ID))
			}()
		}
		close(start)
		wg.Wait()

		created := 0
		for _, err := range errs {
			switch {
			case err == nil:
				created++
			case !errors.Is(err, agentdom.ErrConversationRetryInProgress):
				t.Fatalf("round %d: unexpected error: %v", round, err)
			}
		}
		if created != 1 {
			t.Fatalf("round %d: %d retries created, want 1", round, created)
		}

		// Once that retry has ended, the run can be retried again.
		pgExec(t, db, `UPDATE agent_conversations SET status = 'failed' WHERE retry_of_conversation_id = $1`, orig.ID)
		if err := repo.CreateConversation(ctx, newConv("queued", &orig.ID)); err != nil {
			t.Fatalf("round %d: retry after the previous one failed: %v", round, err)
		}
	}
}
