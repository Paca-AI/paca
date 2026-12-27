package config

import (
	"strings"
	"testing"
	"time"
)

func TestEnv(t *testing.T) {
	t.Setenv("TEST_ENV_KEY", "value")
	if got := env("TEST_ENV_KEY", "fallback"); got != "value" {
		t.Fatalf("expected %q, got %q", "value", got)
	}
	if got := env("MISSING_ENV_KEY", "fallback"); got != "fallback" {
		t.Fatalf("expected fallback, got %q", got)
	}
}

func TestRequireEnv(t *testing.T) {
	t.Setenv("REQ_KEY", "ok")
	v, err := requireEnv("REQ_KEY")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v != "ok" {
		t.Fatalf("expected %q, got %q", "ok", v)
	}

	t.Setenv("REQ_KEY_EMPTY", "")
	if _, err := requireEnv("REQ_KEY_EMPTY"); err == nil {
		t.Fatal("expected error for empty env")
	}
}

func TestParseCommaList(t *testing.T) {
	if got := parseCommaList("*"); len(got) != 1 || got[0] != "*" {
		t.Fatalf("expected [\"*\"], got %v", got)
	}
	got := parseCommaList("https://a.example.com, https://b.example.com ,,")
	want := []string{"https://a.example.com", "https://b.example.com"}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}
}

