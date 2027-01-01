package handler

import (
	"context"
	"errors"
	"time"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/executor"
)

// runnerShutdownMessage is the error_message a turn lost to this process
// shutting down records, alongside the "runner_shutdown" interrupt reason.
const runnerShutdownMessage = "agent-runner shut down while this turn was running (for example a deploy or a node drain); the turn was lost. Retry it to run it again."

// shutdownStatusTimeout bounds recordShutdownInterruption's and
// failDisallowed's writes, which run on a context detached from the (possibly
// already cancelled) process context.
// Kept inside messaging.Consumer.WaitForInFlight's drain window in main and
// the 10s `docker stop` default grace period.
const shutdownStatusTimeout = 5 * time.Second

// recordShutdownInterruption ends a turn that this process's own shutdown
// cut off: "failed" with the "runner_shutdown" reason, published like any
// other failure so services/api advances the agent's queue and resumes a
// waiting automation. ctx is cancelled by then, so the status is written
// first, on a detached bounded context, before the sandbox teardown that
// may take longer.
func (h *Handler) recordShutdownInterruption(ctx context.Context, trigger agent.Trigger, result executor.Result) {
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownStatusTimeout)
	defer cancel()
	errMsg := runnerShutdownMessage
	if err := h.ConvRepo.UpdateStatusInterrupted(detached, trigger.ConversationID, "failed", &errMsg, agent.InterruptRunnerShutdown); err != nil {
		h.Log.Warn("agent-runner: failed to record shutdown interruption",
			"conversation_id", trigger.ConversationID, "error", err)
	}
	h.publishTerminalStatus(detached, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "failed", "agent.conversation.failed")
	h.tearDownSandbox(detached, trigger, result)
	h.Log.Info("agent-runner: conversation interrupted by shutdown",
		"conversation_id", trigger.ConversationID)
}

// interruptReasonFor maps a failed turn's error to the interrupt reason
// recorded with it (one of the agent.Interrupt* values). Ordered from the
// most to the least specific cause: a sandbox that never started because it
// timed out is a start failure, not a turn timeout.
func interruptReasonFor(err error) string {
	switch {
	case errors.Is(err, acp.ErrMaxToolCalls):
		return agent.InterruptMaxToolCalls
	case errors.Is(err, executor.ErrSandboxStart):
		return agent.InterruptSandboxStartFailed
	}
	if kind, ok := acp.ClassifyProviderError(err); ok {
		if reason := providerInterruptReason(kind); reason != "" {
			return reason
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return agent.InterruptTimeout
	}
	return agent.InterruptError
}

// providerInterruptReason maps a classified provider error to its interrupt
// reason, or "" for a kind with no specific reason.
func providerInterruptReason(kind acp.ProviderErrorKind) string {
	switch kind {
	case acp.ProviderErrorRateLimited:
		return agent.InterruptProviderRateLimit
	case acp.ProviderErrorQuotaExceeded:
		return agent.InterruptProviderCredits
	}
	return ""
}
