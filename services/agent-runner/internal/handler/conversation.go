package handler

import (
	"context"
	"errors"
	"fmt"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/chatsandbox"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
)

// Handle runs one conversation turn for trigger, dispatching to the ACP
// bridge instead when the trigger's agent is an acp-type agent.
func (h *Handler) Handle(ctx context.Context, trigger agent.Trigger) error {
	if !h.Gate.Allowed(trigger.AgentID) {
		// Not ours to run, and agent-runner is the only consumer of
		// paca:agent:triggers now, so nobody else will run it either — see
		// config.Gate's doc comment on what AllowedAgentIDs is actually for
		// now that it's no longer coordinating against a second service.
		// Applies uniformly to llm- and acp-type triggers alike.
		return h.failDisallowed(ctx, trigger)
	}

	// Chat conversations are owner-private: their realtime events must route
	// to the owner's user room, not the project room. Resolve the owner user
	// id once here (sessionless triggers have ChatSessionID == nil and keep a
	// nil ActorAccountID, staying project-shared) so both the llm path and the
	// acp dispatch path below publish the right room.
	if trigger.ChatSessionID != nil {
		_, ownerAccountID, err := h.ConvRepo.GetConversationRealtimeContext(ctx, trigger.ConversationID)
		if err != nil {
			return fmt.Errorf("resolve realtime owner for conversation %s: %w", trigger.ConversationID, err)
		}
		trigger.ActorAccountID = ownerAccountID
	}

	cfg, err := h.AgentRepo.FindByID(ctx, trigger.AgentID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotLLMAgent) {
			// Not an llm-type agent — dispatch_acp_trigger's job instead of
			// run_conversation's, mirrors worker.py's _process_trigger
			// branching on agent_config.agent_type.
			return h.dispatchACP(ctx, trigger)
		}
		// Anything else (DB down, agent genuinely missing) — leave the
		// message unacknowledged so it's retried once the transient
		// condition (if it is one) clears, matching Handler's contract.
		return fmt.Errorf("resolve agent %s: %w", trigger.AgentID, err)
	}

	// Marked "running" before loading bundled skills below, not after —
	// mirrors run_conversation's own ordering (it wrote RUNNING before
	// loading default skills) so a load failure is caught by this
	// function's own error handling and surfaced as a visible "failed"
	// status, rather than leaving the conversation's status untouched at
	// whatever it was pre-trigger. Without this ordering, a transient
	// services/api outage during BundledSkills.Load left conversations
	// stuck indefinitely with no visible error and no retry — this
	// service's Valkey consumer has no XCLAIM/XAUTOCLAIM reclaim logic, so
	// a message left unacknowledged on error is never actually redelivered.
	if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "running", nil); err != nil {
		return fmt.Errorf("mark conversation %s running: %w", trigger.ConversationID, err)
	}

	// Bundled skills (e.g. `paca`, `paca-do`) are always-active scaffolding
	// that mirrors services/ai-agent's builder.load_default_skills() —
	// without it, an agent has no instructions telling it a linked repo
	// exists or how to reach it (list_repositories/clone_repository), and
	// silently starts working against an empty sandbox. Prepended ahead of
	// cfg.Skills so per-agent customizations still render after it. Nil
	// only in tooling that doesn't wire a PACA_API_URL (see test/e2e's
	// Handler construction) — real deployments always set it.
	if h.BundledSkills != nil {
		bundled, err := h.BundledSkills.Load(ctx)
		if err != nil {
			errMsg := fmt.Sprintf("failed to load bundled skills: %v", err)
			if statusErr := h.ConvRepo.UpdateStatusInterrupted(ctx, trigger.ConversationID, "failed", &errMsg, agent.InterruptError); statusErr != nil {
				h.Log.Warn("agent-runner: failed to record failure status after a bundled-skills load error",
					"conversation_id", trigger.ConversationID, "error", statusErr)
			}
			h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "failed", "agent.conversation.failed")
			h.Log.Error("agent-runner: failed to load bundled skills",
				"conversation_id", trigger.ConversationID, "agent_id", trigger.AgentID, "error", err)
			// The failure is already recorded and visible, so ack (return
			// nil) rather than leave it stuck redelivering forever — same
			// contract every other terminal failure in this function uses.
			return nil
		}
		cfg.Skills = append(bundled, cfg.Skills...)
	}

	h.Log.Info("agent-runner: running conversation",
		"conversation_id", trigger.ConversationID, "agent_id", trigger.AgentID)

	// isChat gates every piece of continuity behavior below — mirrors
	// executor.py's is_chat, computed once at the top of run_conversation
	// for the same reason. Only an *ephemeral* chat_message conversation
	// ever pauses between turns (see the isChat branch below); every other
	// trigger type, and a chat_message conversation attached to a static
	// environment, is torn down after its one turn exactly as before this
	// feature existed.
	isChat := trigger.TriggerType == agent.TriggerChatMessage

	// Derived, cancellable independently of ctx (the consumer's own
	// lifetime context) so HandleControl can interrupt just this one
	// conversation's turn via InFlight.Interrupt — see registry.Conversations.
	//
	// Registered *before* the ChatSandboxes.Get below, not after: this is
	// what makes this conversation visible as in-flight (InFlight.IsRegistered)
	// to a concurrent TeardownPausedChatSandbox call (the idle reaper or a
	// stop control message) before this turn reads — and starts relying on
	// — a reference to the paused sandbox. Registering afterward left a
	// window where a concurrent teardown could see IsRegistered==false and
	// stop/pop the very sandbox this turn had already read a handle to.
	runCtx, cancelRun := context.WithCancel(ctx)

	// Register-then-Get itself still isn't safe on its own: IsRegistered and
	// Pop in TeardownPausedChatSandbox are two separate operations too (see
	// that function's own comment), so a concurrent stop control message or
	// idle-reaper tick could observe IsRegistered==false *before* the
	// Register call below runs, decide to proceed, and then Pop (and tear
	// down) the very sandbox this turn reads a handle to via Get —
	// regardless of Register having already happened by the time Get runs.
	// resumeLock closes that gap by making "Register+Get" and
	// TeardownPausedChatSandbox's "IsRegistered-check+Pop" mutually
	// exclusive for this conversation_id: whichever side gets there first
	// completes its whole sequence before the other can begin, so they can
	// no longer interleave into a torn-down-mid-use sandbox. Held only
	// across these two fast, in-memory-map calls — not the rest of this
	// turn — so it doesn't stand between a stop message and an
	// already-in-flight turn the way the per-conversation trigger lock in
	// messaging.Consumer deliberately doesn't either.
	var resume *chatsandbox.State
	regToken := func() uint64 {
		unlock := h.resumeLock().Lock(trigger.ConversationID)
		defer unlock()

		tok := h.InFlight.Register(trigger.ConversationID, cancelRun)
		switch {
		case cfg.AgentType == agent.AgentTypeProviderCLI:
			// Checked before isChat below, not after: a provider_cli agent
			// is always environment-attached (Run's own guard enforces
			// this), but its trigger_type can still be chat_message —
			// exactly the same trigger a chat-sandbox conversation uses —
			// so isChat alone can't distinguish them. A provider_cli
			// conversation is never registered in ChatSandboxes in the
			// first place (keepSandboxAlive's own EnvironmentID guard), so
			// falling into that case here would always find nothing and
			// silently cold-start every single turn — exactly the bug this
			// registry exists to fix. Same Get-not-Pop reasoning as isChat
			// below, against the separate ProviderCLIEnvClients registry
			// instead — see that field's own doc comment for why
			// provider_cli environment conversations need this at all when
			// ordinary environment conversations don't.
			resume, _ = h.ProviderCLIEnvClients.Get(trigger.ConversationID)
		case isChat:
			// A plain Get, not Pop — the entry (if any) stays live in the
			// registry for this turn's *entire* duration, not just until
			// the run starts, so a heartbeat control message arriving
			// mid-turn can still find and refresh it (see HandleControl's
			// ControlHeartbeat case). Mirrors run_conversation's
			// resume_state = chat_sandboxes.get(...).
			resume, _ = h.ChatSandboxes.Get(trigger.ConversationID)
		}
		return tok
	}()

	defer func() {
		h.InFlight.Unregister(trigger.ConversationID, regToken)
		cancelRun()
	}()

	return h.runConversation(ctx, trigger, cfg, runCtx, resume, isChat)
}
