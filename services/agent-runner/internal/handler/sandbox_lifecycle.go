package handler

import (
	"context"
	"time"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/chatsandbox"
	"github.com/Paca-AI/agent-runner/internal/executor"
)

// keepSandboxAlive registers result's sandbox in ChatSandboxes so the next
// reply in this chat conversation can reattach to it instead of cold-
// starting — call only for a chat trigger reaching a natural finish or an
// interrupt-only pause (never on error or a full stop).
func (h *Handler) keepSandboxAlive(trigger agent.Trigger, result executor.Result) {
	if trigger.EnvironmentID != nil {
		// Static environments have no in-memory resume registry — every
		// turn re-attaches fresh via executor.coldStartEnvironment against
		// the still-running container instead (see that method's doc
		// comment and docs/ai-agent/environment-management.md's "no new
		// in-memory registry" design choice). Registering here would also
		// be wrong on its own terms: result.Handle is nil for this path
		// (coldStartEnvironment returns no sandbox.Handle), so a later
		// TeardownPausedChatSandbox popping this entry would call
		// Executor.StopSandbox(nil) against the shared container's
		// identity, not a real per-conversation one.
		return
	}
	h.ChatSandboxes.Set(trigger.ConversationID, &chatsandbox.State{
		Handle:         result.Handle,
		Client:         result.Client,
		SessionID:      result.SessionID,
		ProjectID:      trigger.ProjectID,
		ActorAccountID: trigger.ActorAccountID,
		LastActiveAt:   time.Now(),
	})
}

// keepProviderCLIClientAlive registers result's ACP client in
// ProviderCLIEnvClients so this conversation's next turn can reattach to it
// with a plain session/prompt instead of a fresh connection's session/load
// — see that field's own doc comment for why a provider_cli environment
// conversation needs this when an ordinary llm/acp one doesn't. Call only
// on a turn's natural finish, mirroring keepSandboxAlive's own scoping
// (never on error or an interrupt — see tearDownSandbox, still used for
// those paths even for a provider_cli conversation, which also pops any
// entry this function previously registered).
//
// Handle is deliberately left nil (same reasoning as keepSandboxAlive's own
// EnvironmentID-guarded case): the shared environment container is never
// this registry's to stop, only the local *acp.Client connection is.
func (h *Handler) keepProviderCLIClientAlive(ctx context.Context, trigger agent.Trigger, result executor.Result) {
	h.ProviderCLIEnvClients.Set(trigger.ConversationID, &chatsandbox.State{
		Client:         result.Client,
		SessionID:      result.SessionID,
		ProjectID:      trigger.ProjectID,
		ActorAccountID: trigger.ActorAccountID,
		LastActiveAt:   time.Now(),
	})
	// tearDownSandbox's own environment branch normally does this bump —
	// bypassed here since this path calls neither it nor that branch, but a
	// kept-alive turn is exactly as much "activity" for the idle-environment
	// reaper's purposes as a torn-down one.
	if h.EnvironmentRepo != nil && trigger.EnvironmentID != nil {
		if err := h.EnvironmentRepo.TouchEnvironment(context.WithoutCancel(ctx), *trigger.EnvironmentID); err != nil {
			h.Log.Warn("agent-runner: failed to touch environment after turn",
				"conversation_id", trigger.ConversationID, "environment_id", *trigger.EnvironmentID, "error", err)
		}
	}
}

// tearDownSandbox stops the sandbox in result (if any was actually reached)
// and removes any ChatSandboxes/ProviderCLIEnvClients entry for this
// conversation — both Pops are harmless no-ops for a trigger/agent type that
// never registers in that particular registry, so this is safe to call
// unconditionally on every non-keep-alive path (error, full stop, or an
// ordinary finish for an agent type that doesn't keep its client alive).
//
// For an environment-backed turn it also asks goose to close the ACP session
// before dropping the local client (best-effort, short detached timeout), so
// a durable environment's long-lived goose serve releases that session's
// in-memory agent and MCP subprocesses instead of accumulating them until
// the container is recreated or runs out of memory.
func (h *Handler) tearDownSandbox(ctx context.Context, trigger agent.Trigger, result executor.Result) {
	h.ChatSandboxes.Pop(trigger.ConversationID)
	h.ProviderCLIEnvClients.Pop(trigger.ConversationID)

	if trigger.EnvironmentID != nil {
		if err := closeACPSession(ctx, result.Client, result.SessionID); err != nil && h.Log != nil {
			h.Log.Warn("agent-runner: failed to close environment acp session",
				"conversation_id", trigger.ConversationID,
				"environment_id", *trigger.EnvironmentID,
				"session_id", result.SessionID,
				"error", err)
		}
	}
	result.Client.Close()

	if trigger.EnvironmentID != nil {
		// Static environments are never torn down as a side effect of a
		// conversation turn ending — see
		// docs/ai-agent/environment-management.md's "Conversation attach
		// path": stopping the shared container is exclusively the idle
		// reaper's job (cmd/agent-runner/main.go's reapIdleEnvironments) or
		// an explicit user Stop action via services/api's internal
		// endpoint, never a per-turn or per-conversation-end side effect
		// here. All this does is close the local client connection (above)
		// and bump last_active_at so the idle reaper's clock reflects this
		// turn having just happened.
		//
		// TeardownPausedChatSandbox has no equivalent branch to add: it
		// only ever tears down a ChatSandboxes-registered entry, and
		// keepSandboxAlive's own EnvironmentID guard means a static
		// environment's conversation is never registered there in the
		// first place — so that function already naturally never touches
		// an environment's shared container, with nothing further needed.
		if h.EnvironmentRepo != nil {
			if err := h.EnvironmentRepo.TouchEnvironment(context.WithoutCancel(ctx), *trigger.EnvironmentID); err != nil {
				h.Log.Warn("agent-runner: failed to touch environment after turn",
					"conversation_id", trigger.ConversationID, "environment_id", *trigger.EnvironmentID, "error", err)
			}
		}
		return
	}

	if result.Handle == nil {
		return
	}
	if err := h.Executor.StopSandbox(context.WithoutCancel(ctx), result.Handle); err != nil {
		h.Log.Warn("agent-runner: failed to stop sandbox",
			"conversation_id", trigger.ConversationID, "error", err)
	}
}
