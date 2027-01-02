package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Paca-AI/agent-runner/internal/imageref"
)

// Load reads Settings from the environment, applying defaults where the
// environment doesn't set a value.
func Load() (Settings, error) {
	s := Settings{
		DatabaseURL:                     os.Getenv("DATABASE_URL"),
		ValkeyURL:                       os.Getenv("VALKEY_URL"),
		EncryptionKey:                   os.Getenv("ENCRYPTION_KEY"),
		AgentServerImage:                os.Getenv("AGENT_SERVER_IMAGE"),
		PacaAPIURL:                      os.Getenv("PACA_API_URL"),
		PacaGatewayURL:                  os.Getenv("PACA_GATEWAY_URL"),
		SandboxNetwork:                  os.Getenv("SANDBOX_NETWORK"),
		PortPoolStart:                   envInt("PORT_POOL_START", 10000),
		PortPoolSize:                    envInt("PORT_POOL_SIZE", 100),
		WorkerConcurrency:               envInt("WORKER_CONCURRENCY", 5),
		EnvironmentProvisionConcurrency: envInt("ENVIRONMENT_PROVISION_CONCURRENCY", 5),
		ChatSandboxIdleTimeout:          time.Duration(envInt("CHAT_SANDBOX_IDLE_TIMEOUT_MINUTES", 3)) * time.Minute,
		HTTPAddr:                        envOr("HTTP_ADDR", ":8080"),
		InternalAPIKey:                  os.Getenv("INTERNAL_API_KEY"),
		LLMModelsPath:                   envOr("LLM_MODELS_PATH", "./data/llm_models.json"),
		MCPDevSourceDir:                 os.Getenv("PACA_MCP_DEV_SOURCE_DIR"),
		SandboxBackend:                  envOr("SANDBOX_BACKEND", "docker"),
		SandboxNamespace:                envOr("SANDBOX_NAMESPACE", inClusterNamespace()),
		SandboxCPULimit:                 os.Getenv("SANDBOX_CPU_LIMIT"),
		SandboxMemoryLimit:              os.Getenv("SANDBOX_MEMORY_LIMIT"),
		SandboxEnvironmentsStorageClass: os.Getenv("SANDBOX_ENVIRONMENTS_STORAGE_CLASS"),
		SandboxDockerInSandbox:          envBool("SANDBOX_DOCKER_IN_SANDBOX", true),
		SSHBastionPortRangeStart:        envInt("SSH_BASTION_PORT_RANGE_START", 0),
		SSHBastionPortRangeEnd:          envInt("SSH_BASTION_PORT_RANGE_END", 0),
		PortForwardRangeStart:           envInt("PORT_FORWARD_RANGE_START", 0),
		PortForwardRangeEnd:             envInt("PORT_FORWARD_RANGE_END", 0),
		PortForwardHost:                 os.Getenv("PORT_FORWARD_HOST"),
		LogLevel:                        envOr("LOG_LEVEL", "INFO"),
		AgentHooksEnabled:               envBool("AGENT_HOOKS_ENABLED", true),
	}

	s.EventStreamMaxLen = DefaultEventStreamMaxLen
	if raw := os.Getenv("AGENT_EVENTS_STREAM_MAXLEN"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			return Settings{}, fmt.Errorf("config: AGENT_EVENTS_STREAM_MAXLEN must be a non-negative integer (0 disables trimming), got %q", raw)
		}
		s.EventStreamMaxLen = n
	}

	s.StatusStreamMaxLen = DefaultStatusStreamMaxLen
	if raw := os.Getenv("AGENT_STATUS_STREAM_MAXLEN"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			return Settings{}, fmt.Errorf("config: AGENT_STATUS_STREAM_MAXLEN must be a non-negative integer (0 disables trimming), got %q", raw)
		}
		s.StatusStreamMaxLen = n
	}

	if raw := os.Getenv("AGENT_RUNNER_ALLOWED_AGENT_IDS"); raw != "" {
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id != "" {
				s.AllowedAgentIDs = append(s.AllowedAgentIDs, id)
			}
		}
	}

	if raw := os.Getenv("SANDBOX_IMAGE_PULL_SECRETS"); raw != "" {
		for _, name := range strings.Split(raw, ",") {
			if name = strings.TrimSpace(name); name != "" {
				s.SandboxImagePullSecrets = append(s.SandboxImagePullSecrets, name)
			}
		}
	}

	for _, pattern := range strings.Split(os.Getenv("ENVIRONMENT_ALLOWED_IMAGES"), ",") {
		if pattern = strings.TrimSpace(pattern); pattern != "" {
			s.EnvironmentAllowedImages = append(s.EnvironmentAllowedImages, pattern)
		}
	}
	if err := imageref.Validate(s.EnvironmentAllowedImages); err != nil {
		return Settings{}, fmt.Errorf("config: ENVIRONMENT_ALLOWED_IMAGES: %w", err)
	}

	for name, val := range map[string]string{
		"DATABASE_URL":       s.DatabaseURL,
		"VALKEY_URL":         s.ValkeyURL,
		"ENCRYPTION_KEY":     s.EncryptionKey,
		"AGENT_SERVER_IMAGE": s.AgentServerImage,
		// Required even though llm-type gating doesn't need it: an empty
		// InternalAPIKey would make internal/acpbridge.Server's internal
		// endpoints accept any request with no X-Internal-Token header at
		// all (an empty configured token trivially "matches" a missing
		// one) — this HTTP server always starts alongside the trigger
		// consumer (see cmd/agent-runner/main.go), so there's no
		// ACP-specific opt-out that would make this genuinely optional.
		"INTERNAL_API_KEY": s.InternalAPIKey,
	} {
		if val == "" {
			return Settings{}, fmt.Errorf("config: %s is required", name)
		}
	}
	if len(s.AllowedAgentIDs) == 0 {
		return Settings{}, fmt.Errorf(
			"config: AGENT_RUNNER_ALLOWED_AGENT_IDS is required — set to a " +
				"comma-separated list of agent UUIDs, or \"*\" to allow every agent " +
				"(local dev / a fully cut-over deployment only)")
	}

	switch s.SandboxBackend {
	case "docker":
		// PortPoolStart/PortPoolSize above already default when unset —
		// nothing further to validate for this backend.
	case "kubernetes":
		if raw := os.Getenv("SANDBOX_POD_READY_TIMEOUT"); raw != "" {
			timeout, err := time.ParseDuration(raw)
			if err != nil || timeout <= 0 {
				return Settings{}, fmt.Errorf("config: SANDBOX_POD_READY_TIMEOUT must be a positive Go duration (e.g. 5m), got %q", raw)
			}
			s.SandboxPodReadyTimeout = timeout
		}
		if s.SandboxNamespace == "" {
			return Settings{}, fmt.Errorf(
				"config: SANDBOX_NAMESPACE is required when SANDBOX_BACKEND=kubernetes " +
					"and this process isn't running in a pod (no in-cluster namespace to fall back to)")
		}
	default:
		return Settings{}, fmt.Errorf(`config: SANDBOX_BACKEND must be "docker" or "kubernetes", got %q`, s.SandboxBackend)
	}

	if err := validatePortRange("SSH_BASTION_PORT_RANGE", s.SSHBastionPortRangeStart, s.SSHBastionPortRangeEnd); err != nil {
		return Settings{}, err
	}
	if err := validatePortRange("PORT_FORWARD_RANGE", s.PortForwardRangeStart, s.PortForwardRangeEnd); err != nil {
		return Settings{}, err
	}

	return s, nil
}
