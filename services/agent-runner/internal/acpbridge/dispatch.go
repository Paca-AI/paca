package acpbridge

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/messaging"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
)

const (
	offlineMessage = "Local ACP bridge is not connected. Run `paca agent bridge` in your " +
		"project folder (the agent's page shows how to set it up), then try again."
	timeoutMessage = "ACP turn timed out waiting for a result from the local bridge. Check " +
		"that `paca agent bridge` is still running and reachable, then retry."
	cannotAskMessage = "Auto-approve is off for this agent, but the connected bridge is too old to " +
		"ask for permission: it would approve everything. Update the paca command line on the " +
		"machine that runs `paca agent bridge`, start the bridge again, then retry."

	// permissionRecheckInterval is how often the watchdog looks again at a turn
	// that is waiting for a person.
	permissionRecheckInterval = time.Minute
)

// Dispatcher routes triggers for acp-type agents to their connected local
// bridge — mirrors agent/acp_dispatch.py's role for LLM agents
// (executor.Run/handler.Handler), but never spins up a sandbox: the ACP CLI
// runs entirely on the user's own machine via apps/cli, connected
// through Registry/server.go. Auth, MCP servers, and skills are all the
// user's own local responsibility — nothing is forwarded from Paca.
type Dispatcher struct {
	Registry  *Registry
	ConvRepo  *postgres.ConversationRepository
	Publisher *messaging.Publisher
	Log       Logger

	// dispatchGen maps a conversation id to the generation of its latest
	// dispatch (uuid.UUID -> uint64). Each watchdog only acts while its own
	// dispatch is still the latest, so a watchdog armed by an earlier turn
	// cannot fail a conversation the user has since resumed. In-memory, so it
	// only covers dispatches made by this process: with several agent-runner
	// replicas a resume handled by another replica is not seen here.
	dispatchGen sync.Map
	genCounter  atomic.Uint64
}

// DispatchTrigger hands trigger off to cfg's connected local ACP bridge.
// Mirrors dispatch_acp_trigger: fails the conversation immediately if the
// bridge isn't connected (checked, then re-checked after the dispatch
// publish itself — Valkey Pub/Sub has no delivery guarantee, so a bridge
// that disconnects between the two checks needs the same failure path),
// otherwise schedules a watchdog to fail the conversation if the bridge
// never reports a terminal turn_status within its timeout.
func (d *Dispatcher) DispatchTrigger(ctx context.Context, trigger agent.Trigger, cfg *agent.ACPConfig) error {
	online, err := d.Registry.IsOnline(ctx, cfg.ID)
	if err != nil {
		return err
	}
	if !online {
		d.Log.Info("acpbridge: bridge offline; failing conversation",
			"agent_id", cfg.ID, "conversation_id", trigger.ConversationID)
		return d.failOffline(ctx, trigger)
	}
	if !cfg.ACPAutoApprove {
		asks, err := d.Registry.AsksPermission(ctx, cfg.ID)
		if err != nil {
			return err
		}
		if !asks {
			d.Log.Info("acpbridge: bridge cannot ask for permission; failing conversation",
				"agent_id", cfg.ID, "conversation_id", trigger.ConversationID)
			return d.failUndispatched(ctx, trigger, cannotAskMessage, agent.InterruptError)
		}
	}

	if err := d.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "running", nil); err != nil {
		return err
	}

	// Recorded before the publish so a watchdog from an earlier dispatch is
	// already stale by the time the new turn can start.
	gen := d.genCounter.Add(1)
	d.dispatchGen.Store(trigger.ConversationID, gen)

	dispatched, err := d.Registry.Dispatch(ctx, cfg.ID, map[string]any{
		"type":            "start_turn",
		"conversation_id": trigger.ConversationID.String(),
		"project_id":      projectIDOrEmpty(trigger.ProjectID),
		"message":         BuildACPMessage(trigger, cfg.ACPProvider),
		// The user's own text, shown in the transcript instead of the
		// prompt-wrapped message above. Always send the key, even when empty:
		// the bridge reads a missing key as "older server" and falls back to
		// the wrapped message, so never add omitempty here.
		"display_message": trigger.Message,
		// Persisted with the user_message event so the transcript can render
		// attached-context badges (the prompt-wrapped message still carries
		// the "## Attached Context" section for the agent itself).
		"context_items": trigger.ContextItems,
		"trigger_type":  string(trigger.TriggerType),
		"acp_provider":  cfg.ACPProvider,
		"acp_command":   cfg.ACPCommand,
		"acp_model":     cfg.ACPModel,
		"acp_effort":    cfg.ACPEffort,
		// Always sent: the bridge reads a missing key as "older server" and
		// approves every request.
		"acp_auto_approve": cfg.ACPAutoApprove,
		// Task/comment/chat linkage the bridge uses to group conversations
		// into per-task (or per-chat) sessions. Empty when the trigger has no
		// such link (e.g. project-global chat, or an automation message with
		// no task); an older bridge simply ignores these keys.
		"task_id":         uuidPtrOrEmpty(trigger.TaskID),
		"document_id":     uuidPtrOrEmpty(trigger.DocumentID),
		"comment_id":      uuidPtrOrEmpty(trigger.CommentID),
		"chat_session_id": uuidPtrOrEmpty(trigger.ChatSessionID),
	})
	if err != nil {
		d.dispatchGen.CompareAndDelete(trigger.ConversationID, gen)
		return err
	}
	if !dispatched {
		d.dispatchGen.CompareAndDelete(trigger.ConversationID, gen)
		// Bridge disconnected between the IsOnline check above and here
		// (e.g. the daemon crashed mid-dispatch) — fail the same way.
		d.Log.Info("acpbridge: bridge went offline before dispatch; failing conversation",
			"agent_id", cfg.ID, "conversation_id", trigger.ConversationID)
		return d.failOffline(ctx, trigger)
	}

	timeoutMinutes := cfg.TimeoutMinutes
	if timeoutMinutes <= 0 {
		timeoutMinutes = 1
	}
	go d.watchdog(trigger.ConversationID, trigger.ProjectID, time.Duration(timeoutMinutes)*time.Minute, trigger.ActorAccountID, gen)
	return nil
}

