// Package provider resolves an ACP agent's provider id (as sent by Paca in
// a start_turn message) into the subprocess command to launch and, where
// applicable, the session mode that disables interactive permission
// prompts. Mirrors the old Python bridge's resolve_acp_command, whose
// built-in provider data came from the OpenHands SDK's own acp_providers
// registry (openhands/sdk/settings/acp_providers.py
// — kept only as a historical reference now that this package is the
// source of truth).
package provider

import (
	"fmt"
	"slices"
)

// info is one built-in provider's static metadata.
type info struct {
	// defaultCommand is the subprocess argv used when the caller doesn't
	// (or, for a named built-in, can't) supply its own — see ResolveCommand.
	defaultCommand []string
	// permissionMode is the ACP session mode id that suppresses interactive
	// permission prompts for this provider, requested via session/set_mode
	// right after session/new — best-effort, only sent if the session
	// actually offers it (see acpclient.SessionModeState.Offers). Empty
	// string means this provider has no known bypass mode; the daemon
	// falls back to auto-approving each session/request_permission
	// individually (which happens unconditionally regardless of mode, so
	// nothing hangs either way).
	permissionMode string
	// askMode is the session mode that asks a person before the agent edits a
	// file or runs a command. Empty when unknown.
	askMode string
	// unaskedModes are the session modes, besides permissionMode, that the
	// agent picks by itself and that do either without asking.
	unaskedModes []string
	// askEnv is added to the environment of an agent that has to be told at
	// startup to ask before it acts.
	askEnv []string
}

// registry mirrors ACP_PROVIDERS in the OpenHands SDK reference
// (openhands/sdk/settings/acp_providers.py) for
// the three built-ins, plus "opencode" (`opencode acp`, same plain-subprocess
// shape as goose) and "goose" — not an OpenHands built-in; the old
// Python bridge added it as a local override since `goose acp` already
// speaks ACP correctly as a plain subprocess with nothing provider-specific
// left for a registry entry to add beyond the launch command itself.
//
// The npm package versions pinned here will drift over time (upstream ACP
// adapters release independently of this repo) and need occasional manual
// bumps — the same maintenance burden OpenHands carried for these same
// pins.
var registry = map[string]info{
	"claude-code": {
		defaultCommand: []string{"npx", "-y", "@agentclientprotocol/claude-agent-acp@0.107.0"},
		permissionMode: "bypassPermissions",
		askMode:        "default",
	},
	"codex": {
		defaultCommand: []string{"npx", "-y", "@agentclientprotocol/codex-acp@1.1.2"},
		permissionMode: "agent-full-access",
		askMode:        "read-only",
		// The default. It asks only to leave the workspace or use the network.
		unaskedModes: []string{"agent"},
	},
	"gemini-cli": {
		defaultCommand: []string{"npx", "-y", "@google/gemini-cli@0.46.0", "--acp"},
		permissionMode: "default",
	},
	"goose": {
		defaultCommand: []string{"goose", "acp"},
		askEnv:         []string{"GOOSE_MODE=approve"},
	},
	"opencode": {
		defaultCommand: []string{"opencode", "acp"},
	},
}

// ResolveCommand returns the subprocess argv to launch for acpProvider,
// mirroring the old bridge's resolve_acp_command precedence exactly:
//   - a named built-in's default command always wins, even over an
//     explicitly supplied one (a named provider is a promise about which
//     CLI is running; only "custom" lets the caller override that)
//   - "custom" (or any provider not in the registry) requires an explicit
//     command and returns it verbatim
//   - an empty/unset acpProvider with no explicit command is an error
func ResolveCommand(acpProvider string, explicit []string) ([]string, error) {
	if p, ok := registry[acpProvider]; ok {
		return append([]string(nil), p.defaultCommand...), nil
	}
	if len(explicit) == 0 {
		return nil, fmt.Errorf("no default command for acp_provider=%q; a custom acp_command is required", acpProvider)
	}
	return explicit, nil
}

// ModelEnv returns the KEY=VALUE environment entries that make acpProvider's
// agent run model, or nil if the provider has no such mechanism. The Claude
// adapter only accepts models from its own list through ACP, but the Claude
// CLI underneath takes any model name from ANTHROPIC_MODEL — which is what a
// custom ANTHROPIC_BASE_URL endpoint needs — and it outranks the model in the
// user's ~/.claude/settings.json.
func ModelEnv(acpProvider, model string) []string {
	if acpProvider == "claude-code" && model != "" {
		return []string{"ANTHROPIC_MODEL=" + model}
	}
	return nil
}

// PermissionMode returns the session mode id that suppresses interactive
// permission prompts for acpProvider, or "" if none is known — callers
// should treat "" as "don't bother calling session/set_mode" rather than an
// error; auto-approving session/request_permission covers the same need
// regardless.
func PermissionMode(acpProvider string) string {
	return registry[acpProvider].permissionMode
}

// AskMode returns the session mode in which acpProvider's agent asks before it
// acts, or "" if none is known.
func AskMode(acpProvider string) string {
	return registry[acpProvider].askMode
}

// ActsUnasked reports whether acpProvider's agent acts without asking in mode
// although its user did not choose that.
func ActsUnasked(acpProvider, mode string) bool {
	p := registry[acpProvider]
	return p.askMode != "" && (mode == p.permissionMode || slices.Contains(p.unaskedModes, mode))
}

// AskEnv returns the KEY=VALUE environment entries that make acpProvider's
// agent ask before it acts, or nil if it needs none.
func AskEnv(acpProvider string) []string {
	return registry[acpProvider].askEnv
}
