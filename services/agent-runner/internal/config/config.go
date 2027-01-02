// Package config reads services/agent-runner's process settings from
// environment variables.
package config

import "time"

// DefaultEventStreamMaxLen is the default for Settings.EventStreamMaxLen. It
// must equal messaging.DefaultEventStreamMaxLen (config_test.go checks).
const DefaultEventStreamMaxLen = 100_000

// DefaultStatusStreamMaxLen is the default for Settings.StatusStreamMaxLen. It
// must equal messaging.DefaultStatusStreamMaxLen (config_test.go checks).
const DefaultStatusStreamMaxLen = 50_000

// Settings holds agent-runner's process configuration, loaded once from
// the environment at startup.
type Settings struct {
	DatabaseURL string
	ValkeyURL   string

	// EncryptionKey is the 64-char hex ENCRYPTION_KEY shared with
	// services/api — see internal/secret's package doc comment on why the
	// two must byte-for-byte agree.
	EncryptionKey string

	// AgentServerImage is the pinned goose image reference. This should be
	// a digest- or tag-pinned reference a human chose deliberately, not a
	// floating one, so there is no hardcoded default here.
	AgentServerImage string

	PacaAPIURL     string
	PacaGatewayURL string

	// SandboxNetwork is the Docker network sandboxes join, apart from the one
	// holding Postgres and Valkey. Read only by the "docker" backend, when
	// this process runs in a container.
	SandboxNetwork string

	// PortPoolStart/PortPoolSize size the local-dev host-port pool (see
	// internal/sandbox/docker.Manager).
	PortPoolStart int
	PortPoolSize  int

	// AllowedAgentIDs restricts execution to a specific set of agent UUIDs
	// (or every agent, if the literal value "*") — see gate.go's doc
	// comment for what this does and doesn't provide.
	AllowedAgentIDs []string

	// WorkerConcurrency bounds how many trigger goroutines (each running one
	// conversation's sandbox container) may be in flight at once — see
	// messaging.Consumer's doc comment on why control messages are
	// deliberately NOT subject to this same bound.
	WorkerConcurrency int

	// EnvironmentProvisionConcurrency bounds how many
	// create/start/restart-ports commands (each polling a Pod/container
	// through waitForPodIP/sandbox.WaitForReady, up to several minutes)
	// may be in flight at once — see
	// messaging.EnvironmentCommandConsumer's doc comment. Sized separately
	// from WorkerConcurrency: this consumer's work is a small number of
	// long-running Pod-wait loops, not many short conversation turns, so
	// the right concurrency budget for one says nothing about the other.
	EnvironmentProvisionConcurrency int

	// ChatSandboxIdleTimeout bounds how long a paused chat conversation's
	// sandbox stays alive with no activity before the idle reaper tears it
	// down — see chatsandbox.Registry.FindIdle and the reaper goroutine in
	// cmd/agent-runner/main.go.
	ChatSandboxIdleTimeout time.Duration

	// EventStreamMaxLen is the approximate maximum length of the
	// paca:agent:events Valkey stream (AGENT_EVENTS_STREAM_MAXLEN). That
	// stream is an event history (see messaging.DefaultEventStreamMaxLen on
	// who reads it), so without a cap it grows until the Valkey instance
	// runs out of memory. A consumer lagging by more than the cap can have
	// unread entries trimmed. 0 disables trimming. Defaults to
	// DefaultEventStreamMaxLen.
	EventStreamMaxLen int64

	// StatusStreamMaxLen is the approximate maximum length of the
	// paca:agent:conversation_status Valkey stream (AGENT_STATUS_STREAM_MAXLEN).
	// 0 disables trimming. Defaults to DefaultStatusStreamMaxLen.
	StatusStreamMaxLen int64

	// HTTPAddr is the address internal/acpbridge.Server listens on, serving
	// /agent-bridge/ws, /agent-bridge/status/*, /agent-bridge/disconnect/*,
	// and /llm/models. Defaults to :8080 to match services/api's
	// AI_AGENT_URL default port (see services/api's config/load.go).
	HTTPAddr string

	// InternalAPIKey authenticates services/api's calls into
	// /agent-bridge/status/* and /agent-bridge/disconnect/* (sent as
	// X-Internal-Token) — must equal services/api's AI_AGENT_INTERNAL_KEY.
	InternalAPIKey string

	// LLMModelsPath is the static provider/model catalog served at
	// /llm/models — see internal/acpbridge.Server.LLMModelsPath's doc
	// comment.
	LLMModelsPath string

	// MCPDevSourceDir, when set, is a HOST filesystem path (not a path
	// inside this container — see sandbox.Config.MCPDevSourceDir's doc
	// comment on why) to a locally-built apps/mcp checkout. When empty
	// (the production/default case), every sandbox runs the Paca MCP server
	// from the image's globally npm-installed @paca-ai/paca-mcp — see
	// pacaMCPBinPath. Dev-only: lets a change to apps/mcp source show up in
	// the next conversation without publishing a new npm version and
	// rebuilding the sandbox image first.
	MCPDevSourceDir string

	// SandboxBackend selects which internal/sandbox.Backend runs each
	// conversation's sandbox: "docker" (default — internal/sandbox/docker.Manager,
	// a Docker container reached via a mounted /var/run/docker.sock) or
	// "kubernetes" (internal/sandbox/k8s.Manager, a Kubernetes Job — see
	// that package's doc comment). Defaults to "docker" so an existing
	// Docker Compose deployment needs no env changes.
	SandboxBackend string

	// SandboxNamespace is where the kubernetes backend creates every
	// sandbox Job/Pod — only read when SandboxBackend is "kubernetes".
	// Falls back to this process's own namespace (the file Kubernetes
	// mounts into every Pod) when unset, so the common case — sandboxes
	// alongside agent-runner itself — needs no explicit configuration.
	SandboxNamespace string

	// SandboxCPULimit/SandboxMemoryLimit set both the request and the
	// limit on the kubernetes backend's sandbox containers, in
	// resource.ParseQuantity syntax (e.g. "2", "4Gi"). Defaults match the
	// docker backend's own hardcoded values — see
	// internal/sandbox/k8s.defaultCPULimit/defaultMemoryLimit.
	SandboxCPULimit    string
	SandboxMemoryLimit string

	// SandboxPodReadyTimeout is a positive Go duration from SANDBOX_POD_READY_TIMEOUT.
	// Zero (unset) uses the Kubernetes backend default of five minutes.
	SandboxPodReadyTimeout time.Duration

	// SandboxDockerInSandbox gates the per-conversation/environment DinD
	// sidecar (docker_enabled) on the kubernetes backend: a privileged
	// sidecar needs a sandbox namespace whose Pod Security Admission
	// allows privileged Pods, and a namespace enforcing even the Baseline
	// standard rejects them outright. SANDBOX_DOCKER_IN_SANDBOX, default
	// true so an existing deployment keeps its current behaviour; false
	// makes the kubernetes backend refuse a docker_enabled sandbox with an
	// actionable error instead of submitting a Pod that admission forbids.
	SandboxDockerInSandbox bool

	// SandboxImagePullSecrets names Secrets already present in
	// SandboxNamespace, attached to every sandbox Pod — needed when
	// AgentServerImage is pulled from a private registry. Only read when
	// SandboxBackend is "kubernetes".
	SandboxImagePullSecrets []string

	// EnvironmentAllowedImages is services/api's ENVIRONMENT_ALLOWED_IMAGES:
	// the custom environment images the operator trusts. The kubernetes
	// backend attaches SandboxImagePullSecrets to no other custom image.
	EnvironmentAllowedImages []string

	// SandboxEnvironmentsStorageClass sets StorageClassName on every
	// PersistentVolumeClaim provisioned for a static environment (see
	// internal/sandbox/k8s's CreateEnvironment) — SANDBOX_ENVIRONMENTS_STORAGE_CLASS,
	// only read when SandboxBackend is "kubernetes". Empty (the default)
	// leaves the PVC's StorageClassName unset, letting Kubernetes
	// provision from the cluster's own default StorageClass rather than
	// this process hardcoding one that may not exist on every cluster.
	SandboxEnvironmentsStorageClass string

	// SSHBastionPortRangeStart/End bound the pool of external ports
	// assigned to a static environment's own sshd, one dedicated port per
	// environment, published directly on the environment's own
	// container/Pod (a native Docker -p binding, or a Kubernetes NodePort
	// Service entry — see sandbox.EnvironmentConfig.PortMappings) rather
	// than relayed through this process — see
	// postgres.EnvironmentRepository.AssignSSHPort and docs/ai-agent/
	// environment-management.md's "Terminal / SSH Access" section. Both
	// SSH_BASTION_PORT_RANGE_START/_END, 0 by default: this whole feature
	// is entirely opt-in — an unconfigured deployment never assigns a
	// port at all, behaving byte-for-byte as it did before this feature
	// existed. See Load's own validatePortRange call (both must be set
	// and End >= Start, or both left unset).
	SSHBastionPortRangeStart int
	SSHBastionPortRangeEnd   int

	// PortForwardRangeStart/End are the exact same pattern as
	// SSHBastionPortRangeStart/End above, for reaching any container port
	// a user has explicitly exposed via the user-managed
	// environment_port_forwards table instead (docs/ai-agent/
	// environment-management.md's "Port Forwarding" section), one
	// dedicated host port per port-forward row a user adds, published the
	// same native way SSH is. Replaces what used to be Caddy Admin
	// API-driven subdomain routing (CADDY_ADMIN_URL/ENV_SUBDOMAIN_BASE,
	// removed) — see that doc section for why: some self-hosted
	// deployments can only forward one port through their router/
	// firewall at all, which rules out a shared-port-plus-wildcard-DNS
	// model.
	PortForwardRangeStart int
	PortForwardRangeEnd   int

	// PortForwardHost is the descriptive external hostname a user-added
	// port forward is reachable at (PORT_FORWARD_HOST) — the exact same
	// env var services/api's own config.Settings.PortForwardHost reads,
	// sourced independently here because agent-runner, unlike
	// services/api, needs it for more than an API response: it's how
	// executor.buildEnvironmentContext tells an environment-attached
	// conversation's agent a real `host:port` address instead of just a
	// bare container port. Purely descriptive — agent-runner never
	// publishes a port itself (see PortForwardRangeStart/End above).
	// Empty by default; a forward is still listed without an address in
	// that case rather than omitted, since a self-hosted deployment may
	// not have a reachable hostname configured at all.
	PortForwardHost string

	LogLevel string
	// AgentHooksEnabled controls all agent hook execution. Defaults true;
	// operators can set AGENT_HOOKS_ENABLED=false as a break-glass switch.
	AgentHooksEnabled bool
}
