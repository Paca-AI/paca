package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Paca-AI/agent-runner/internal/acpbridge"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
	"github.com/Paca-AI/agent-runner/internal/secret"
)

// reconcileEnvironmentsOnStartup verifies at once — high enough that a
// large fleet of running environments finishes in a handful of rounds
// instead of one-at-a-time, low enough that a boot-time reconcile pass
// doesn't itself hammer the Docker/Kubernetes API or the Postgres pool.
const reconcileConcurrency = 5

// reconcileItemTimeout bounds how long reconcileOneEnvironment is allowed
// to spend on a single environment. Set comfortably above readyTimeout
// (sandbox.go, 120s) — the longest a legitimate self-heal's own
// WaitForReady poll can take — so a real recreate-and-wait is never cut
// short, while still guaranteeing that one hung Docker/Kubernetes API call
// can only ever stall its own reconcileConcurrency slot, never the whole
// startup reconciliation pass or (since this now runs in the background —
// see this file's own call site) the rest of the process.
const reconcileItemTimeout = 150 * time.Second

// reconcileEnvironmentsOnStartup verifies every environment the database
// believes is "running" still actually has a live backing container/Pod —
// the fix for a gap only agent-runner's own downtime can create. While
// it's up, Start/Stop/Delete are the only ways an environment's
// container/Pod goes away, and each already keeps status in sync (see
// docker.Manager.StopEnvironment/DeleteEnvironment's own not-found
// tolerance). But a user running `docker rm`/`kubectl delete` directly, a
// host reboot that clears containers, or `docker system prune` while
// agent-runner itself was stopped, leaves a "running" row with no way to
// notice until this runs — and until it does, the row's lie means
// services/api's own StartEnvironment short-circuits on "already running"
// without ever asking agent-runner, so the self-heal below never gets a
// chance to fire on its own.
//
// Launched via `go` from run(), deliberately NOT awaited before the HTTP
// server/consumer start accepting traffic: an earlier version of this ran
// synchronously and serially here, which meant the readinessProbe/
// livenessProbe endpoint (both hit /llm/models, served by the same HTTP
// server) and the Redis conversation-trigger consumer stayed down for the
// entire pass — a single slow or hung environment (a real possibility;
// see reconcileItemTimeout above) could run past the Helm chart's
// livenessProbe failure threshold and get this process killed and
// restarted mid-reconcile, indefinitely. Running it in the background
// instead means a slow reconcile only delays that one environment's own
// self-heal, never the rest of the fleet's conversation traffic — an
// acceptable trade because coldStartEnvironment's own attach path already
// calls StartEnvironment unconditionally on every turn regardless of
// whether this startup pass ever got to that environment; this function is
// a proactive optimization on top of that existing guarantee, not the only
// thing standing between a stale row and a working attach.
//
// Reuses acpbridge.Server.StartEnvironmentByID (the same method
// ExecuteStartEnvironment calls), so a self-heal here gets the
// exact same port-mapping/SSH-key re-bootstrap treatment a normal
// user-triggered Start does, and it's safe to call unconditionally for the
// same reason a plain StartEnvironment call always is (see that method's
// own doc comment on both backends): an environment that's still
// genuinely fine comes back with no meaningful change, just a slightly
// slower boot.
func reconcileEnvironmentsOnStartup(
	ctx context.Context,
	envRepo *postgres.EnvironmentRepository,
	encryptor *secret.Encryptor,
	acpServer *acpbridge.Server,
	mcpDevSourceDir string,
	log *slog.Logger,
) {
	envs, err := envRepo.ListRunningEnvironments(ctx)
	if err != nil {
		log.Warn("agent-runner: failed to list running environments for startup reconciliation", "error", err)
		return
	}
	if len(envs) == 0 {
		return
	}
	log.Info("agent-runner: reconciling running environments against their backing containers/Pods",
		"count", len(envs), "concurrency", reconcileConcurrency)

	sem := make(chan struct{}, reconcileConcurrency)
	var wg sync.WaitGroup
	// Labeled so the <-ctx.Done() case below can actually stop the
	// dispatch loop: a bare `break` inside a select only exits that
	// select, falling straight through to launching the goroutine anyway
	// — this label is what makes shutdown during dispatch actually skip
	// every environment that hadn't started reconciling yet, rather than
	// racing to hand all of them a semaphore slot first.
dispatch:
	for _, env := range envs {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break dispatch
		}
		wg.Add(1)
		go func(env *postgres.Environment) {
			defer wg.Done()
			defer func() { <-sem }()
			itemCtx, cancel := context.WithTimeout(ctx, reconcileItemTimeout)
			defer cancel()
			reconcileOneEnvironment(itemCtx, envRepo, encryptor, acpServer, mcpDevSourceDir, env, log)
		}(env)
	}
	wg.Wait()
	log.Info("agent-runner: finished startup reconciliation of running environments")
}
