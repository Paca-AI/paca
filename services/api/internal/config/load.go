// Package config loads runtime configuration from environment variables and
// optional .env files.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/Paca-AI/api/internal/pkg/imageref"
)

// Minimum lenths enforced across the entire stack — install.sh, the Go
// config loader, and the frontend auth-validation module all use these.
const (
	minUsernameLength = 3
	minPasswordLength = 8
)

// Load reads .env (if present) then environment variables and returns a
// validated Config.  Missing required keys cause a non-nil error that names
// every absent variable so operators see all gaps at once.
func Load() (*Config, error) {
	// .env is optional; ignore "file not found" error.
	_ = godotenv.Load()

	// An unparseable value keeps the permissive default rather than silently
	// disabling a feature an operator still expects — agent-runner applies the
	// same rule to the same variable, so the two never disagree.
	dockerInSandbox := true
	if v := env("SANDBOX_DOCKER_IN_SANDBOX", ""); v != "" {
		if parsed, parseErr := strconv.ParseBool(v); parseErr == nil {
			dockerInSandbox = parsed
		}
	}

	accessTTL, err := parseDuration(env("JWT_ACCESS_TTL", "15m"))
	if err != nil {
		return nil, fmt.Errorf("config: JWT_ACCESS_TTL: %w", err)
	}
	refreshTTL, err := parseDuration(env("JWT_REFRESH_TTL", "168h"))
	if err != nil {
		return nil, fmt.Errorf("config: JWT_REFRESH_TTL: %w", err)
	}
	refreshSessionTTL, err := parseDuration(env("JWT_REFRESH_SESSION_TTL", "24h"))
	if err != nil {
		return nil, fmt.Errorf("config: JWT_REFRESH_SESSION_TTL: %w", err)
	}

	cookieSecure, err := strconv.ParseBool(env("COOKIE_SECURE", "false"))
	if err != nil {
		return nil, fmt.Errorf("config: COOKIE_SECURE: %w", err)
	}

	proxyHops, err := strconv.Atoi(env("TRUSTED_PROXY_HOPS", "1"))
	if err != nil || proxyHops < 0 {
		return nil, fmt.Errorf("config: TRUSTED_PROXY_HOPS must be a non-negative integer, got %q", env("TRUSTED_PROXY_HOPS", "1"))
	}

	authRateLimit, err := strconv.Atoi(env("AUTH_RATE_LIMIT_PER_MINUTE", "20"))
	if err != nil || authRateLimit < 0 {
		return nil, fmt.Errorf("config: AUTH_RATE_LIMIT_PER_MINUTE must be a non-negative integer, got %q", env("AUTH_RATE_LIMIT_PER_MINUTE", "20"))
	}

	runRetentionDays, err := strconv.Atoi(env("AUTOMATION_RUN_RETENTION_DAYS", "0"))
	if err != nil || runRetentionDays < 0 {
		return nil, fmt.Errorf("config: AUTOMATION_RUN_RETENTION_DAYS must be a non-negative integer, got %q", env("AUTOMATION_RUN_RETENTION_DAYS", "0"))
	}

	environments, err := loadEnvironments()
	if err != nil {
		return nil, err
	}

	oauthEnabled, err := strconv.ParseBool(env("OAUTH_ENABLED", "false"))
	if err != nil {
		return nil, fmt.Errorf("config: OAUTH_ENABLED: %w", err)
	}
	oauthAccessTTL, err := parsePositiveDuration("OAUTH_ACCESS_TOKEN_TTL", "1h")
	if err != nil {
		return nil, err
	}
	oauthRefreshTTL, err := parsePositiveDuration("OAUTH_REFRESH_TOKEN_TTL", "720h")
	if err != nil {
		return nil, err
	}
	oauthSecret := []byte(env("OAUTH_HMAC_SECRET", ""))
	var oauthPrevious [][]byte
	for _, s := range parseCommaList(env("OAUTH_HMAC_SECRET_PREVIOUS", "")) {
		oauthPrevious = append(oauthPrevious, []byte(s))
	}

	// Collect all missing required keys before returning so the caller sees
	// every problem in a single error rather than one failure at a time.
	var errs []error

	secret, err := requireEnv("JWT_SECRET")
	if err != nil {
		errs = append(errs, err)
	}

	dsn, err := requireEnv("DATABASE_URL")
	if err != nil {
		errs = append(errs, err)
	}

	redisURL, err := requireEnv("REDIS_URL")
	if err != nil {
		errs = append(errs, err)
	}

	cacheProjectTTL, err := parseDuration(env("CACHE_PROJECT_TTL", "5m"))
	if err != nil {
		return nil, fmt.Errorf("config: CACHE_PROJECT_TTL: %w", err)
	}
	cacheConfigTTL, err := parseDuration(env("CACHE_CONFIG_TTL", "10m"))
	if err != nil {
		return nil, fmt.Errorf("config: CACHE_CONFIG_TTL: %w", err)
	}
	cacheSprintTTL, err := parseDuration(env("CACHE_SPRINT_TTL", "2m"))
	if err != nil {
		return nil, fmt.Errorf("config: CACHE_SPRINT_TTL: %w", err)
	}

	marketplaceTimeout, err := parseDuration(env("PLUGINS_MARKETPLACE_TIMEOUT", "20s"))
	if err != nil {
		return nil, fmt.Errorf("config: PLUGINS_MARKETPLACE_TIMEOUT: %w", err)
	}

	releaseCacheTTL, err := parseDuration(env("RELEASE_CHECK_CACHE_TTL", "1h"))
	if err != nil {
		return nil, fmt.Errorf("config: RELEASE_CHECK_CACHE_TTL: %w", err)
	}
	releaseTimeout, err := parseDuration(env("RELEASE_CHECK_TIMEOUT", "5s"))
	if err != nil {
		return nil, fmt.Errorf("config: RELEASE_CHECK_TIMEOUT: %w", err)
	}

	// Defaults here must match pluginrt.DefaultResourceLimits().
	pluginMaxCallDuration, err := parseDuration(env("PLUGINS_MAX_CALL_DURATION", "5s"))
	if err != nil {
		return nil, fmt.Errorf("config: PLUGINS_MAX_CALL_DURATION: %w", err)
	}
	pluginMaxMemoryPages, err := parseUint32(env("PLUGINS_MAX_MEMORY_PAGES", "1024"))
	if err != nil {
		return nil, fmt.Errorf("config: PLUGINS_MAX_MEMORY_PAGES: %w", err)
	}
	pluginMaxRequestBodyBytes, err := parseInt64(env("PLUGINS_MAX_REQUEST_BODY_BYTES", "1048576"))
	if err != nil {
		return nil, fmt.Errorf("config: PLUGINS_MAX_REQUEST_BODY_BYTES: %w", err)
	}
	pluginMaxInstances, err := strconv.Atoi(env("PLUGINS_MAX_INSTANCES", "4"))
	if err != nil || pluginMaxInstances < 1 {
		return nil, fmt.Errorf("config: PLUGINS_MAX_INSTANCES: must be a positive integer")
	}

	var pluginQuotas [4]int64
	for i, q := range []struct{ name, def string }{
		{"PLUGINS_CACHE_MAX_BYTES", "67108864"},
		{"PLUGINS_CACHE_MAX_KEYS", "10000"},
		{"PLUGINS_STORAGE_MAX_BYTES", "104857600"},
		{"PLUGINS_LOG_MAX_LINES_PER_SECOND", "100"},
	} {
		n, err := parseInt64(env(q.name, q.def))
		if err != nil || n < 0 {
			return nil, fmt.Errorf("config: %s: must be 0 (no limit) or a positive integer", q.name)
		}
		pluginQuotas[i] = n
	}

	adminUser, err := requireEnv("ADMIN_USERNAME")
	if err != nil {
		errs = append(errs, err)
	} else if len(strings.TrimSpace(adminUser)) < minUsernameLength {
		errs = append(errs, fmt.Errorf(
			"config: ADMIN_USERNAME must be at least %d characters", minUsernameLength))
	}

	adminPass, err := requireEnv("ADMIN_PASSWORD")
	if err != nil {
		errs = append(errs, err)
	} else if len(adminPass) < minPasswordLength {
		errs = append(errs, fmt.Errorf(
			"config: ADMIN_PASSWORD must be at least %d characters", minPasswordLength))
	}

	storageProvider := env("STORAGE_PROVIDER", "rustfs")
	// AWS S3 with no endpoint uses the SDK's regional endpoint, so only
	// self-hosted stores fall back to the bundled RustFS address.
	storageEndpoint := os.Getenv("STORAGE_ENDPOINT")
	if storageEndpoint == "" && storageProvider != "s3" {
		storageEndpoint = "rustfs:9000"
	}
	storageAccessKey := os.Getenv("STORAGE_ACCESS_KEY_ID")
	storageSecretKey := os.Getenv("STORAGE_SECRET_ACCESS_KEY")
	switch {
	case storageProvider != "s3":
		// RustFS and other self-hosted stores always need static keys.
		for _, key := range []string{"STORAGE_ACCESS_KEY_ID", "STORAGE_SECRET_ACCESS_KEY"} {
			if _, err := requireEnv(key); err != nil {
				errs = append(errs, err)
			}
		}
	case (storageAccessKey == "") != (storageSecretKey == ""):
		// Both empty = let the AWS SDK use its default chain (e.g. an IAM role).
		errs = append(errs, errors.New(
			"config: STORAGE_ACCESS_KEY_ID and STORAGE_SECRET_ACCESS_KEY must be set together"))
	}

	storageUseSSL, err := strconv.ParseBool(env("STORAGE_USE_SSL", "false"))
	if err != nil {
		return nil, fmt.Errorf("config: STORAGE_USE_SSL: %w", err)
	}

	pluginFetchAllowCGNAT, err := strconv.ParseBool(env("PLUGIN_FETCH_ALLOW_CGNAT", "false"))
	if err != nil {
		return nil, fmt.Errorf("config: PLUGIN_FETCH_ALLOW_CGNAT: %w", err)
	}

	var pluginSMTPPorts []int
	for _, raw := range parseCommaList(env("PLUGIN_SMTP_ALLOWED_PORTS", "")) {
		port, err := strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("config: PLUGIN_SMTP_ALLOWED_PORTS: invalid port %q", raw)
		}
		pluginSMTPPorts = append(pluginSMTPPorts, port)
	}

	// Required even though it authenticates only a handful of internal
	// ai-agent routes: ai-agent's own INTERNAL_API_KEY is a required,
	// non-empty pydantic field (see services/ai-agent/src/config.py), so an
	// empty key here would never actually authenticate anything — it would
	// just silently break ACP bridge status/disconnect calls instead of
	// failing loudly at startup.
	aiAgentInternalKey, err := requireEnv("AI_AGENT_INTERNAL_KEY")
	if err != nil {
		errs = append(errs, err)
	}

	if oauthEnabled {
		if err := validateOAuthIssuer(env("PUBLIC_URL", "")); err != nil {
			errs = append(errs, err)
		}
		// fosite's HMAC strategy needs at least 32 bytes. The messages name
		// the variable and the length, never the value.
		if len(oauthSecret) < minOAuthSecretLen {
			errs = append(errs, fmt.Errorf("config: OAUTH_ENABLED requires OAUTH_HMAC_SECRET of at least %d bytes, got %d", minOAuthSecretLen, len(oauthSecret)))
		}
		for i, prev := range oauthPrevious {
			if len(prev) < minOAuthSecretLen {
				errs = append(errs, fmt.Errorf("config: OAUTH_HMAC_SECRET_PREVIOUS entry %d must be at least %d bytes, got %d", i+1, minOAuthSecretLen, len(prev)))
			}
		}
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	return &Config{
		Env: env("ENV", "development"),
		// Defaults to true: an existing deployment that never set this keeps
		// offering docker toggles exactly as before.
		DockerInSandbox: dockerInSandbox,
		Server: ServerConfig{
			Port:               env("PORT", "8080"),
			CookieSecure:       cookieSecure,
			PublicURL:          env("PUBLIC_URL", ""),
			WebhookPublicURL:   env("GIT_WEBHOOK_PUBLIC_URL", ""),
			PasskeyRPID:        env("PASSKEY_RP_ID", ""),
			CORSAllowedOrigins: parseCommaList(env("CORS_ORIGINS", "")),
			AuthRateLimit:      authRateLimit,
			TrustedProxyHops:   proxyHops,
		},
		Database: DatabaseConfig{
			DSN: dsn,
		},
		Redis: RedisConfig{
			URL: redisURL,
		},
		Cache: CacheConfig{
			ProjectTTL: cacheProjectTTL,
			ConfigTTL:  cacheConfigTTL,
			SprintTTL:  cacheSprintTTL,
		},
		JWT: JWTConfig{
			Secret:            secret,
			AccessTTL:         accessTTL,
			RefreshTTL:        refreshTTL,
			RefreshSessionTTL: refreshSessionTTL,
		},
		Admin: AdminConfig{
			Username: adminUser,
			Password: adminPass,
		},
		Storage: StorageConfig{
			Provider:        storageProvider,
			Endpoint:        storageEndpoint,
			PublicURL:       env("STORAGE_PUBLIC_URL", ""),
			Region:          env("STORAGE_REGION", "us-east-1"),
			Bucket:          env("STORAGE_BUCKET", "paca"),
			AccessKeyID:     storageAccessKey,
			SecretAccessKey: storageSecretKey,
			UseSSL:          storageUseSSL,
		},
		Automation: AutomationConfig{RunRetentionDays: runRetentionDays},
		OAuth: OAuthConfig{
			Enabled: oauthEnabled,
			RedirectURIAllowlist: parseCommaList(env("OAUTH_REDIRECT_URI_ALLOWLIST",
				"https://claude.ai/api/mcp/auth_callback,https://claude.com/api/mcp/auth_callback")),
			HMACSecret:         oauthSecret,
			HMACSecretPrevious: oauthPrevious,
			AccessTokenTTL:     oauthAccessTTL,
			RefreshTokenTTL:    oauthRefreshTTL,
		},
		Security: SecurityConfig{
			// ENCRYPTION_KEY should be a 64-character lowercase hex string
			// representing 32 bytes (AES-256).
			// Backward compatibility: fall back to legacy GITHUB_ENCRYPTION_KEY.
			EncryptionKey: env("ENCRYPTION_KEY", env("GITHUB_ENCRYPTION_KEY", "")),
		},
		Plugins: PluginsConfig{
			// PLUGINS_STORE controls where installed plugins (backend, frontend,
			// MCP and skills bundles) are stored. "local" uses the PLUGINS_*_DIR
			// folders; "s3" uses the object-storage bucket configured via
			// STORAGE_* variables under PLUGINS_S3_PREFIX.
			Store:                 env("PLUGINS_STORE", "local"),
			WASMDir:               env("PLUGINS_WASM_DIR", "./plugins/local/backend"),
			FrontendDir:           env("PLUGINS_FRONTEND_DIR", "./plugins/local/frontend"),
			MCPDir:                env("PLUGINS_MCP_DIR", "./plugins/local/mcp"),
			SkillsDir:             env("PLUGINS_SKILLS_DIR", "./plugins/local/skills"),
			S3Prefix:              env("PLUGINS_S3_PREFIX", "plugins"),
			MarketplaceCatalogURL: env("PLUGINS_MARKETPLACE_CATALOG_URL", "https://raw.githubusercontent.com/Paca-AI/paca-plugins/master/catalog/plugins.json"),
			MarketplaceTimeout:    marketplaceTimeout,
			FetchPrivateHosts:     parseCommaList(env("PLUGIN_FETCH_PRIVATE_HOSTS", "")),
			EncryptionKeyPlugins:  parseCommaList(env("PLUGINS_ENCRYPTION_KEY_ALLOWLIST", "")),
			FetchAllowCGNAT:       pluginFetchAllowCGNAT,
			SMTPAllowedPorts:      pluginSMTPPorts,
			Limits: PluginLimitsConfig{
				MaxCallDuration:     pluginMaxCallDuration,
				MaxMemoryPages:      pluginMaxMemoryPages,
				MaxRequestBodyBytes: pluginMaxRequestBodyBytes,
				MaxInstances:        pluginMaxInstances,
				MaxCacheBytes:       pluginQuotas[0],
				MaxCacheKeys:        int(pluginQuotas[1]),
				MaxStorageBytes:     pluginQuotas[2],
				LogLinesPerSecond:   int(pluginQuotas[3]),
			},
		},
		Jev: JevConfig{
			// JEV_PRIVATE_HOSTS relaxes the Jev client's SSRF guard for the
			// listed hostnames only — see JevConfig.PrivateHosts.
			PrivateHosts: parseCommaList(env("JEV_PRIVATE_HOSTS", "")),
		},
		SSO: SSOConfig{
			PrivateHosts: parseCommaList(env("SSO_PRIVATE_HOSTS", "")),
		},
		Release: ReleaseConfig{
			Version:      env("PACA_VERSION", "dev"),
			UpstreamRepo: env("RELEASE_UPSTREAM_REPO", "Paca-AI/paca"),
			ForkRepo:     env("RELEASE_FORK_REPO", ""),
			CacheTTL:     releaseCacheTTL,
			Timeout:      releaseTimeout,
		},
		AIAgentURL:         env("AI_AGENT_URL", "http://ai-agent:8080"),
		AIAgentInternalKey: aiAgentInternalKey,
		SSHBastionHost:     env("SSH_BASTION_HOST", ""),
		PortForwardHost:    env("PORT_FORWARD_HOST", ""),
		Environments:       environments,
	}, nil
}

