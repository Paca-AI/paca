package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

// been "running" longer than their own idle_timeout_minutes with no
// activity — the DB-backed counterpart to reapIdleChatSandboxes above (see
// docs/ai-agent/environment-management.md's "Idle-suspend" section).
// DB-backed rather than in-memory specifically so this is safe if
// agent-runner ever runs more than one replica: ClaimEnvironmentStatus's
// atomic status-guarded UPDATE means at most one replica's reaper actually
// stops any given environment, even if more than one observes it as idle
// in the same tick. Runs until ctx is done.
func reapIdleEnvironments(
	ctx context.Context,
	envRepo *postgres.EnvironmentRepository,
	sandboxMgr sandbox.FullBackend,
	log *slog.Logger,
) {
	ticker := time.NewTicker(environmentReaperInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			envs, err := envRepo.ListIdleRunningEnvironments(ctx)
			if err != nil {
				log.Warn("agent-runner: failed to list idle environments", "error", err)
				continue
			}
			for _, env := range envs {
				reapOneIdleEnvironment(ctx, envRepo, sandboxMgr, env, log)
			}
		}
	}
}

// reapOneIdleEnvironment claims env for stopping (skipping it if another
// replica already won the race), stops its backing container/Pod, and
// records the outcome — "stopped" on success, "error" (with the failure
// message, never left stuck in "stopping") otherwise. Nothing further to
// clean up: stopping the container/Pod already stops whatever was
// publishing its ports (see handleStopEnvironment's own doc comment in
// environment_handlers.go — this reaper stops environments directly via
// sandboxMgr, bypassing that HTTP handler entirely, but there's no
// handler-side cleanup step left to duplicate here anymore).
//
// Checks for a live SSH session before actually stopping anything — see
// sandbox.EnvironmentHasActiveSSHSession's own doc comment for why
// last_active_at alone can't be trusted here: real SSH access never
// touches it at all, so an environment can look idle by that column while
// a user is, at this exact moment, typing in a real terminal over it. If
// one is found, this un-claims back to "running" and touches
// last_active_at (so the next tick's ListIdleRunningEnvironments query
// won't immediately re-flag it) instead of stopping — the session itself
// is what keeps the environment alive for as long as it stays open, the
// same way a conversation turn or the browser terminal already do.
func reapOneIdleEnvironment(
	ctx context.Context,
	envRepo *postgres.EnvironmentRepository,
	sandboxMgr sandbox.FullBackend,
	env *postgres.Environment,
	log *slog.Logger,
) {
	won, err := envRepo.ClaimEnvironmentStatus(ctx, env.ID, "running", "stopping")
	if err != nil {
		log.Warn("agent-runner: failed to claim idle environment for stop", "environment_id", env.ID, "error", err)
		return
	}
	if !won {
		// Another agent-runner replica's reaper claimed it first this tick
		// — nothing further to do here.
		return
	}
	if env.BackendRef == nil || *env.BackendRef == "" {
		log.Warn("agent-runner: idle environment claimed for stop has no backend_ref", "environment_id", env.ID)
		errMsg := "idle reaper: environment claimed for stop but has no backend_ref"
		if updErr := envRepo.UpdateEnvironmentStatus(ctx, env.ID, "error", nil, &errMsg); updErr != nil {
			log.Warn("agent-runner: failed to record environment error status", "environment_id", env.ID, "error", updErr)
		}
		return
	}

	if active, err := sandbox.EnvironmentHasActiveSSHSession(ctx, sandboxMgr, *env.BackendRef); err != nil {
		// Best-effort: can't tell either way (e.g. the container briefly
		// unreachable) — fall through and reap as already decided, rather
		// than let a transient check failure pin an environment "running"
		// forever.
		log.Warn("agent-runner: failed to check for active ssh sessions before reaping", "environment_id", env.ID, "error", err)
	} else if active {
		log.Info("agent-runner: skipping idle reap — an ssh session is still open", "environment_id", env.ID)
		if err := envRepo.UpdateEnvironmentStatus(ctx, env.ID, "running", nil, nil); err != nil {
			log.Warn("agent-runner: failed to un-claim environment kept alive by an ssh session", "environment_id", env.ID, "error", err)
		}
		if err := envRepo.TouchEnvironment(ctx, env.ID); err != nil {
			log.Warn("agent-runner: failed to touch environment kept alive by an ssh session", "environment_id", env.ID, "error", err)
		}
		return
	}

	log.Info("agent-runner: reaping idle environment", "environment_id", env.ID)
	if err := sandboxMgr.StopEnvironment(ctx, *env.BackendRef); err != nil {
		log.Warn("agent-runner: failed to stop idle environment", "environment_id", env.ID, "error", err)
		errMsg := err.Error()
		if updErr := envRepo.UpdateEnvironmentStatus(ctx, env.ID, "error", nil, &errMsg); updErr != nil {
			log.Warn("agent-runner: failed to record environment stop error", "environment_id", env.ID, "error", updErr)
		}
		return
	}
	if err := envRepo.UpdateEnvironmentStatus(ctx, env.ID, "stopped", nil, nil); err != nil {
		log.Warn("agent-runner: failed to record stopped status for idle environment", "environment_id", env.ID, "error", err)
	}
}
