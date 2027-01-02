package executor

import (
	"context"
	"fmt"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
)

// coldStartEnvironment attaches trigger to trigger.EnvironmentID's already-
// created static environment instead of spinning up a fresh disposable
// sandbox — the environment counterpart to coldStart. ctx bounds
// StartEnvironment (unaffected by the turn timeout); turnCtx bounds
// Initialize/NewSession, same as coldStart.
//
// Unlike coldStart, this never creates anything — CreateEnvironment runs
// exactly once per environment, ever, driven explicitly by a user action
// via services/api's internal HTTP call into
// internal/acpbridge/environment_handlers.go, never lazily from a
// conversation attach. This only starts (idempotently) an environment that
// already exists, and attaches a fresh ACP session at trigger.Workdir
// instead of the ephemeral sandboxWorkdir constant.
//
// File-skills ARE delivered here, unlike an earlier version of this
// function — but targeted at sandboxWorkdir (the container's actual
// $HOME), not trigger.Workdir: Goose's skill loader has a home-rooted
// global lookup (~/.agents/skills) alongside its cwd-relative one (see
// skills.go's skillsRelDir doc comment), and trigger.Workdir is inside a
// folder's own git checkout for an environment — writing agent-runner-
// managed files there risks an accidental commit or a collision with the
// repo's own content, which sandboxWorkdir sidesteps entirely since it's
// never part of any checkout.
//
// .goosehints is NOT delivered here, and can't be via the same trick:
// unlike skills, Goose reads .goosehints from cwd only, with no home-rooted
// fallback (see hints.go's own doc comment) — so writing it would mean
// writing into trigger.Workdir, the exact git-checkout collision problem
// above. That still means an environment-backed conversation's agent never
// gets its own system prompt or the bootstrapInstruction nudge to call
// load_skill(paca) first — a real, still-open gap, not an oversight (see
// docs/ai-agent/environment-management.md's Phase 1 scope). What it DOES
// get now, via a completely different channel: buildEnvironmentContext's
// "## Static Environment" note (persistent-environment framing plus the
// current port-forward list), prepended onto buildInitialMessage's own
// per-turn message in Run (see that function's trigger.EnvironmentID != nil
// case) rather than written to any file — that content is never part of
// the sandbox's filesystem at all, so it never runs into the
// cwd/git-checkout problem above.
func (e *Executor) coldStartEnvironment(ctx context.Context, turnCtx context.Context, cfg agent.Config, trigger agent.Trigger) (*acp.Client, string, string, string, bool, error) {
	if e.envRepo == nil {
		return nil, "", "", "", false, fmt.Errorf("executor: no environment repository configured")
	}
	if trigger.EnvironmentID == nil {
		return nil, "", "", "", false, fmt.Errorf("executor: coldStartEnvironment called without an environment_id")
	}
	if trigger.Workdir == nil || *trigger.Workdir == "" {
		return nil, "", "", "", false, fmt.Errorf("executor: environment %s attach requires a workdir", *trigger.EnvironmentID)
	}
	environmentID := *trigger.EnvironmentID

	env, err := e.envRepo.FindEnvironmentByID(ctx, environmentID)
	if err != nil {
		return nil, "", "", "", false, fmt.Errorf("executor: find environment %s: %w", environmentID, err)
	}
	// No lazy creation here — see the doc comment above. A never-created
	// (BackendRef nil) or explicitly broken (error/deleting) environment
	// fails this turn clearly rather than silently doing nothing useful.
	// "stopping" is included too, distinctly from those: it means the idle
	// reaper (cmd/agent-runner/main.go's reapOneIdleEnvironment) has
	// already claimed this environment and is actively stopping its
	// container/Pod right now — starting it back up concurrently would
	// race that stop rather than cleanly losing to it. Failing this turn
	// is safe and retryable: the reaper's own stop finishes in well under
	// a turn's timeout, and the next attach attempt (this turn's own retry,
	// or simply the user's next message) finds status "stopped" instead
	// and proceeds normally.
	if !environmentReadyToStart(env) {
		return nil, "", "", "", false, fmt.Errorf("executor: environment is not ready (environment_id=%s, status=%s)", environmentID, env.Status)
	}

	// Fetched once, here, and reused below for both StartEnvironment's own
	// PortMappings and the agent-facing "## Static Environment" note
	// buildEnvironmentContext builds from this same snapshot — nothing
	// between here and this turn's Prompt call mutates port forward rows
	// or ports_pending_restart (only an explicit user action via
	// services/api does), so one fetch safely serves both instead of the
	// two separate queries an earlier version of this code ran. Nil-safe
	// and logged-not-fatal on error, same as environmentPortMappings
	// handled this same query itself before this existed: a port-forward
	// listing failure shouldn't fail the whole turn, only degrade
	// PortMappings to SSH-only and the note to its own honest
	// forwardsUnknown case rather than the "no forwards configured" one
	// (see buildEnvironmentContext's own doc comment for why those two
	// must stay distinguishable).
	var forwards []*postgres.PortForward
	forwardsUnknown := false
	if e.portForwardRepo != nil {
		forwards, err = e.portForwardRepo.ListForEnvironment(ctx, environmentID)
		if err != nil {
			e.log.Warn("executor: failed to list port forwards for environment attach",
				"environment_id", environmentID, "error", err)
			forwardsUnknown = true
		}
	}
	envNote := buildEnvironmentContext(forwards, e.opts.PortForwardHost, env.PortsPendingRestart, forwardsUnknown)

	secretKey, err := e.encryptor.Decrypt(env.SecretKeyEncrypted)
	if err != nil {
		return nil, "", "", "", false, fmt.Errorf("executor: decrypt environment %s secret key: %w", environmentID, err)
	}

	containerEnv, err := e.buildAgentContainerEnv(cfg)
	if err != nil {
		return nil, "", "", "", false, err
	}

	// See environmentGooseDataDir's own doc comment. Set unconditionally
	// (not just on first create) so ensureEnvironmentInfraEnv's
	// pacaInfraEnvKeys staleness check (docker/k8s sandbox packages) can
	// detect a container created before this existed and recreate it once
	// to backfill this, the same way it already does for
	// PACA_API_KEY/PACA_WORKDIR/etc.
	containerEnv["GOOSE_PATH_ROOT"] = environmentGooseDataDir

	// Git identity has no dedicated EnvironmentConfig field (unlike
	// sandbox.Config.GitCommitterName/Email) — folded into the generic Env
	// map instead, under the exact same GIT_AUTHOR_*/GIT_COMMITTER_* names
	// both docker.Manager and k8s.Manager already set from those dedicated
	// fields for an ephemeral sandbox (see internal/sandbox/docker/manager.go),
	// so a static environment's container ends up with the same git
	// identity an ephemeral one would have gotten.
	gitName := cfg.GitCommitterName
	if gitName == "" {
		gitName = "paca-agent"
	}
	gitEmail := cfg.GitCommitterEmail
	if gitEmail == "" {
		gitEmail = "280579135+paca-agent@users.noreply.github.com"
	}
	containerEnv["GIT_AUTHOR_NAME"] = gitName
	containerEnv["GIT_AUTHOR_EMAIL"] = gitEmail
	containerEnv["GIT_COMMITTER_NAME"] = gitName
	containerEnv["GIT_COMMITTER_EMAIL"] = gitEmail

	mcpServers := e.buildMCPServers(trigger, cfg)
	e.addMCPEnv(containerEnv, cfg, mcpServers)

	image := ""
	if env.Image != nil {
		image = *env.Image
	}

	return e.finishColdStartEnvironment(ctx, turnCtx, cfg, trigger, environmentID, env, forwards, secretKey, containerEnv, mcpServers, image, envNote)
}
