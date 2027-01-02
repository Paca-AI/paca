package executor

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

func (e *Executor) finishColdStartEnvironment(ctx context.Context, turnCtx context.Context, cfg agent.Config, trigger agent.Trigger, environmentID uuid.UUID, env *postgres.Environment, forwards []*postgres.PortForward, secretKey string, containerEnv map[string]string, mcpServers []acp.MCPServerConfig, image string, envNote string) (*acp.Client, string, string, string, bool, error) {

	// Held across the StartEnvironment call below — blocking, not
	// TryLockEnvironmentForStart's non-blocking sibling, since a
	// conversation attach has no "skip it, a later pass will retry" option
	// the way cmd/agent-runner/main.go's boot reconciler does: this turn
	// needs an actual client/session back. This is what keeps a concurrent
	// boot-time reconcile pass (or a concurrent HTTP-triggered Start, which
	// acquires this exact same lock — see handleStartEnvironment's own doc
	// comment) from racing this attach's own self-heal attempt: both
	// backends give a self-heal's ContainerCreate/Deployment-Create a
	// deterministic, environment-derived name, so two callers racing to
	// recreate the same gone container/Deployment would otherwise have the
	// loser fail on a name conflict — which, unhandled below, would
	// needlessly fail this turn and flip an environment the winner was
	// simultaneously fixing to a stuck "error" status.
	release, err := e.envRepo.LockEnvironmentForStart(ctx, environmentID)
	if err != nil {
		return nil, "", "", "", false, fmt.Errorf("executor: acquire start lock for environment %s: %w", environmentID, err)
	}
	defer release()

	// Re-read env now that the lock is actually held: the snapshot taken
	// above, before the lock, can be stale by the time we get here — a
	// concurrent self-heal (the boot reconciler, or a sibling attach/
	// HTTP-start that won this same lock first) can have already persisted
	// a new BackendRef via ClaimEnvironmentRunning while this call was
	// waiting to acquire it. On docker specifically, BackendRef is a
	// container ID that changes on every self-heal recreate (unlike k8s,
	// where it's the deterministic Deployment name and so never goes
	// stale this way) — using the stale ID below would make
	// StartEnvironment's own ContainerStart fail not-found, walk into the
	// gone-container self-heal branch a second time, and collide on the
	// exact deterministic container name the winner already claimed (see
	// docker.Manager.recreateGoneEnvironmentContainer's own doc comment),
	// failing this turn and writing the environment to a stuck "error"
	// status — precisely the outcome this lock exists to prevent. Also
	// re-runs the not-ready gate: env.Status can equally have moved to
	// "error"/"deleting"/"stopping" in that same window (an idle-reaper
	// stop racing this attach, say), and proceeding on a stale "it looked
	// fine a moment ago" would be just as wrong for status as for
	// BackendRef.
	currentEnv, err := e.envRepo.FindEnvironmentByID(ctx, environmentID)
	if err != nil {
		return nil, "", "", "", false, fmt.Errorf("executor: re-check environment %s after acquiring start lock: %w", environmentID, err)
	}
	if !environmentReadyToStart(currentEnv) {
		return nil, "", "", "", false, fmt.Errorf("executor: environment is not ready (environment_id=%s, status=%s)", environmentID, currentEnv.Status)
	}

	// Always calls StartEnvironment, even if env.Status already says
	// "running" — deliberate, not a bug: it's the only way to get a
	// guaranteed-fresh, reachable BaseURL back (never persisted — see
	// sandbox.EnvironmentHandle's doc comment), and it self-heals a stale
	// "running" DB status if the container died externally. Both backend
	// implementations tolerate this (idempotent start) — see
	// docs/ai-agent/environment-management.md's "Conversation attach path".
	// The model key's env var NAME varies by provider, so a backend cannot
	// infer it from Env alone — see EnvironmentConfig.LLMKeyEnvVar.
	keyEnvVar := ""
	if cfg.AgentType != agent.AgentTypeProviderCLI {
		_, keyEnvVar = resolveProviderEnv(cfg.LLMProvider)
	}
	handle, err := e.sandboxMgr.StartEnvironment(ctx, *currentEnv.BackendRef, sandbox.EnvironmentConfig{
		EnvironmentID:   environmentID.String(),
		Image:           image,
		Env:             containerEnv,
		LLMKeyEnvVar:    keyEnvVar,
		CPULimit:        currentEnv.CPULimit,
		MemoryLimit:     currentEnv.MemoryLimit,
		DiskLimitGB:     currentEnv.DiskLimitGB,
		DockerEnabled:   currentEnv.DockerEnabled,
		SecretKey:       secretKey,
		PortMappings:    environmentPortMappings(currentEnv, forwards),
		MCPDevSourceDir: e.opts.MCPDevSourceDir,
	})
	if err != nil {
		errMsg := err.Error()
		if updErr := e.envRepo.UpdateEnvironmentStatus(context.WithoutCancel(ctx), environmentID, "error", nil, &errMsg); updErr != nil {
			e.log.Warn("executor: failed to record environment error status",
				"environment_id", environmentID, "error", updErr)
		}
		return nil, "", "", "", false, sandboxStartError{fmt.Errorf("executor: start environment %s: %w", environmentID, err)}
	}

	// handle.BackendRef only differs from *env.BackendRef when the docker
	// backend had to recreate a container removed outside of Paca (see
	// docker.Manager.recreateGoneEnvironmentContainer's doc comment) — pass
	// it through non-nil so the COALESCE below persists the new value; nil
	// (leave backend_ref as-is) on the ordinary path where nothing changed.
	var newBackendRef *string
	if handle.BackendRef != "" && handle.BackendRef != *currentEnv.BackendRef {
		newBackendRef = &handle.BackendRef
	}
	// ClaimEnvironmentRunning, not a plain UpdateEnvironmentStatus: the
	// initial status check above already closed the common case, but the
	// reaper could still have claimed this environment "stopping" (or an
	// explicit delete could have started) in the gap between that check
	// and StartEnvironment returning just above — an unconditional write
	// here would silently stomp that back to "running" even though the
	// container may already be stopped. A lost race just leaves status as
	// whatever the reaper/delete set it to; ACP itself already succeeded
	// above regardless, so this turn still completes normally.
	if won, err := e.envRepo.ClaimEnvironmentRunning(ctx, environmentID, newBackendRef); err != nil {
		e.log.Warn("executor: failed to record environment running status",
			"environment_id", environmentID, "error", err)
	} else if !won {
		e.log.Warn("executor: environment was claimed stopping/deleting concurrently with this attach — leaving its status as-is",
			"environment_id", environmentID)
	}
	if err := e.envRepo.TouchEnvironment(ctx, environmentID); err != nil {
		e.log.Warn("executor: failed to touch environment", "environment_id", environmentID, "error", err)
	}

	if cfg.AgentType == agent.AgentTypeProviderCLI {
		// Goose ignores its own extension/skill config entirely once a CLI
		// provider is active (see internal/executor/providercli's package
		// doc comment) — writing .agents/skills here would be a harmless
		// but pointless no-op, so this branch replaces it with a sync into
		// the underlying CLI's own config files instead. Same "before
		// Initialize" timing as the llm-type skills write below, for
		// consistency with every other pre-session sandbox-preparation
		// step in this function, even though the underlying CLI actually
		// reads its config lazily on invocation (each turn, when Goose
		// shells out to it) rather than at goose serve startup.
		if err := e.syncProviderCLIConfig(ctx, handle.BackendRef, cfg, trigger); err != nil {
			return nil, "", "", "", false, fmt.Errorf("executor: sync provider-cli config (environment %s): %w", environmentID, err)
		}
	} else {
		// Written before Initialize/NewSession, same ordering and reasoning
		// coldStart uses for its own skills tar (see that function's comment):
		// Goose's skills platform extension discovers SKILL.md files from disk,
		// so they must exist before anything that might read them. Targets
		// sandboxWorkdir, not trigger.Workdir — see this function's own doc
		// comment for why.
		fileSkills := prepareFileSkills(cfg.Skills)
		skillsTar, err := buildSkillsTar(fileSkills)
		if err != nil {
			return nil, "", "", "", false, fmt.Errorf("executor: build skills tar: %w", err)
		}
		if skillsTar != nil {
			if err := e.sandboxMgr.CopyToEnvironment(ctx, handle.BackendRef, sandboxWorkdir, skillsTar); err != nil {
				return nil, "", "", "", false, fmt.Errorf("executor: write skills to environment %s: %w", environmentID, err)
			}
		}
	}

	client := acp.NewClient(handle.BaseURL, secretKey, nil)
	e.configurePermissionGate(turnCtx, client, cfg, trigger, handle.BackendRef, true)
	if err := client.Initialize(turnCtx); err != nil {
		return nil, "", "", "", false, fmt.Errorf("executor: acp initialize (environment %s): %w", environmentID, err)
	}

	sessionID, created, err := e.attachEnvironmentSession(turnCtx, client, trigger.ConversationID, *trigger.Workdir, mcpServers)
	if err != nil {
		// Same reasoning as coldStart's matching branch: Initialize above
		// already started client's connection-scoped SSE reader goroutine,
		// so it must be closed here rather than dropped.
		client.Close()
		return nil, "", "", "", false, fmt.Errorf("executor: acp session attach (environment %s): %w", environmentID, err)
	}

	return client, sessionID, handle.BackendRef, envNote, created, nil
}
