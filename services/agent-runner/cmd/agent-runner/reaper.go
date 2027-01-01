package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/messaging"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
)

// sandbox listing can vouch for: environment-backed runner-executed ones
// whose heartbeat stopped, and acp ones whose watchdog is gone. A live
// trigger keeps updated_at fresh from the moment the consumer reads it; once
// its process dies the row ages past reconcileConversationGrace (or, for acp,
// acpOrphanedAfter) and is failed here. The periodic pass (not startup) owns
// these rows so an undispatched trigger waiting in the stream can first be
// read and heartbeated. liveACP reports whether an acp conversation is still
// accounted for: this process has a watchdog on it, or it waits for a person to
// answer a permission request (see acpbridge.Dispatcher's Watching and
// AwaitingAnswer).
func reapStaleConversations(
	ctx context.Context,
	convRepo *postgres.ConversationRepository,
	publisher *messaging.Publisher,
	liveACP func(postgres.RunningConversation) bool,
	log *slog.Logger,
) {
	ticker := time.NewTicker(conversationReconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			reapStaleConversationsOnce(ctx, convRepo, publisher, liveACP, log, now)
		}
	}
}

// reapStaleConversationsOnce runs one periodic reconciliation pass.
func reapStaleConversationsOnce(
	ctx context.Context,
	convRepo *postgres.ConversationRepository,
	publisher *messaging.Publisher,
	liveACP func(postgres.RunningConversation) bool,
	log *slog.Logger,
	now time.Time,
) {
	convs, err := convRepo.ListRunningConversations(ctx)
	if err != nil {
		log.Warn("agent-runner: failed to list running conversations for periodic reconciliation", "error", err)
		return
	}
	reaped := 0
	for _, conv := range convs {
		var staleBefore time.Time
		var errorMessage string
		switch {
		case shouldReapStaleEnvironmentConversation(conv, now):
			staleBefore, errorMessage = now.Add(-reconcileConversationGrace), orphanedConversationMessage
		case shouldReapStaleACPConversation(conv, now) && !liveACP(conv):
			staleBefore, errorMessage = now.Add(-acpOrphanedAfter(conv)), orphanedACPConversationMessage
		default:
			continue
		}
		if failOrphanedRunningConversation(ctx, convRepo, publisher, log, conv, staleBefore, errorMessage) {
			reaped++
		}
	}
	if reaped > 0 {
		log.Info("agent-runner: periodic reconciliation cleared orphaned running conversations", "count", reaped)
	}
}

// shouldReapRunningConversation decides whether conv is an ephemeral-sandbox
// leftover rather than a turn someone is running right now — a pure function
// of the row, the backend's live set and the clock so every branch is
// unit-tested (main_test.go) without a database or a sandbox backend.
//
// Two reasons to leave a row alone, in the order they cost the least to
// check:
//   - not a runner-executed agent (llm or provider_cli): an acp turn runs in
//     the operator's own daemon, not a sandbox this process can list.
//   - live sandbox, or within reconcileConversationGrace: a dispatch that has
//     just marked the row "running" may not have its sandbox visible yet.
//
// Environment-backed rows are deliberately left to the periodic pass: an
// API-dispatched trigger can sit unread in the stream during a runner outage,
// so a startup pass could mistake it for an orphan before the consumer reads
// it and starts its heartbeat. Everything absent from live for ephemeral
// runner-owned turns is an orphan, whatever killed the process that owned it.
func shouldReapRunningConversation(conv postgres.RunningConversation, live map[string]struct{}, now time.Time) bool {
	if !isRunnerOwnedAgentType(conv.AgentType) || conv.Environment.Valid {
		return false
	}
	if _, ok := live[conv.ID.String()]; ok {
		return false
	}
	return now.Sub(conv.UpdatedAt) > reconcileConversationGrace
}

// shouldReapStaleEnvironmentConversation is the periodic reaper's filter:
// environment-backed runner-executed rows (llm or provider_cli) whose
// heartbeat has stopped for longer than reconcileConversationGrace.
func shouldReapStaleEnvironmentConversation(conv postgres.RunningConversation, now time.Time) bool {
	if !isRunnerOwnedAgentType(conv.AgentType) || !conv.Environment.Valid {
		return false
	}
	return now.Sub(conv.UpdatedAt) > reconcileConversationGrace
}

// shouldReapStaleACPConversation is the periodic reaper's filter for acp rows
// that outlived acpOrphanedAfter.
func shouldReapStaleACPConversation(conv postgres.RunningConversation, now time.Time) bool {
	return conv.AgentType == "acp" && now.Sub(conv.UpdatedAt) > acpOrphanedAfter(conv)
}

// acpOrphanedAfter is how long an acp row may stay "running" untouched before
// it counts as orphaned. Nothing heartbeats an acp turn once it is dispatched,
// so its age alone says nothing until the agent's own timeout has passed. By
// then acpbridge.Dispatcher's in-memory watchdog has failed the turn, unless
// the process holding it died. reconcileConversationGrace on top keeps this
// from racing a watchdog on another replica.
func acpOrphanedAfter(conv postgres.RunningConversation) time.Duration {
	// Same floor as Dispatcher.DispatchTrigger.
	return time.Duration(max(conv.TimeoutMinutes, 1))*time.Minute + reconcileConversationGrace
}

func isRunnerOwnedAgentType(agentType string) bool {
	return agentType == agent.AgentTypeLLM || agentType == agent.AgentTypeProviderCLI
}