func TestParseDuration(t *testing.T) {
	d, err := parseDuration("15m")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if d != 15*time.Minute {
		t.Fatalf("expected %v, got %v", 15*time.Minute, d)
	}

	if _, err := parseDuration("not-a-duration"); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestParseUint32(t *testing.T) {
	v, err := parseUint32("1024")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v != 1024 {
		t.Fatalf("expected 1024, got %d", v)
	}

	if _, err := parseUint32("not-a-uint"); err == nil {
		t.Fatal("expected parse error")
	}
	if _, err := parseUint32("-1"); err == nil {
		t.Fatal("expected parse error for negative value")
	}
}

func TestParseInt64(t *testing.T) {
	v, err := parseInt64("10485760")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v != 10485760 {
		t.Fatalf("expected 10485760, got %d", v)
	}

	if _, err := parseInt64("not-an-int"); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestLoad_Success(t *testing.T) {
	t.Setenv("ENV", "test")
	t.Setenv("PORT", "9090")
	t.Setenv("COOKIE_SECURE", "true")
	t.Setenv("PUBLIC_URL", "https://paca.example.com")
	t.Setenv("GIT_WEBHOOK_PUBLIC_URL", "https://paca-hooks.example.com")
	t.Setenv("JWT_SECRET", "secret")
	t.Setenv("JWT_ACCESS_TTL", "10m")
	t.Setenv("JWT_REFRESH_TTL", "48h")
	t.Setenv("JWT_REFRESH_SESSION_TTL", "12h")
	t.Setenv("DATABASE_URL", "postgres://test")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("ADMIN_USERNAME", "admin")
	t.Setenv("ADMIN_PASSWORD", "password")
	t.Setenv("STORAGE_ACCESS_KEY_ID", "access-key")
	t.Setenv("STORAGE_SECRET_ACCESS_KEY", "secret-key")
	t.Setenv("AI_AGENT_INTERNAL_KEY", "internal-key")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Env != "test" {
		t.Fatalf("expected env test, got %q", cfg.Env)
	}
	if cfg.Server.Port != "9090" {
		t.Fatalf("expected port 9090, got %q", cfg.Server.Port)
	}
	if !cfg.Server.CookieSecure {
		t.Fatal("expected CookieSecure true")
	}
	if cfg.JWT.AccessTTL != 10*time.Minute {
		t.Fatalf("unexpected AccessTTL: %v", cfg.JWT.AccessTTL)
	}
	if cfg.JWT.RefreshTTL != 48*time.Hour {
		t.Fatalf("unexpected RefreshTTL: %v", cfg.JWT.RefreshTTL)
	}
	if cfg.JWT.RefreshSessionTTL != 12*time.Hour {
		t.Fatalf("unexpected RefreshSessionTTL: %v", cfg.JWT.RefreshSessionTTL)
	}
	if cfg.Server.PublicURL != "https://paca.example.com" || cfg.Server.WebhookPublicURL != "https://paca-hooks.example.com" {
		t.Fatalf("public urls: %q / %q", cfg.Server.PublicURL, cfg.Server.WebhookPublicURL)
	}
}

func TestLoad_AutomationRunRetention(t *testing.T) {
	setRequired := func(t *testing.T) {
		t.Helper()
		for k, v := range map[string]string{
			"JWT_SECRET": "secret", "DATABASE_URL": "postgres://test", "REDIS_URL": "redis://localhost:6379/0",
			"ADMIN_USERNAME": "admin", "ADMIN_PASSWORD": "password",
			"STORAGE_ACCESS_KEY_ID": "access-key", "STORAGE_SECRET_ACCESS_KEY": "secret-key",
			"AI_AGENT_INTERNAL_KEY": "internal-key",
		} {
			t.Setenv(k, v)
		}
	}
	t.Run("defaults to keeping run history forever", func(t *testing.T) {
		setRequired(t)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Automation.RunRetentionDays != 0 {
			t.Fatalf("RunRetentionDays = %d, want 0", cfg.Automation.RunRetentionDays)
		}
	})
	t.Run("reads the configured number of days", func(t *testing.T) {
		setRequired(t)
		t.Setenv("AUTOMATION_RUN_RETENTION_DAYS", "180")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Automation.RunRetentionDays != 180 {
			t.Fatalf("RunRetentionDays = %d, want 180", cfg.Automation.RunRetentionDays)
		}
	})
	for _, bad := range []string{"-1", "ninety", "1.5"} {
		t.Run("rejects "+bad, func(t *testing.T) {
			setRequired(t)
			t.Setenv("AUTOMATION_RUN_RETENTION_DAYS", bad)
			if _, err := Load(); err == nil {
				t.Fatalf("Load() accepted AUTOMATION_RUN_RETENTION_DAYS=%q", bad)
			}
		})
	}
}

func TestLoad_MissingRequired(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("REDIS_URL", "")
	t.Setenv("ADMIN_USERNAME", "")
	t.Setenv("ADMIN_PASSWORD", "")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for missing required vars")
	}
	msg := err.Error()
	for _, key := range []string{"JWT_SECRET", "DATABASE_URL", "REDIS_URL", "ADMIN_USERNAME", "ADMIN_PASSWORD"} {
		if !strings.Contains(msg, key) {
			t.Fatalf("expected error to contain %s, got %q", key, msg)
		}
	}
}

func TestLoad_InvalidBoolOrDuration(t *testing.T) {
	t.Setenv("JWT_SECRET", "secret")
	t.Setenv("DATABASE_URL", "postgres://test")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("ADMIN_USERNAME", "admin")
	t.Setenv("ADMIN_PASSWORD", "password")

	t.Setenv("COOKIE_SECURE", "definitely-not-bool")
	if _, err := Load(); err == nil {
		t.Fatal("expected bool parse error")
	}

	t.Setenv("COOKIE_SECURE", "false")
	t.Setenv("JWT_ACCESS_TTL", "invalid")
	if _, err := Load(); err == nil {
		t.Fatal("expected duration parse error")
	}
}

func TestLoad_PluginFetchPrivateHosts(t *testing.T) {
	setLoadDefaults(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Plugins.FetchPrivateHosts) != 0 {
		t.Fatalf("expected no private hosts by default, got %v", cfg.Plugins.FetchPrivateHosts)
	}

	t.Setenv("PLUGIN_FETCH_PRIVATE_HOSTS", " gitlab.internal, git.corp.example ,,")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := cfg.Plugins.FetchPrivateHosts; len(got) != 2 || got[0] != "gitlab.internal" || got[1] != "git.corp.example" {
		t.Fatalf("unexpected private hosts: %v", got)
	}
}

func TestLoad_PluginFetchAllowCGNAT(t *testing.T) {
	setLoadDefaults(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Plugins.FetchAllowCGNAT {
		t.Fatal("expected PLUGIN_FETCH_ALLOW_CGNAT to default to false")
	}

	t.Setenv("PLUGIN_FETCH_ALLOW_CGNAT", "true")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.Plugins.FetchAllowCGNAT {
		t.Fatal("expected PLUGIN_FETCH_ALLOW_CGNAT=true to set FetchAllowCGNAT")
	}

	t.Setenv("PLUGIN_FETCH_ALLOW_CGNAT", "not-a-bool")
	if _, err := Load(); err == nil {
		t.Fatal("expected bool parse error for invalid PLUGIN_FETCH_ALLOW_CGNAT")
	}
}

func TestLoad_JevPrivateHosts(t *testing.T) {
	setLoadDefaults(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Jev.PrivateHosts) != 0 {
		t.Fatalf("expected no private hosts by default, got %v", cfg.Jev.PrivateHosts)
	}

	t.Setenv("JEV_PRIVATE_HOSTS", " gateway.internal , ai.corp.example ,,")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := cfg.Jev.PrivateHosts; len(got) != 2 || got[0] != "gateway.internal" || got[1] != "ai.corp.example" {
		t.Fatalf("unexpected private hosts: %v", got)
	}
}

func TestLoad_PluginLimits_Defaults(t *testing.T) {
	setLoadDefaults(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Plugins.Limits.MaxCallDuration != 5*time.Second {
		t.Fatalf("expected default MaxCallDuration 5s, got %v", cfg.Plugins.Limits.MaxCallDuration)
	}
	if cfg.Plugins.Limits.MaxMemoryPages != 1024 {
		t.Fatalf("expected default MaxMemoryPages 1024, got %d", cfg.Plugins.Limits.MaxMemoryPages)
	}
	if cfg.Plugins.Limits.MaxRequestBodyBytes != 1*1024*1024 {
		t.Fatalf("expected default MaxRequestBodyBytes 1MiB, got %d", cfg.Plugins.Limits.MaxRequestBodyBytes)
	}
}

func TestLoad_PluginLimits_Custom(t *testing.T) {
	setLoadDefaults(t)
	t.Setenv("PLUGINS_MAX_CALL_DURATION", "30s")
	t.Setenv("PLUGINS_MAX_MEMORY_PAGES", "2048")
	t.Setenv("PLUGINS_MAX_REQUEST_BODY_BYTES", "1048576")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Plugins.Limits.MaxCallDuration != 30*time.Second {
		t.Fatalf("expected MaxCallDuration 30s, got %v", cfg.Plugins.Limits.MaxCallDuration)
	}
	if cfg.Plugins.Limits.MaxMemoryPages != 2048 {
		t.Fatalf("expected MaxMemoryPages 2048, got %d", cfg.Plugins.Limits.MaxMemoryPages)
	}
	if cfg.Plugins.Limits.MaxRequestBodyBytes != 1048576 {
		t.Fatalf("expected MaxRequestBodyBytes 1048576, got %d", cfg.Plugins.Limits.MaxRequestBodyBytes)
	}
}

func TestLoad_PluginLimits_InvalidValues(t *testing.T) {
	setLoadDefaults(t)
	t.Setenv("PLUGINS_MAX_CALL_DURATION", "not-a-duration")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid PLUGINS_MAX_CALL_DURATION")
	}

	setLoadDefaults(t)
	t.Setenv("PLUGINS_MAX_MEMORY_PAGES", "not-a-uint")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid PLUGINS_MAX_MEMORY_PAGES")
	}

	setLoadDefaults(t)
	t.Setenv("PLUGINS_MAX_REQUEST_BODY_BYTES", "not-an-int")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid PLUGINS_MAX_REQUEST_BODY_BYTES")
	}
}

