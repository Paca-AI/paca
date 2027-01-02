package executor

import (
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

func environmentPortMappings(env *postgres.Environment, forwards []*postgres.PortForward) []sandbox.PortMapping {
	var mappings []sandbox.PortMapping
	if env.SSHPort != nil {
		mappings = append(mappings, sandbox.PortMapping{ContainerPort: sandbox.EnvironmentSSHPort, HostPort: *env.SSHPort})
	}
	for _, pf := range forwards {
		if pf.HostPort == nil {
			continue
		}
		mappings = append(mappings, sandbox.PortMapping{ContainerPort: pf.ContainerPort, HostPort: *pf.HostPort})
	}
	return mappings
}

// environmentReadyToStart reports whether env's current row state allows
// starting/attaching to it — see coldStartEnvironment's own comment below
// (its first check of this) for why each excluded status is excluded.
// Factored out so coldStartEnvironment can run the exact same check twice
// without the two copies drifting apart: once immediately (a clearly-
// broken environment fails fast, before decrypting secrets or listing port
// forwards for nothing), and again right after LockEnvironmentForStart is
// acquired, against a freshly-re-read env — see that second call site's
// own comment for why the first check alone isn't enough.
func environmentReadyToStart(env *postgres.Environment) bool {
	return env.BackendRef != nil && *env.BackendRef != "" &&
		env.Status != "error" && env.Status != "deleting" && env.Status != "stopping"
}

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
