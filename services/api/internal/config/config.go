// Package config defines the typed configuration model for the API service.
package config

import "time"

// Config holds all runtime configuration for the service.
type Config struct {
	Server     ServerConfig
	Database   DatabaseConfig
	Redis      RedisConfig
	Cache      CacheConfig
	JWT        JWTConfig
	Admin      AdminConfig
	Storage    StorageConfig
	Security   SecurityConfig
	Plugins    PluginsConfig
	Jev        JevConfig
	SSO        SSOConfig
	Release    ReleaseConfig
	Automation AutomationConfig
	OAuth      OAuthConfig
	AIAgentURL string // base URL of the ai-agent service, e.g. http://ai-agent:8080
	// AIAgentInternalKey authenticates server-to-server calls into ai-agent's
	// internal-only routes (see services/ai-agent's _require_internal_key) —
	// must match ai-agent's own INTERNAL_API_KEY.
	AIAgentInternalKey string
	// SSHBastionHost/PortForwardHost are purely descriptive, deployment-wide
	// values this service never itself acts on — agent-runner is what
	// actually relays SSH connections and port forwards (see
	// docs/ai-agent/environment-management.md's "Port Forwarding" and
	// "Terminal / SSH Access" sections). They're duplicated here, read from
	// the exact same SSH_BASTION_HOST/PORT_FORWARD_HOST env vars already set
	// on agent-runner, solely so GET /environments/config
	// (handler.EnvironmentHandler.GetConfig) can hand the frontend a real
	// `ssh` command and a real port-forward host instead of a placeholder —
	// see that handler's own doc comment. Empty means the operator hasn't
	// set the matching env var there either, which the frontend treats as
	// "not configured."
	SSHBastionHost  string
	PortForwardHost string
	// DockerInSandbox mirrors agent-runner's own SANDBOX_DOCKER_IN_SANDBOX:
	// whether a docker_enabled sandbox can run at all on this deployment.
	// Its only reader is GET /environments/config, which the frontend uses
	// to decide whether to offer the docker toggle at all — the enforcement
	// itself lives in agent-runner, which refuses the sandbox before
	// submitting it.
	DockerInSandbox bool
	Environments    EnvironmentsConfig
	Env             string // development | production
}

// EnvironmentsConfig bounds what a user with environments:write may ask of a
// new static environment.
type EnvironmentsConfig struct {
	// AllowedImages restricts custom images (ENVIRONMENT_ALLOWED_IMAGES,
	// comma-separated — see imageref.Allowed). Empty allows any. agent-runner
	// reads the same variable to decide which images get pull secrets.
	AllowedImages []string
	// MaxCPU/MaxMemory/MaxDiskGB cap one environment's size
	// (ENVIRONMENT_MAX_CPU, ENVIRONMENT_MAX_MEMORY, ENVIRONMENT_MAX_DISK_GB).
	// Zero values keep environmentsvc.DefaultLimits.
	MaxCPU    string
	MaxMemory string
	MaxDiskGB int
}

// OAuthConfig holds the OAuth 2.1 authorization server settings (remote MCP,
// #906). The issuer is ServerConfig.PublicURL.
type OAuthConfig struct {
	// Enabled mounts the OAuth endpoints. Off by default: the feature stays
	// unreleased until it is complete. Configure via OAUTH_ENABLED.
	Enabled bool
	// RedirectURIAllowlist is the exact non-loopback redirect URIs a client
	// may register (loopback URIs are always allowed). Configure via
	// OAUTH_REDIRECT_URI_ALLOWLIST (comma-separated); defaults to the Claude
	// connector callbacks.
	RedirectURIAllowlist []string
	// HMACSecret signs and verifies every OAuth token, code and refresh token
	// (fosite's HMAC-SHA512/256 strategy). Required when Enabled, at least 32
	// bytes. Configure via OAUTH_HMAC_SECRET.
	HMACSecret []byte
	// HMACSecretPrevious are retired secrets still accepted when verifying,
	// so the secret can be rotated without signing everyone out. Configure via
	// OAUTH_HMAC_SECRET_PREVIOUS (comma-separated, each at least 32 bytes).
	HMACSecretPrevious [][]byte
	// AccessTokenTTL and RefreshTokenTTL are the token lifetimes. Configure
	// via OAUTH_ACCESS_TOKEN_TTL (default 1h) and OAUTH_REFRESH_TOKEN_TTL
	// (default 720h).
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration
}