func TestLoad_AdminUsernameTooShort(t *testing.T) {
	setLoadDefaults(t)
	t.Setenv("ADMIN_USERNAME", "ab")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for short admin username")
	}
	if !strings.Contains(err.Error(), "ADMIN_USERNAME") || !strings.Contains(err.Error(), "3") {
		t.Fatalf("expected ADMIN_USERNAME length error, got %q", err.Error())
	}
}

func TestLoad_AdminPasswordTooShort(t *testing.T) {
	setLoadDefaults(t)
	t.Setenv("ADMIN_PASSWORD", "short")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for short admin password")
	}
	if !strings.Contains(err.Error(), "ADMIN_PASSWORD") || !strings.Contains(err.Error(), "8") {
		t.Fatalf("expected ADMIN_PASSWORD length error, got %q", err.Error())
	}
}

// setLoadDefaults is a helper that seeds the minimum valid env vars so that
// individual driver tests only need to set the vars they are exercising.
func setLoadDefaults(t *testing.T) {
	t.Helper()
	t.Setenv("ENV", "test")
	t.Setenv("PORT", "8080")
	t.Setenv("COOKIE_SECURE", "false")
	t.Setenv("JWT_SECRET", "secret")
	t.Setenv("JWT_ACCESS_TTL", "15m")
	t.Setenv("JWT_REFRESH_TTL", "168h")
	t.Setenv("JWT_REFRESH_SESSION_TTL", "24h")
	t.Setenv("DATABASE_URL", "postgres://test")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("ADMIN_USERNAME", "admin")
	t.Setenv("ADMIN_PASSWORD", "password")
	t.Setenv("STORAGE_ACCESS_KEY_ID", "access-key")
	t.Setenv("STORAGE_SECRET_ACCESS_KEY", "secret-key")
	t.Setenv("AI_AGENT_INTERNAL_KEY", "internal-key")
}

