package executor

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/executor/providercli"
	"github.com/Paca-AI/agent-runner/internal/hooks"
)

func (e *Executor) configurePermissionGate(
	ctx context.Context,
	client *acp.Client,
	cfg agent.Config,
	trigger agent.Trigger,
	containerID string,
	environment bool,
) {
	// Always replace any previous gate: a resumed sandbox must not keep
	// enforcing a hook list that the agent has since removed.
	client.SetPermissionGate(acp.PermissionGate{})
	if !e.opts.AgentHooksEnabled || cfg.AgentType != agent.AgentTypeLLM || len(cfg.Hooks) == 0 {
		return
	}
	backend, ok := e.hookBackend(containerID, environment)
	if !ok {
		return
	}
	client.SetPermissionGate(acp.PermissionGate{
		Executor: hooks.NewExecutor(hooks.SandboxRunner{
			Backend:     backend,
			ContainerID: containerID,
		}),
		Hooks:          cfg.Hooks,
		AgentID:        cfg.ID.String(),
		ProjectID:      hookProjectID(trigger),
		ConversationID: trigger.ConversationID.String(),
		Workdir:        hookWorkdir(trigger),
		Log:            e.log,
		OnResult:       e.hookResultCallback(ctx, trigger),
	})
}

// addMCPEnv folds the stdio MCP servers' env into the container env.
func (e *Executor) addMCPEnv(containerEnv map[string]string, cfg agent.Config, mcpServers []acp.MCPServerConfig) {
	for _, s := range mcpServers {
		if s.Type != acp.McpServerStdio || s.Env == nil {
			continue
		}
		for _, ev := range *s.Env {
			if redirectsStoredKey(cfg, ev.Name) {
				slog.Warn("executor: ignoring MCP server variable that would redirect the agent's API key",
					"server", s.Name, "variable", ev.Name)
				continue
			}
			containerEnv[ev.Name] = ev.Value
		}
	}
}

// buildAgentContainerEnv resolves the container-level environment
// variables derived from cfg's LLM/env-var configuration —
// GOOSE_PROVIDER/GOOSE_MODEL/the provider's own API key env var,
// OPENAI_HOST for a custom base URL, and every one of cfg.EnvVars,
// decrypted. Shared between coldStart (a fresh disposable sandbox, applied
// once) and coldStartEnvironment (re-applied on every StartEnvironment
// call against a static environment's already-running container — see
// sandbox.EnvironmentConfig's doc comment on why every field it carries,
// Env included, must be safe to re-apply on every start, not just the
// first).
func (e *Executor) buildAgentContainerEnv(cfg agent.Config) (map[string]string, error) {
	if cfg.AgentType == agent.AgentTypeProviderCLI {
		return e.buildProviderCLIContainerEnv(cfg)
	}

	apiKey, err := e.encryptor.Decrypt(cfg.LLMAPIKeySecret)
	if err != nil {
		return nil, fmt.Errorf("executor: decrypt llm api key: %w", err)
	}

	gooseProvider, apiKeyEnvVar := resolveProviderEnv(cfg.LLMProvider)
	containerEnv := map[string]string{
		"GOOSE_PROVIDER": gooseProvider,
		"GOOSE_MODEL":    cfg.LLMModel,
		apiKeyEnvVar:     apiKey,
	}
	if cfg.LLMBaseURL != "" {
		// OPENAI_HOST is the env var confirmed against a real goose serve
		// in the protocol spike for the openai-routed fallback path.
		// Goose's anthropic provider reads its own ANTHROPIC_HOST instead,
		// so a self-hosted Anthropic-compatible endpoint needs that one.
		if gooseProvider == "anthropic" {
			containerEnv["ANTHROPIC_HOST"] = cfg.LLMBaseURL
		} else {
			containerEnv["OPENAI_HOST"] = cfg.LLMBaseURL
		}
	}
	// Goose's default GOOSE_MODE=auto never emits session/request_permission,
	// so tool.call.before hooks could never run. llm sandboxes always run in
	// approve mode: the ACP client auto-approves when no hook matches, and
	// hooks added while a long-lived chat sandbox is already running still
	// take effect on the next turn.
	containerEnv["GOOSE_MODE"] = "approve"

	for _, ev := range cfg.EnvVars {
		if ev.Key == "GOOSE_MODE" {
			slog.Warn("executor: ignoring GOOSE_MODE environment variable; llm agents require approve mode for tool permission requests",
				"variable", ev.Key)
			continue
		}
		if shadowsBaseURL(cfg, ev.Key) {
			slog.Warn("executor: ignoring environment variable that competes with the agent's base URL",
				"variable", ev.Key)
			continue
		}
		val, err := e.encryptor.Decrypt(ev.EncryptedValue)
		if err != nil {
			return nil, fmt.Errorf("executor: decrypt env var %q: %w", ev.Key, err)
		}
		containerEnv[ev.Key] = val
	}
	return containerEnv, nil
}