// Watching reports whether a watchdog armed by this process still covers
// conversationID, in which case the watchdog decides when its turn times out.
func (d *Dispatcher) Watching(conversationID uuid.UUID) bool {
	_, ok := d.dispatchGen.Load(conversationID)
	return ok
}

func (d *Dispatcher) failOffline(ctx context.Context, trigger agent.Trigger) error {
	return d.failUndispatched(ctx, trigger, offlineMessage, agent.InterruptBridgeOffline)
}

// failUndispatched fails a conversation whose turn never reached a bridge.
func (d *Dispatcher) failUndispatched(ctx context.Context, trigger agent.Trigger, errMsg, reason string) error {
	if err := d.ConvRepo.UpdateStatusInterrupted(ctx, trigger.ConversationID, "failed", &errMsg, reason); err != nil {
		return err
	}
	d.publishQueueStatus(ctx, trigger.ConversationID, "failed")
	if err := d.Publisher.PublishRealtime(ctx, trigger.ProjectID, trigger.ConversationID,
		"agent.conversation.failed", nil, trigger.ActorAccountID); err != nil {
		d.Log.Warn("acpbridge: failed to publish realtime status",
			"conversation_id", trigger.ConversationID, "error", err)
	}
	return nil
}

// watchdog fails a dispatched ACP turn that never reported a terminal
// turn_status. Dispatch to the bridge goes over Valkey Pub/Sub (see
// Registry.Dispatch), which has no delivery guarantee — a start_turn
// published while the daemon is mid-reconnect is silently dropped, leaving
// the conversation stuck at "running" with nothing to ever move it forward.
// This is the backstop: after timeout, fail the conversation if it hasn't
// already reached a terminal status or been paused by the user. Race-safe against a legitimate late
// turn_status via ConvRepo.FailIfNotTerminal's conditional UPDATE.
//
// Time spent waiting for a person to answer a permission request does not count
// towards timeout; see timeLeft.
//
// Runs detached from the request that scheduled it (mirrors
// asyncio.create_task, not tied to the caller's own context) — a long-lived
// timer that must survive after DispatchTrigger itself has already
// returned.
func (d *Dispatcher) watchdog(conversationID, projectID uuid.UUID, timeout time.Duration, actorAccountID *uuid.UUID, gen uint64) {
	ctx := context.Background()
	dispatched := time.Now()
	for left := timeout; left > 0; {
		time.Sleep(left)
		if current, ok := d.dispatchGen.Load(conversationID); !ok || current != gen {
			break
		}
		left = d.timeLeft(ctx, conversationID, dispatched, timeout)
	}
	// A newer dispatch (the user resumed the conversation) owns the turn now
	// and armed its own watchdog; leave it alone.
	if !d.dispatchGen.CompareAndDelete(conversationID, gen) {
		return
	}
	failed, err := d.ConvRepo.FailIfNotTerminal(ctx, conversationID, timeoutMessage, agent.InterruptTimeout)
	if err != nil {
		d.Log.Warn("acpbridge: watchdog failed to check/update conversation status",
			"conversation_id", conversationID, "error", err)
		return
	}
	if !failed {
		return
	}
	d.Log.Warn("acpbridge: ACP turn timed out with no turn_status from the bridge",
		"conversation_id", conversationID, "timeout", timeout)
	d.publishQueueStatus(ctx, conversationID, "failed")
	if err := d.Publisher.PublishRealtime(ctx, projectID, conversationID,
		"agent.conversation.failed", nil, actorAccountID); err != nil {
		d.Log.Warn("acpbridge: failed to publish realtime status",
			"conversation_id", conversationID, "error", err)
	}
}