func TestLoad_StorageKeysOptionalButPaired(t *testing.T) {
	setLoadDefaults(t)
	t.Setenv("STORAGE_ACCESS_KEY_ID", "")
	t.Setenv("STORAGE_SECRET_ACCESS_KEY", "")

	t.Setenv("STORAGE_PROVIDER", "rustfs")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "STORAGE_ACCESS_KEY_ID must be set") {
		t.Fatalf("rustfs without keys should fail, got %v", err)
	}

	t.Setenv("STORAGE_PROVIDER", "s3")
	t.Setenv("STORAGE_ENDPOINT", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("s3 without keys should be allowed (IAM role), got %v", err)
	}
	if cfg.Storage.Endpoint != "" {
		t.Fatalf("s3 with no endpoint should not default to RustFS, got %q", cfg.Storage.Endpoint)
	}

	t.Setenv("STORAGE_ACCESS_KEY_ID", "access-key")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "must be set together") {
		t.Fatalf("expected paired-keys error, got %v", err)
	}
}

func TestLoadAuthRateLimit(t *testing.T) {
	setLoadDefaults(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.AuthRateLimit != 20 {
		t.Fatalf("default AuthRateLimit = %d, want 20", cfg.Server.AuthRateLimit)
	}

	t.Setenv("AUTH_RATE_LIMIT_PER_MINUTE", "0")
	if cfg, err = Load(); err != nil || cfg.Server.AuthRateLimit != 0 {
		t.Fatalf("AUTH_RATE_LIMIT_PER_MINUTE=0: cfg=%v err=%v", cfg, err)
	}

	for _, bad := range []string{"-1", "lots"} {
		t.Setenv("AUTH_RATE_LIMIT_PER_MINUTE", bad)
		if _, err := Load(); err == nil {
			t.Fatalf("AUTH_RATE_LIMIT_PER_MINUTE=%q: want error", bad)
		}
	}
}

func TestLoad_OAuth(t *testing.T) {
	setRequired := func(t *testing.T) {
		t.Helper()
		for k, v := range map[string]string{
			"JWT_SECRET": "secret", "DATABASE_URL": "postgres://test", "REDIS_URL": "redis://localhost:6379/0",
			"ADMIN_USERNAME": "admin", "ADMIN_PASSWORD": "password",
			"STORAGE_ACCESS_KEY_ID": "access-key", "STORAGE_SECRET_ACCESS_KEY": "secret-key",
			"AI_AGENT_INTERNAL_KEY": "internal-key",
		} {
			t.Setenv(k, v)
		}
	}
	t.Run("off by default, whatever PUBLIC_URL is", func(t *testing.T) {
		setRequired(t)
		t.Setenv("OAUTH_ENABLED", "")
		t.Setenv("PUBLIC_URL", "")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.OAuth.Enabled {
			t.Fatal("OAuth.Enabled = true, want false by default")
		}
	})
	for _, ok := range []string{"https://paca.example.com", "https://paca.example.com/", "http://localhost:8080", "http://127.0.0.1"} {
		t.Run("enabled with "+ok, func(t *testing.T) {
			setRequired(t)
			t.Setenv("OAUTH_ENABLED", "true")
			t.Setenv("PUBLIC_URL", ok)
			t.Setenv("OAUTH_HMAC_SECRET", strings.Repeat("s", 32))
			cfg, err := Load()
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !cfg.OAuth.Enabled {
				t.Fatal("OAuth.Enabled = false, want true")
			}
		})
	}
	// The issuer must be an HTTPS origin (plain HTTP only on loopback, for dev).
	for _, bad := range []string{"", "paca.example.com", "http://paca.example.com", "https://paca.example.com/paca",
		"https://paca.example.com?x=1", "https://paca.example.com#f", "https://user@paca.example.com", "ftp://paca.example.com"} {
		t.Run("rejects PUBLIC_URL "+bad, func(t *testing.T) {
			setRequired(t)
			t.Setenv("OAUTH_ENABLED", "true")
			t.Setenv("PUBLIC_URL", bad)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), "PUBLIC_URL") {
				t.Fatalf("err = %v, want a PUBLIC_URL error", err)
			}
		})
	}
	t.Run("redirect allow-list defaults to the Claude connector callbacks", func(t *testing.T) {
		setRequired(t)
		t.Setenv("OAUTH_REDIRECT_URI_ALLOWLIST", "")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "https://claude.ai/api/mcp/auth_callback,https://claude.com/api/mcp/auth_callback"
		if got := strings.Join(cfg.OAuth.RedirectURIAllowlist, ","); got != want {
			t.Fatalf("RedirectURIAllowlist = %q, want %q", got, want)
		}
	})
	t.Run("redirect allow-list is configurable", func(t *testing.T) {
		setRequired(t)
		t.Setenv("OAUTH_REDIRECT_URI_ALLOWLIST", " https://a.example/cb , https://b.example/cb,")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := strings.Join(cfg.OAuth.RedirectURIAllowlist, ","); got != "https://a.example/cb,https://b.example/cb" {
			t.Fatalf("RedirectURIAllowlist = %q", got)
		}
	})
	// fosite's HMAC strategy refuses secrets under 32 bytes when it signs a
	// token; fail at startup instead of on the first /oauth/token call.
	enabled := func(t *testing.T) {
		t.Helper()
		setRequired(t)
		t.Setenv("OAUTH_ENABLED", "true")
		t.Setenv("PUBLIC_URL", "https://paca.example.com")
	}
	t.Run("HMAC secret is not required while disabled", func(t *testing.T) {
		setRequired(t)
		t.Setenv("OAUTH_ENABLED", "false")
		t.Setenv("OAUTH_HMAC_SECRET", "")
		if _, err := Load(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("enabled refuses a missing HMAC secret", func(t *testing.T) {
		enabled(t)
		t.Setenv("OAUTH_HMAC_SECRET", "")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "OAUTH_HMAC_SECRET") {
			t.Fatalf("err = %v, want an OAUTH_HMAC_SECRET error", err)
		}
	})
	t.Run("enabled refuses a 31-byte HMAC secret without echoing it", func(t *testing.T) {
		enabled(t)
		short := strings.Repeat("k", 31)
		t.Setenv("OAUTH_HMAC_SECRET", short)
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "OAUTH_HMAC_SECRET") {
			t.Fatalf("err = %v, want an OAUTH_HMAC_SECRET error", err)
		}
		if strings.Contains(err.Error(), short) {
			t.Fatal("the error message leaks the secret")
		}
	})
	t.Run("enabled accepts a 32-byte secret and rotated secrets", func(t *testing.T) {
		enabled(t)
		cur, old1, old2 := strings.Repeat("a", 32), strings.Repeat("b", 40), strings.Repeat("c", 32)
		t.Setenv("OAUTH_HMAC_SECRET", cur)
		t.Setenv("OAUTH_HMAC_SECRET_PREVIOUS", old1+" , "+old2+",")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(cfg.OAuth.HMACSecret) != cur {
			t.Fatal("HMACSecret not loaded")
		}
		if len(cfg.OAuth.HMACSecretPrevious) != 2 || string(cfg.OAuth.HMACSecretPrevious[0]) != old1 ||
			string(cfg.OAuth.HMACSecretPrevious[1]) != old2 {
			t.Fatalf("HMACSecretPrevious = %d entries", len(cfg.OAuth.HMACSecretPrevious))
		}
	})
	t.Run("enabled refuses a short rotated secret without echoing it", func(t *testing.T) {
		enabled(t)
		short := strings.Repeat("p", 31)
		t.Setenv("OAUTH_HMAC_SECRET", strings.Repeat("a", 32))
		t.Setenv("OAUTH_HMAC_SECRET_PREVIOUS", strings.Repeat("b", 32)+","+short)
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "OAUTH_HMAC_SECRET_PREVIOUS") {
			t.Fatalf("err = %v, want an OAUTH_HMAC_SECRET_PREVIOUS error", err)
		}
		if strings.Contains(err.Error(), short) {
			t.Fatal("the error message leaks the secret")
		}
	})
	t.Run("token lifetimes default to 1h access and 30d refresh", func(t *testing.T) {
		setRequired(t)
		t.Setenv("OAUTH_ACCESS_TOKEN_TTL", "")
		t.Setenv("OAUTH_REFRESH_TOKEN_TTL", "")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.OAuth.AccessTokenTTL != time.Hour || cfg.OAuth.RefreshTokenTTL != 720*time.Hour {
			t.Fatalf("TTLs = %v / %v", cfg.OAuth.AccessTokenTTL, cfg.OAuth.RefreshTokenTTL)
		}
	})
	for _, k := range []string{"OAUTH_ACCESS_TOKEN_TTL", "OAUTH_REFRESH_TOKEN_TTL"} {
		for _, bad := range []string{"soon", "0s", "-1h"} {
			t.Run("rejects "+k+"="+bad, func(t *testing.T) {
				setRequired(t)
				t.Setenv(k, bad)
				if _, err := Load(); err == nil || !strings.Contains(err.Error(), k) {
					t.Fatalf("err = %v, want a %s error", err, k)
				}
			})
		}
	}
	t.Run("rejects an unparseable OAUTH_ENABLED", func(t *testing.T) {
		setRequired(t)
		t.Setenv("OAUTH_ENABLED", "yes please")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "OAUTH_ENABLED") {
			t.Fatalf("err = %v, want an OAUTH_ENABLED error", err)
		}
	})
}