// AutomationConfig holds operational settings for the automation engine.
type AutomationConfig struct {
	// RunRetentionDays is how long finished automation runs (and their
	// per-node steps) are kept before the retention worker deletes them.
	// 0, the default, keeps run history forever. Set via
	// AUTOMATION_RUN_RETENTION_DAYS.
	RunRetentionDays int
}

// ReleaseConfig holds settings for the "new version available" check that the
// home screen surfaces. The API queries the GitHub releases/latest endpoint of
// the upstream project and (optionally) the fork, caching the result.
type ReleaseConfig struct {
	// Version is the version of the running build, e.g. "v0.9.4".
	// Injected via the PACA_VERSION env var; unset builds report "dev" and
	// never show an update banner.
	Version string
	// UpstreamRepo is the "owner/name" whose releases represent the original
	// project's evolution (default: "Paca-AI/paca").
	UpstreamRepo string
	// ForkRepo is the "owner/name" of the fork whose releases represent the
	// deployer's own versions. Empty disables the fork check.
	ForkRepo string
	// CacheTTL is how long a GitHub releases/latest response is cached in
	// Valkey before a fresh request is made (keeps well under the unauthenticated
	// rate limit).
	CacheTTL time.Duration
	// Timeout is the HTTP timeout for each GitHub request.
	Timeout time.Duration
}

// ServerConfig holds HTTP server settings.
type ServerConfig struct {
	Port         string
	CookieSecure bool   // set Secure flag on auth cookies; enable when behind an SSL-terminating proxy
	PublicURL    string // externally reachable base URL (for example, https://paca.example.com)
	// WebhookPublicURL is the origin Git providers are told to deliver to.
	// Empty: PublicURL. Set it when the public edge reaches only the browser
	// and setup paths, so webhooks need their own host.
	WebhookPublicURL string
	// PasskeyRPID overrides the WebAuthn relying-party ID, which defaults to
	// the host of PublicURL. Set it to a parent domain to share passkeys
	// across subdomains. Changing it invalidates every registered passkey.
	PasskeyRPID string
	// CORSAllowedOrigins is the allow-list of frontend origins permitted to
	// make cross-origin requests. Empty (the default) allows none; a single
	// "*" reflects Access-Control-Allow-Origin: * for every request; any other
	// value is an exact-match allow-list. Configure via the comma-separated
	// CORS_ORIGINS environment variable, e.g. "https://paca.example.com".
	CORSAllowedOrigins []string
	// AuthRateLimit is how many requests per minute one client IP may make
	// to each credential endpoint under /auth (password login, password set,
	// SSO login/callback); token refresh gets 3x that. 0 disables the
	// limits. Configure via AUTH_RATE_LIMIT_PER_MINUTE (default 20).
	AuthRateLimit int
	// TrustedProxyHops is how many reverse proxies sit in front of the API
	// and append to X-Forwarded-For; the client address is read that many
	// entries from the right. 0 ignores the header and uses the socket peer
	// (API exposed directly). It feeds the IP allow-lists and rate limits, so
	// an exposed API with a non-zero value lets callers spoof their address.
	// Configure via TRUSTED_PROXY_HOPS (default 1).
	TrustedProxyHops int
}

// AdminConfig holds the default administrator credentials seeded on first startup.
type AdminConfig struct {
	Username string
	Password string
}

// DatabaseConfig holds the primary database connection settings.
type DatabaseConfig struct {
	DSN string
}