// loadEnvironments reads the operator's bounds on static environments. A bad
// value is an error: silently ignoring one would leave the operator believing
// a restriction is in force.
func loadEnvironments() (EnvironmentsConfig, error) {
	c := EnvironmentsConfig{
		AllowedImages: parseCommaList(env("ENVIRONMENT_ALLOWED_IMAGES", "")),
		MaxCPU:        env("ENVIRONMENT_MAX_CPU", ""),
		MaxMemory:     env("ENVIRONMENT_MAX_MEMORY", ""),
	}
	if err := imageref.Validate(c.AllowedImages); err != nil {
		return c, fmt.Errorf("config: ENVIRONMENT_ALLOWED_IMAGES: %w", err)
	}
	for key, v := range map[string]string{"ENVIRONMENT_MAX_CPU": c.MaxCPU, "ENVIRONMENT_MAX_MEMORY": c.MaxMemory} {
		if v == "" {
			continue
		}
		if q, err := resource.ParseQuantity(v); err != nil || q.Sign() <= 0 {
			return c, fmt.Errorf("config: %s must be a positive quantity such as 8 or 16Gi, got %q", key, v)
		}
	}
	if v := env("ENVIRONMENT_MAX_DISK_GB", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return c, fmt.Errorf("config: ENVIRONMENT_MAX_DISK_GB must be a positive integer, got %q", v)
		}
		c.MaxDiskGB = n
	}
	return c, nil
}

