package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/Paca-AI/agent-runner/internal/chatsandbox"
	"github.com/Paca-AI/agent-runner/internal/handler"
	"github.com/Paca-AI/agent-runner/internal/registry"
)

// than idleTimeout — mirrors executor.py's reap_idle_chat_sandboxes: the
// disconnect-detection mechanism for a chat conversation whose frontend tab
// stopped sending "agent.heartbeat" control messages (closed, crashed, lost
// network), since nothing else would ever notice and stop that sandbox.
// Runs until ctx is done. Reuses h.TeardownPausedChatSandbox — the same
// stop/status-write/publish path HandleControl's stop case uses — rather
// than a second hand-copied version of that logic.
func reapIdleChatSandboxes(
	ctx context.Context,
	h *handler.Handler,
	chatSandboxes *chatsandbox.Registry,
	inFlight *registry.Conversations,
	idleTimeout time.Duration,
	log *slog.Logger,
) {
	ticker := time.NewTicker(idleReaperInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, convID := range chatSandboxes.FindIdle(time.Now(), idleTimeout, inFlight.IsRegistered) {
				log.Info("agent-runner: reaping idle chat sandbox", "conversation_id", convID)
				h.TeardownPausedChatSandbox(ctx, convID)
			}
		}
	}
}

// reapIdleProviderCLIClients periodically closes provider_cli environment
// conversations' cached ACP clients idle longer than idleTimeout — the
// handler.Handler.ProviderCLIEnvClients counterpart to reapIdleChatSandboxes
// above. Unlike that one, there's no user-visible "disconnected tab" this is
// detecting: it's purely bounding how long an unused connection (and the
// claude subprocess goose keeps alive behind it) sits around for a
// conversation nobody has replied to in a while. Reuses the same
// ChatSandboxIdleTimeout setting as chat sandboxes rather than adding a
// dedicated config knob — revisit with its own setting if that timeout ever
// needs to diverge from chat sandboxes' for a real reason.
func reapIdleProviderCLIClients(
	ctx context.Context,
	h *handler.Handler,
	providerCLIEnvClients *chatsandbox.Registry,
	inFlight *registry.Conversations,
	idleTimeout time.Duration,
	log *slog.Logger,
) {
	ticker := time.NewTicker(idleReaperInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, convID := range providerCLIEnvClients.FindIdle(time.Now(), idleTimeout, inFlight.IsRegistered) {
				log.Info("agent-runner: reaping idle provider_cli client", "conversation_id", convID)
				h.TeardownIdleProviderCLIClient(convID)
			}
		}
	}
}