// RedisConfig holds Redis connection settings.
type RedisConfig struct {
	URL string
}

// CacheConfig holds TTL settings for the different cache categories.
//
// Each TTL controls how long the corresponding data is served from Valkey/Redis
// before a fresh database read is made.  Set a TTL to zero to disable caching
// for that category entirely.
//
// Environment variables (loaded by config.Load):
//
//	CACHE_PROJECT_TTL  – project + member data          (default: 5m)
//	CACHE_CONFIG_TTL   – task types, statuses, custom
//	                     field definitions, and roles    (default: 10m)
//	CACHE_SPRINT_TTL   – sprints and views               (default: 2m)
type CacheConfig struct {
	// ProjectTTL is the cache duration for project detail and member list data.
	ProjectTTL time.Duration
	// ConfigTTL is the cache duration for infrequently-changing project
	// configuration: task types, task statuses, custom field definitions, and
	// project roles.  Global roles also use this TTL.
	ConfigTTL time.Duration
	// SprintTTL is the cache duration for sprint and view configuration data.
	SprintTTL time.Duration
}

// JWTConfig holds JWT signing and expiry settings.
type JWTConfig struct {
	Secret            string
	AccessTTL         time.Duration
	RefreshTTL        time.Duration // persistent session (remember me = true)
	RefreshSessionTTL time.Duration // ephemeral session (remember me = false)
}

// StorageConfig holds object-storage settings.
// When Provider is "s3" the service connects to AWS S3 using the Region field.
// When Provider is anything else (default: "rustfs") it targets the Endpoint
// URL as a self-hosted, S3-compatible store.
// The bucket is created automatically on startup if it does not exist.
type StorageConfig struct {
	Provider        string // "s3" | "rustfs"  (default: "rustfs")
	Endpoint        string // self-hosted S3-compatible URL, e.g. "rustfs:9000"; ignored for AWS S3
	PublicURL       string // public-facing base URL for presigned URLs, e.g. "http://localhost/storage"
	Region          string // AWS region; used for S3; also supplied to the self-hosted store (can be any value)
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	UseSSL          bool // set true when Endpoint is HTTPS
}

// PluginsConfig holds runtime settings for the plugin subsystem.
type PluginsConfig struct {
	// EncryptionKeyPlugins names plugins the operator approves in advance to
	// read ENCRYPTION_KEY (PLUGINS_ENCRYPTION_KEY_ALLOWLIST). Empty by default:
	// an administrator approves each plugin when installing it.
	EncryptionKeyPlugins []string
	// Store selects where installed plugins live (PLUGINS_STORE): backend
	// binaries, manifests, migrations, and the frontend, MCP and skills
	// bundles. Accepted values: "local" (default) or "s3".
	// When "local", the *Dir fields below are the roots on the local
	// filesystem. When "s3", the Storage bucket (STORAGE_*) is used with
	// S3Prefix, and the *Dir fields are ignored.
	Store string

	// WASMDir is the local filesystem directory that contains plugin WASM
	// binaries.  Each plugin is expected at {WASMDir}/{pluginName}/backend.wasm.
	// Only used when Store is "local".  Defaults to "./plugins/local/backend".
	WASMDir string

	// FrontendDir is the local filesystem directory that contains extracted
	// frontend assets for installed plugins.
	// Each plugin is expected at {FrontendDir}/{pluginName}/assets/remoteEntry.js.
	FrontendDir string

	// MCPDir is the local filesystem directory that contains extracted MCP
	// bundles for installed plugins.  Served at /plugins-mcp/<pluginName>/.
	// Each plugin is expected at {MCPDir}/{pluginName}/mcp.js.
	MCPDir string

	// SkillsDir is the local filesystem directory that contains extracted
	// Agent Skills bundles for installed plugins.  Served at
	// /plugins-skills/<pluginName>/.  Each skill is expected at
	// {SkillsDir}/{pluginName}/{skillName}/SKILL.md.
	SkillsDir string

	// S3Prefix is the S3 key prefix used when Store is "s3". Objects are
	// {S3Prefix}/{pluginName}/backend.wasm, plugin.json, migrations/*.sql,
	// frontend/..., mcp/... and skills/{skill}/SKILL.md.
	S3Prefix string

	// MarketplaceCatalogURL points to a public JSON catalog in a GitHub repository
	// (for example, the raw URL of paca-plugins/catalog/plugins.json).
	MarketplaceCatalogURL string

	// MarketplaceTimeout is the HTTP timeout used when fetching marketplace
	// metadata and artifacts.
	MarketplaceTimeout time.Duration

	// FetchPrivateHosts lists exact hostnames that paca.fetch may reach on a
	// private network address, for plugins whose manifest names them
	// (PLUGIN_FETCH_PRIVATE_HOSTS). Empty by default.
	FetchPrivateHosts []string

	// FetchAllowCGNAT allows hosts in FetchPrivateHosts to resolve to CGNAT
	// addresses (100.64.0.0/10, e.g. Tailscale) for paca.fetch
	// (PLUGIN_FETCH_ALLOW_CGNAT). False by default because some cloud metadata
	// endpoints also live in this range.
	FetchAllowCGNAT bool

	// SMTPAllowedPorts are the ports paca.send_email may dial
	// (PLUGIN_SMTP_ALLOWED_PORTS). Empty means the standard mail ports.
	SMTPAllowedPorts []int

	// Limits holds resource limits enforced on plugin WASM execution.
	Limits PluginLimitsConfig
}

