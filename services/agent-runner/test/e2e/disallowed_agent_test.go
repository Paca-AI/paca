package e2e_test

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/config"
	"github.com/Paca-AI/agent-runner/internal/handler"
	"github.com/Paca-AI/agent-runner/internal/messaging"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
)

// TestDisallowedAgentTrigger covers a trigger AGENT_RUNNER_ALLOWED_AGENT_IDS
// rejects. services/api has already marked its conversation "running" by then,
// so Handle must end it and publish the terminal status that lets the agent's
// queue advance, unless the user stopped or paused it first.
func TestDisallowedAgentTrigger(t *testing.T) {
	for _, tc := range []struct {
		status, want string
		published    bool
	}{
		{status: "running", want: "failed", published: true},
		{status: "stopped", want: "stopped"},
		{status: "paused", want: "paused"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			env := newE2EEnv(t)
			ctx := context.Background()
			agentID, convID := seedACPAgentAndConversation(t, env)
			if _, err := env.db.ExecContext(ctx,
				`UPDATE agent_conversations SET status = $1 WHERE id = $2`, tc.status, convID); err != nil {
				t.Fatalf("set conversation status: %v", err)
			}

			h := &handler.Handler{
				Gate:      config.NewGate([]string{uuid.NewString()}),
				AgentRepo: postgres.NewAgentRepository(env.db),
				ConvRepo:  postgres.NewConversationRepository(env.db),
				Publisher: messaging.NewPublisher(env.redisClient),
				Log:       slog.New(slog.NewTextHandler(os.Stderr, nil)),
			}
			// A shutdown landing here must not lose the status either.
			handleCtx, cancel := context.WithCancel(ctx)
			cancel()
			if err := h.Handle(handleCtx, agent.Trigger{
				ConversationID: convID,
				ProjectID:      env.projectID,
				AgentID:        agentID,
				Message:        "please look at this",
				TriggerType:    agent.TriggerChatMessage,
			}); err != nil {
				t.Fatalf("Handle: %v", err)
			}

			var got struct {
				Status          string  `db:"status"`
				ErrorMessage    *string `db:"error_message"`
				InterruptReason *string `db:"interrupt_reason"`
			}
			if err := env.db.GetContext(ctx, &got,
				`SELECT status, error_message, interrupt_reason FROM agent_conversations WHERE id = $1`, convID); err != nil {
				t.Fatalf("query conversation: %v", err)
			}
			if got.Status != tc.want {
				t.Errorf("status = %q, want %q", got.Status, tc.want)
			}
			if recorded := got.ErrorMessage != nil && got.InterruptReason != nil; recorded != tc.published {
				t.Errorf("error_message = %v, interrupt_reason = %v, want both set: %v", got.ErrorMessage, got.InterruptReason, tc.published)
			}

			// The Valkey container is shared by the whole suite.
			entries, err := env.redisClient.XRange(ctx, messaging.StreamAgentConversationStatus, "-", "+").Result()
			if err != nil {
				t.Fatalf("read conversation status stream: %v", err)
			}
			published := false
			for _, entry := range entries {
				if entry.Values["conversation_id"] == convID.String() {
					published = true
					if entry.Values["status"] != tc.want {
						t.Errorf("published status = %v, want %q", entry.Values["status"], tc.want)
					}
				}
			}
			if published != tc.published {
				t.Errorf("terminal status published = %v, want %v", published, tc.published)
			}
		})
	}
}
