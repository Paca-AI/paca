package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/messaging"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

// untouched before startup reconciliation may treat it as orphaned. A
// dispatch marks the row "running" a moment before its sandbox exists
// (handler.Handle's UpdateStatus runs before Executor.Run creates the
// container/Job), so a sibling replica mid-dispatch during a rolling update
// must not be mistaken for a leftover. Seconds in practice, and far below
// the shortest agents.timeout_minutes (30) a real turn can run for.
const reconcileConversationGrace = 5 * time.Minute

// conversationReconcileInterval is how often the background conversation
// reaper rechecks environment-backed and acp running rows that were still
// inside the grace window at startup (or whose process died later). Matches
// the handler heartbeat interval so a stale row is noticed promptly after
// its heartbeat stops.
const conversationReconcileInterval = 1 * time.Minute

// orphanedConversationMessage is what a reconciled row's error_message says.
// Named rather than inlined so the "why" stays legible in the UI, which shows
// this column verbatim.
const orphanedConversationMessage = "agent-runner restarted while this turn was running and no sandbox survived it; the turn was lost"

// orphanedACPConversationMessage is orphanedConversationMessage for an acp
// turn, which runs in the user's own bridge daemon rather than in a sandbox.
const orphanedACPConversationMessage = "agent-runner lost track of this ACP turn, most likely because it restarted, and " +
	"the local bridge never reported a result. Check that `paca agent bridge` is still running, then retry."

// reconcileRunningConversationsOnStartup is reconcileEnvironmentsOnStartup's
// counterpart for conversations, and closes the one gap that used to freeze
// an agent's whole queue: a conversation's row is written "running" by the
// process executing its turn, so a process that dies mid-turn (a node roll,
// an eviction, an OOM kill, a deploy) leaves the row saying "running" with
// nothing running. Nothing else could ever notice: services/api's
// checkParallelismCapacity counts exactly those rows, so three of them at
// agents.parallelism_limit=3 parked every later trigger in
// agent_pending_triggers, and that queue only advances on a *terminal* status
// event — which an orphaned row never publishes. The agent then looks
// permanently "queued" while a healthy runner sits idle.
//
// Only conversations this fleet has no live sandbox for are failed, decided
// in shouldReapRunningConversation; the fail itself is
// ConversationRepository.FailIfNotTerminal (already race-safe against a
// concurrent legitimate terminal status) followed by the same status
// publication handler.publishTerminalStatus does for a real failure, which is
// what lets services/api advance the paused parallelism queue.
//
// Backgrounded like its environment counterpart, and for the same reason: a
// slow DB/backend call here must never keep the HTTP server or the trigger
// consumer from starting.
func reconcileRunningConversationsOnStartup(
	ctx context.Context,
	convRepo *postgres.ConversationRepository,
	backend sandbox.Backend,
	publisher *messaging.Publisher,
	log *slog.Logger,
) {
	convs, err := convRepo.ListRunningConversations(ctx)
	if err != nil {
		log.Warn("agent-runner: failed to list running conversations for startup reconciliation", "error", err)
		return
	}
	if len(convs) == 0 {
		return
	}
	live, err := backend.LiveConversationIDs(ctx)
	if err != nil {
		// Nothing can be reaped on a view that failed: failing a row whose
		// sandbox merely could not be listed would kill a live turn owned by
		// a sibling replica during a rolling update. Leaving every row alone
		// is the safe half of this trade — the next restart retries.
		log.Warn("agent-runner: failed to list live sandboxes, skipping running-conversation reconciliation", "error", err)
		return
	}

	now := time.Now()
	staleBefore := now.Add(-reconcileConversationGrace)
	reaped := 0
	for _, conv := range convs {
		if !shouldReapRunningConversation(conv, live, now) {
			continue
		}
		if failOrphanedRunningConversation(ctx, convRepo, publisher, log, conv, staleBefore, orphanedConversationMessage) {
			reaped++
		}
	}
	if reaped > 0 {
		log.Info("agent-runner: startup reconciliation cleared orphaned running conversations", "count", reaped)
	}
}

// failOrphanedRunningConversation marks conv failed only if it is still
// running and its heartbeat-persisted updated_at is older than staleBefore,
// publishes the same realtime and durable terminal-status notifications
// handler.publishTerminalStatus does, and reports whether this call won the
// race. The durable status lets services/api's AgentQueueConsumer advance
// the agent/folder queue and release the slot.
func failOrphanedRunningConversation(
	ctx context.Context,
	convRepo *postgres.ConversationRepository,
	publisher *messaging.Publisher,
	log *slog.Logger,
	conv postgres.RunningConversation,
	staleBefore time.Time,
	errorMessage string,
) bool {
	failed, err := convRepo.FailStaleRunningConversation(ctx, conv.ID, staleBefore, errorMessage, agent.InterruptOrphaned)
	if err != nil {
		log.Warn("agent-runner: failed to mark orphaned conversation failed", "conversation_id", conv.ID, "error", err)
		return false
	}
	if !failed {
		return false // reached a real terminal status concurrently — leave it
	}
	projectID, ownerAccountID, err := convRepo.GetConversationRealtimeContext(ctx, conv.ID)
	if err != nil {
		log.Warn("agent-runner: failed to resolve realtime context for orphaned conversation", "conversation_id", conv.ID, "error", err)
	} else if err := publisher.PublishRealtime(ctx, projectID, conv.ID, "agent.conversation.failed", nil, ownerAccountID); err != nil {
		log.Warn("agent-runner: failed to publish realtime status for orphaned conversation", "conversation_id", conv.ID, "error", err)
	}
	if err := publisher.PublishConversationStatus(ctx, conv.ID, "failed"); err != nil {
		log.Warn("agent-runner: failed to publish conversation status for orphaned conversation", "conversation_id", conv.ID, "error", err)
	}
	log.Info("agent-runner: failed an orphaned running conversation",
		"conversation_id", conv.ID, "agent_id", conv.AgentID, "untouched_since", conv.UpdatedAt)
	return true
}