// PluginLimitsConfig holds resource limits enforced on plugin WASM module
// execution. Mirrors platform/plugin.ResourceLimits; see that type's field
// docs for why each limit exists.
type PluginLimitsConfig struct {
	// MaxCallDuration is the maximum time allowed for a single plugin
	// function call.
	MaxCallDuration time.Duration
	// MaxMemoryPages is the maximum number of 64-KiB WASM linear-memory pages
	// a plugin module may allocate.
	MaxMemoryPages uint32
	// MaxRequestBodyBytes is the maximum size of an inbound HTTP request body
	// that may be proxied to a plugin route, and of an event payload
	// dispatched to a plugin. 0 means "no limit".
	MaxRequestBodyBytes int64
	// MaxInstances caps the WASM instances per plugin that a manifest's
	// backend.concurrency may request. 1 disables concurrent plugin calls.
	MaxInstances int
	// MaxCacheBytes and MaxCacheKeys cap what one plugin keeps in the shared
	// cache. 0 means "no limit".
	MaxCacheBytes int64
	MaxCacheKeys  int
	// MaxStorageBytes caps what one plugin keeps in its key-value storage.
	// 0 means "no limit".
	MaxStorageBytes int64
	// LogLinesPerSecond caps the log lines one plugin may write. 0 means "no
	// limit".
	LogLinesPerSecond int
}

// SSOConfig holds settings for SSO / OpenID Connect sign-in.
type SSOConfig struct {
	// PrivateHosts lists the hostnames or IP addresses of identity providers
	// that are not on a public address (SSO_PRIVATE_HOSTS). Empty by default.
	PrivateHosts []string
}

// JevConfig holds settings for the Jev decision-API client (platform/jev).
type JevConfig struct {
	// PrivateHosts lists exact hostnames the Jev client may reach on a
	// private network address, for operators who host a Jev-compatible
	// gateway on an internal address (JEV_PRIVATE_HOSTS). Empty by default,
	// which keeps every private address unreachable — the project-supplied
	// base URL is user input, so only list hosts whose exposure to project
	// admins is acceptable; requests still carry the project's own API key.
	PrivateHosts []string
}

// SecurityConfig holds secrets used by first-party and plugin features.
type SecurityConfig struct {
	// EncryptionKey is a 32-byte AES-256 key (hex-encoded) used to encrypt
	// sensitive data at rest.
	EncryptionKey string
}