// parseCommaList splits a comma-separated value into a list, trimming
// whitespace and dropping empty entries.
func parseCommaList(v string) []string {
	parts := strings.Split(v, ",")
	items := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			items = append(items, p)
		}
	}
	return items
}

// env returns the environment variable value or a fallback default.
func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// minOAuthSecretLen is the shortest HMAC secret fosite accepts
// (token/hmac/hmacsha.go, minimumSecretLength).
const minOAuthSecretLen = 32

// parsePositiveDuration reads the duration env var key (fallback def) and
// requires it to be greater than zero.
func parsePositiveDuration(key, def string) (time.Duration, error) {
	d, err := time.ParseDuration(env(key, def))
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("config: %s must be a positive duration, got %q", key, env(key, def))
	}
	return d, nil
}

// validateOAuthIssuer checks that PUBLIC_URL can serve as the OAuth issuer:
// an absolute origin (no path, query, fragment or userinfo) over HTTPS, or
// plain HTTP on a loopback host for local development (OAuth 2.1 §1.5).
func validateOAuthIssuer(raw string) error {
	u, err := url.Parse(raw)
	bad := err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/")
	if !bad {
		switch u.Scheme {
		case "https":
		case "http":
			h := u.Hostname()
			ip := net.ParseIP(h)
			bad = h != "localhost" && (ip == nil || !ip.IsLoopback())
		default:
			bad = true
		}
	}
	if bad {
		return fmt.Errorf("config: OAUTH_ENABLED requires PUBLIC_URL to be an https origin (http only on loopback), got %q", raw)
	}
	return nil
}

// requireEnv returns the value of the named environment variable, or an error
// if the variable is unset or empty.
func requireEnv(key string) (string, error) {
	if v := os.Getenv(key); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("config: %s must be set", key)
}

func parseDuration(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q: %w", s, err)
	}
	return d, nil
}

func parseUint32(s string) (uint32, error) {
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid uint32 %q: %w", s, err)
	}
	return uint32(v), nil
}

func parseInt64(s string) (int64, error) {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid int64 %q: %w", s, err)
	}
	return v, nil
}
