package main

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

func TestShouldReapRunningConversation(t *testing.T) {
	now := time.Now()
	old := now.Add(-reconcileConversationGrace - time.Second)
	fresh := now.Add(-time.Second)
	id := uuid.New()
	base := postgres.RunningConversation{ID: id, AgentType: agent.AgentTypeLLM, UpdatedAt: old}

	for name, tc := range map[string]struct {
		conv postgres.RunningConversation
		live map[string]struct{}
		want bool
	}{
		"orphaned llm sandbox":                     {conv: base, live: map[string]struct{}{}, want: true},
		"live sandbox":                             {conv: base, live: map[string]struct{}{id.String(): {}}, want: false},
		"recent dispatch grace":                    {conv: postgres.RunningConversation{ID: id, AgentType: agent.AgentTypeLLM, UpdatedAt: fresh}, live: map[string]struct{}{}, want: false},
		"environment-backed left to periodic pass": {conv: postgres.RunningConversation{ID: id, AgentType: agent.AgentTypeLLM, Environment: uuid.NullUUID{UUID: uuid.New(), Valid: true}, UpdatedAt: old}, live: map[string]struct{}{}, want: false},
		"orphaned provider_cli sandbox":            {conv: postgres.RunningConversation{ID: id, AgentType: agent.AgentTypeProviderCLI, UpdatedAt: old}, live: map[string]struct{}{}, want: true},
		"ACP agent":                                {conv: postgres.RunningConversation{ID: id, AgentType: "acp", UpdatedAt: old}, live: map[string]struct{}{}, want: false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := shouldReapRunningConversation(tc.conv, tc.live, now); got != tc.want {
				t.Errorf("shouldReapRunningConversation() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestShouldReapStaleEnvironmentConversation(t *testing.T) {
	now := time.Now()
	old := now.Add(-reconcileConversationGrace - time.Second)
	fresh := now.Add(-time.Second)
	for name, tc := range map[string]struct {
		conv postgres.RunningConversation
		want bool
	}{
		"stale environment-backed":       {conv: postgres.RunningConversation{AgentType: agent.AgentTypeLLM, Environment: uuid.NullUUID{UUID: uuid.New(), Valid: true}, UpdatedAt: old}, want: true},
		"stale provider_cli environment": {conv: postgres.RunningConversation{AgentType: agent.AgentTypeProviderCLI, Environment: uuid.NullUUID{UUID: uuid.New(), Valid: true}, UpdatedAt: old}, want: true},
		"fresh environment-backed":       {conv: postgres.RunningConversation{AgentType: agent.AgentTypeLLM, Environment: uuid.NullUUID{UUID: uuid.New(), Valid: true}, UpdatedAt: fresh}, want: false},
		"stale without environment":      {conv: postgres.RunningConversation{AgentType: agent.AgentTypeLLM, UpdatedAt: old}, want: false},
		"stale acp with environment":     {conv: postgres.RunningConversation{AgentType: "acp", Environment: uuid.NullUUID{UUID: uuid.New(), Valid: true}, UpdatedAt: old}, want: false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := shouldReapStaleEnvironmentConversation(tc.conv, now); got != tc.want {
				t.Errorf("shouldReapStaleEnvironmentConversation() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestShouldReapStaleACPConversation(t *testing.T) {
	now := time.Now()
	const timeoutMinutes = 30
	pastTimeout := now.Add(-timeoutMinutes*time.Minute - time.Second)
	pastGrace := pastTimeout.Add(-reconcileConversationGrace)
	for name, tc := range map[string]struct {
		conv postgres.RunningConversation
		want bool
	}{
		"past timeout and grace":            {conv: postgres.RunningConversation{AgentType: "acp", TimeoutMinutes: timeoutMinutes, UpdatedAt: pastGrace}, want: true},
		"past timeout, watchdog may be due": {conv: postgres.RunningConversation{AgentType: "acp", TimeoutMinutes: timeoutMinutes, UpdatedAt: pastTimeout}, want: false},
		"still within timeout":              {conv: postgres.RunningConversation{AgentType: "acp", TimeoutMinutes: timeoutMinutes, UpdatedAt: now.Add(-2 * reconcileConversationGrace)}, want: false},
		"longer timeout":                    {conv: postgres.RunningConversation{AgentType: "acp", TimeoutMinutes: 2 * timeoutMinutes, UpdatedAt: pastGrace}, want: false},
		"no timeout, within the floor":      {conv: postgres.RunningConversation{AgentType: "acp", UpdatedAt: now.Add(-reconcileConversationGrace - time.Second)}, want: false},
		"llm agent":                         {conv: postgres.RunningConversation{AgentType: agent.AgentTypeLLM, TimeoutMinutes: timeoutMinutes, UpdatedAt: pastGrace}, want: false},
		"provider_cli agent":                {conv: postgres.RunningConversation{AgentType: agent.AgentTypeProviderCLI, TimeoutMinutes: timeoutMinutes, UpdatedAt: pastGrace}, want: false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := shouldReapStaleACPConversation(tc.conv, now); got != tc.want {
				t.Errorf("shouldReapStaleACPConversation() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestClassifyReconcileResult_NilErrorMeansClaimRunning covers
// reconcileOneEnvironment's success path: StartEnvironmentByID returning
// no error (the environment was already fine, or was just self-healed)
// must lead to persisting it as running.
func TestClassifyReconcileResult_NilErrorMeansClaimRunning(t *testing.T) {
	if got := classifyReconcileResult(nil); got != reconcileOutcomeClaimRunning {
		t.Errorf("classifyReconcileResult(nil) = %v, want reconcileOutcomeClaimRunning", got)
	}
}

// TestClassifyReconcileResult_BareErrEnvironmentGoneMeansMarkError covers
// the genuinely-unrecoverable case: a bare sandbox.ErrEnvironmentGone (the
// container/Pod and its volume/PVC are both gone) must be classified as an
// actionable error, not left for a silent retry that can never succeed.
func TestClassifyReconcileResult_BareErrEnvironmentGoneMeansMarkError(t *testing.T) {
	if got := classifyReconcileResult(sandbox.ErrEnvironmentGone); got != reconcileOutcomeMarkError {
		t.Errorf("classifyReconcileResult(ErrEnvironmentGone) = %v, want reconcileOutcomeMarkError", got)
	}
}

// TestClassifyReconcileResult_WrappedErrEnvironmentGoneMeansMarkError
// covers the shape every real call site actually returns: both backends'
// recreate paths wrap ErrEnvironmentGone with %w and extra context (see
// k8s.Manager.recreateGoneEnvironmentDeployment and
// docker.Manager.recreateGoneEnvironmentContainer), never return it bare.
// errors.Is must still see through that wrapping.
func TestClassifyReconcileResult_WrappedErrEnvironmentGoneMeansMarkError(t *testing.T) {
	wrapped := fmt.Errorf("sandbox/k8s: environment deployment %s no longer exists, and its volume %s is gone too: %w",
		"env-1", "env-1", sandbox.ErrEnvironmentGone)
	if got := classifyReconcileResult(wrapped); got != reconcileOutcomeMarkError {
		t.Errorf("classifyReconcileResult(wrapped ErrEnvironmentGone) = %v, want reconcileOutcomeMarkError", got)
	}
}

// TestClassifyReconcileResult_UnrelatedErrorMeansLeaveUnchanged covers the
// "leave it alone for a future retry" branch: a transient failure (a
// Docker/Kubernetes API hiccup, a slow image pull, the reconcileItemTimeout
// deadline itself) must never be misclassified as the unrecoverable case —
// doing so would flip a perfectly healthy environment to a stuck "error"
// status a human would have to manually clear, for a boot-time hiccup that
// coldStartEnvironment's own next attach would have self-healed anyway.
func TestClassifyReconcileResult_UnrelatedErrorMeansLeaveUnchanged(t *testing.T) {
	for name, err := range map[string]error{
		"plain error":             errors.New("connection reset"),
		"context deadline":        fmt.Errorf("sandbox/docker: start environment container env-1: %w", errors.New("context deadline exceeded")),
		"wrapped unrelated error": fmt.Errorf("sandbox/k8s: start environment: %w", errors.New("etcdserver: request timed out")),
	} {
		t.Run(name, func(t *testing.T) {
			if got := classifyReconcileResult(err); got != reconcileOutcomeLeaveUnchanged {
				t.Errorf("classifyReconcileResult(%v) = %v, want reconcileOutcomeLeaveUnchanged", err, got)
			}
		})
	}
}