func TestLoad_CORSOrigins(t *testing.T) {
	for k, v := range map[string]string{
		"JWT_SECRET": "secret", "DATABASE_URL": "postgres://test", "REDIS_URL": "redis://localhost:6379/0",
		"ADMIN_USERNAME": "admin", "ADMIN_PASSWORD": "password",
		"STORAGE_ACCESS_KEY_ID": "access-key", "STORAGE_SECRET_ACCESS_KEY": "secret-key",
		"AI_AGENT_INTERNAL_KEY": "internal-key", "CORS_ORIGINS": "",
	} {
		t.Setenv(k, v)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Server.CORSAllowedOrigins) != 0 {
		t.Fatalf("CORSAllowedOrigins = %q, want none by default", cfg.Server.CORSAllowedOrigins)
	}
}

func TestLoad_PluginSMTPAllowedPorts(t *testing.T) {
	setLoadDefaults(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Plugins.SMTPAllowedPorts) != 0 {
		t.Fatalf("expected no configured ports by default, got %v", cfg.Plugins.SMTPAllowedPorts)
	}

	t.Setenv("PLUGIN_SMTP_ALLOWED_PORTS", "587, 1025")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := cfg.Plugins.SMTPAllowedPorts; len(got) != 2 || got[0] != 587 || got[1] != 1025 {
		t.Fatalf("unexpected ports: %v", got)
	}

	for _, bad := range []string{"0", "65536", "smtp"} {
		t.Setenv("PLUGIN_SMTP_ALLOWED_PORTS", bad)
		if _, err := Load(); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

func TestLoad_PluginQuotas(t *testing.T) {
	setLoadDefaults(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := cfg.Plugins.Limits
	if got.MaxCacheBytes != 64<<20 || got.MaxCacheKeys != 10_000 || got.MaxStorageBytes != 100<<20 || got.LogLinesPerSecond != 100 {
		t.Fatalf("unexpected default plugin quotas: %+v", got)
	}

	t.Setenv("PLUGINS_CACHE_MAX_BYTES", "1000")
	t.Setenv("PLUGINS_CACHE_MAX_KEYS", "5")
	t.Setenv("PLUGINS_STORAGE_MAX_BYTES", "0")
	t.Setenv("PLUGINS_LOG_MAX_LINES_PER_SECOND", "7")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got = cfg.Plugins.Limits
	if got.MaxCacheBytes != 1000 || got.MaxCacheKeys != 5 || got.MaxStorageBytes != 0 || got.LogLinesPerSecond != 7 {
		t.Fatalf("unexpected plugin quotas: %+v", got)
	}

	for _, bad := range []string{"-1", "lots"} {
		t.Setenv("PLUGINS_CACHE_MAX_BYTES", bad)
		if _, err := Load(); err == nil {
			t.Fatalf("expected an error for PLUGINS_CACHE_MAX_BYTES=%q", bad)
		}
	}
}