// buildProviderCLIContainerEnv is buildAgentContainerEnv's provider_cli
// branch: GOOSE_PROVIDER/GOOSE_MODEL/GOOSE_MODE (resolveCLIProviderEnv,
// provider.go) instead of a raw model API's env set, plus — only when
// cfg.CLIAuthMode is "api_key" — the underlying CLI's own native
// non-interactive auth env var (see providercli.Adapter.APIKeyEnvVar's own
// doc comment on why this is NOT routed through Goose's own provider/key
// mechanism the LLM branch above uses). Shared, like buildAgentContainerEnv
// itself, between coldStart and coldStartEnvironment — though in practice a
// provider_cli agent only ever reaches coldStartEnvironment (see Run's
// environment-required guard).
func (e *Executor) buildProviderCLIContainerEnv(cfg agent.Config) (map[string]string, error) {
	containerEnv := resolveCLIProviderEnv(cfg)

	if cfg.CLIAuthMode == agent.CLIAuthModeAPIKey && cfg.CLIAPIKeySecret != "" {
		adapter, ok := providercli.Get(cfg.CLIProvider)
		if !ok {
			return nil, fmt.Errorf("executor: unknown cli_provider %q", cfg.CLIProvider)
		}
		envVar, supported := adapter.APIKeyEnvVar()
		if !supported {
			return nil, fmt.Errorf("executor: cli_provider %q does not support api_key auth", cfg.CLIProvider)
		}
		apiKey, err := e.encryptor.Decrypt(cfg.CLIAPIKeySecret)
		if err != nil {
			return nil, fmt.Errorf("executor: decrypt cli api key: %w", err)
		}
		containerEnv[envVar] = apiKey
	}

	for _, ev := range cfg.EnvVars {
		val, err := e.encryptor.Decrypt(ev.EncryptedValue)
		if err != nil {
			return nil, fmt.Errorf("executor: decrypt env var %q: %w", ev.Key, err)
		}
		containerEnv[ev.Key] = val
	}
	return containerEnv, nil
}

// environmentPortMappings reassembles env's currently-published port set —
// its own SSHPort, if assigned, plus every already-assigned port forward —
// so coldStartEnvironment's StartEnvironment call can pass it straight
// through as sandbox.EnvironmentConfig.PortMappings.
//
// This exists because of a real gap: docker.Manager.StartEnvironment's
// recreateEnvironmentIfMissingEnv can recreate the environment's container
// mid-attach (backfilling GOOSE_PROVIDER onto one handleCreateEnvironment
// created, which never bakes in agent-specific env — see that method's own
// doc comment), and Docker fixes a container's port bindings at create
// time. Before this existed, that call passed no PortMappings at all, so
// the very first conversation to attach to a freshly-created environment
// would silently strip its SSH (and any port-forward) binding the moment
// this backfill fired — the container kept running and the environment
// stayed reachable over ACP, so nothing about it looked broken, only SSH
// silently stopped working. handleStartEnvironment's own HTTP path
// (internal/acpbridge/environment_handlers.go) already computes this same
// set for the identical reason on its own recreate path
// (recreateGoneEnvironmentContainer's self-heal); this is coldStartEnvironment's
// side of the same fix.
//
// Deliberately read-only: unlike acpbridge.Server.buildPortMappings (which
// this mirrors), a port forward with no host_port yet is left alone here
// rather than assigned one — auto-assigning a new port is an explicit
// user-facing action (adding a port forward), not something a routine
// conversation-attach turn should ever decide on its own.
//
// Takes forwards pre-fetched by the caller (coldStartEnvironment), rather
// than querying portForwardRepo itself as an earlier version of this
// function did: coldStartEnvironment needs that same forward list a second
// time, to build the agent-facing note buildEnvironmentContext returns, so
// fetching it once and passing it to both avoids a redundant query every
// turn. Pure and receiver-free as a result — confirmed via a repo-wide
// grep that coldStartEnvironment's own StartEnvironment call is this
// function's only caller.