// timeLeft is how long a turn dispatched at the given time may still run before
// it counts as stuck, which is never while one of its permission requests is
// unanswered. Whether the bridge is connected right now makes no difference: its
// agent goes on waiting through a lost connection or a closed laptop.
func (d *Dispatcher) timeLeft(ctx context.Context, conversationID uuid.UUID, dispatched time.Time, timeout time.Duration) time.Duration {
	waited, open, err := d.ConvRepo.PermissionWait(ctx, conversationID, dispatched)
	if err != nil {
		d.Log.Warn("acpbridge: watchdog failed to read permission requests; checking again later",
			"conversation_id", conversationID, "error", err)
		return permissionRecheckInterval
	}
	return turnTimeLeft(timeout, time.Since(dispatched), waited, open)
}

// turnTimeLeft is timeLeft's decision.
func turnTimeLeft(timeout, elapsed, waited time.Duration, open bool) time.Duration {
	left := timeout + waited - elapsed
	if open {
		return max(permissionRecheckInterval, left)
	}
	return left
}

// AwaitingAnswer reports whether a running conversation waits for a person to
// answer a permission request, which reconciliation must not mistake for a turn
// nobody runs.
func (d *Dispatcher) AwaitingAnswer(ctx context.Context, conversationID uuid.UUID) bool {
	_, open, err := d.ConvRepo.PermissionWait(ctx, conversationID, time.Time{})
	if err != nil {
		d.Log.Warn("acpbridge: failed to read permission requests", "conversation_id", conversationID, "error", err)
		return true // Not knowing is no reason to fail the turn; the next pass asks again.
	}
	return open
}

// publishQueueStatus tells services/api's AgentQueueConsumer that an ACP
// conversation reached a terminal status, so AdvanceQueue can start whatever
// is queued behind this agent. handler.publishTerminalStatus does the same for
// sandboxed agents; without it here, an ACP agent's backlog is only ever
// drained by a StopConversation. Best-effort, like every publish in this
// file: the DB status the caller just wrote stays the source of truth.
// AdvanceQueue tolerates a duplicate event (see claimQueuedForDispatch), so a
// late turn_status racing the watchdog is harmless.
func (d *Dispatcher) publishQueueStatus(ctx context.Context, conversationID uuid.UUID, status string) {
	if err := d.Publisher.PublishConversationStatus(ctx, conversationID, status); err != nil {
		d.Log.Warn("acpbridge: failed to publish conversation status",
			"conversation_id", conversationID, "status", status, "error", err)
	}
}

// isTerminalStatus mirrors services/api's agentdom.ConversationStatus.IsTerminal:
// the statuses a conversation never leaves, and the only ones AdvanceQueue
// should hear about ("paused" and "running" are not).
func isTerminalStatus(status string) bool {
	return status == "finished" || status == "failed" || status == "stopped"
}

func projectIDOrEmpty(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}

func uuidPtrOrEmpty(id *uuid.UUID) string {
	if id == nil || *id == uuid.Nil {
		return ""
	}
	return id.String()
}
