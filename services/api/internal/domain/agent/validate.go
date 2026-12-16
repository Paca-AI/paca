package agentdom

import (
	"regexp"
	"strings"
)

// ValidateSkillName rejects a skill name that would let the on-disk skills
// folder escape its directory (the agent-runner skills tar and the
// provider_cli `.claude/skills` writer both rely on this) or that collides
// with a name the runtime assigns itself.
func ValidateSkillName(name string) error {
	if IsReservedSkillName(name) {
		return ErrSkillNameReserved
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		return ErrSkillNameInvalid
	}
	return nil
}

// envVarKeyPattern matches valid shell environment variable names.
var envVarKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// reservedEnvVarKeys are names the sandbox container already sets for its own
// operation (git identity, MCP wiring, secrets). User-supplied variables may
// not use these names, so a misconfigured agent can never shadow them.
// Keep in sync with services/ai-agent/src/agent/docker_workspace.py and
// services/ai-agent/src/agent/builder.py.
var reservedEnvVarKeys = map[string]bool{
	"OH_SECRET_KEY":             true,
	"OPENHANDS_SUPPRESS_BANNER": true,
	"GIT_AUTHOR_NAME":           true,
	"GIT_AUTHOR_EMAIL":          true,
	"GIT_COMMITTER_NAME":        true,
	"GIT_COMMITTER_EMAIL":       true,
	"OH_EXTRA_PYTHON_PATH":      true,
}

// ValidateEnvVarKey checks that key is a well-formed, non-reserved shell
// environment variable name. The reserved-name check is case-insensitive so
// a lookalike like "oh_secret_key" can't sit alongside the real uppercase
// infra variable and confuse anyone inspecting the container's environment.
func ValidateEnvVarKey(key string) error {
	if !envVarKeyPattern.MatchString(key) {
		return ErrEnvVarKeyInvalid
	}
	upperKey := strings.ToUpper(key)
	if reservedEnvVarKeys[upperKey] || strings.HasPrefix(upperKey, "PACA_") {
		return ErrEnvVarKeyReserved
	}
	return nil
}

// RequiresSerialDispatch reports whether agent's conversations must never run
// concurrently (limit forced to 1). Two turns at once would write into the
// same shared working directory:
//
//   - ACP agents always run against the user's own local checkout through
//     apps/acp-bridge, whose session model rejects a second concurrent turn
//     on the same session key rather than queueing it.
//   - Any agent (LLM or provider_cli) attached to a static
//     DefaultEnvironmentID shares that environment's filesystem across
//     conversations, unlike the per-conversation ephemeral sandbox (see
//     https://github.com/Paca-AI/paca/issues/462). provider_cli agents always
//     require one, so they always land here.
//
// Enforced at write time by ValidateParallelismLimit and again at dispatch
// time by the service's effectiveParallelismLimit, which also covers rows
// that predate the validation.
func RequiresSerialDispatch(agent *Agent) bool {
	return agent.AgentType == AgentTypeACP || agent.DefaultEnvironmentID != nil
}

// ValidateParallelismLimit rejects a ParallelismLimit above 1 on an agent that
// needs serial dispatch. Called wherever an agent is created or updated.
func ValidateParallelismLimit(a *Agent) error {
	if a.ParallelismLimit > 1 && RequiresSerialDispatch(a) {
		return ErrParallelismLimitRequiresIsolatedSandbox
	}
	return nil
}
