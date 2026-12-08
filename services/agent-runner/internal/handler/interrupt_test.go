package handler

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/executor"
)

func TestInterruptReasonFor(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"turn timeout", fmt.Errorf("executor: acp session/prompt: %w", context.DeadlineExceeded), agent.InterruptTimeout},
		{"tool-call cap", fmt.Errorf("executor: acp session/prompt: %w", acp.ErrMaxToolCalls), agent.InterruptMaxToolCalls},
		{"sandbox start", fmt.Errorf("wrapped: %w", executor.ErrSandboxStart), agent.InterruptSandboxStartFailed},
		{
			// A sandbox that never became ready within its deadline is a
			// start failure, not a turn timeout.
			"sandbox start that timed out",
			fmt.Errorf("%w: %w", executor.ErrSandboxStart, context.DeadlineExceeded),
			agent.InterruptSandboxStartFailed,
		},
		{"anything else", errors.New("boom"), agent.InterruptError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := interruptReasonFor(tt.err); got != tt.want {
				t.Fatalf("interruptReasonFor(%v) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

func TestProviderInterruptReason(t *testing.T) {
	tests := []struct {
		kind acp.ProviderErrorKind
		want string
	}{
		{acp.ProviderErrorRateLimited, agent.InterruptProviderRateLimit},
		{acp.ProviderErrorQuotaExceeded, agent.InterruptProviderCredits},
		{acp.ProviderErrorKind("something_new"), ""},
	}
	for _, tt := range tests {
		if got := providerInterruptReason(tt.kind); got != tt.want {
			t.Errorf("providerInterruptReason(%q) = %q, want %q", tt.kind, got, tt.want)
		}
	}
}
