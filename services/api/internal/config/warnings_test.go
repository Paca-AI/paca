package config

import (
	"os"
	"strings"
	"testing"
)

func safeConfig() *Config {
	return &Config{
		Server:             ServerConfig{CookieSecure: true, PublicURL: "https://paca.example.com"},
		JWT:                JWTConfig{Secret: strings.Repeat("j", 32)},
		Admin:              AdminConfig{Password: "a-long-unique-password"},
		Database:           DatabaseConfig{DSN: "postgres://paca:s3cr3t@postgres:5432/paca"},
		Redis:              RedisConfig{URL: "redis://:s3cr3t@valkey:6379/0"},
		Storage:            StorageConfig{AccessKeyID: "id-1234", SecretAccessKey: "key-1234"},
		Security:           SecurityConfig{EncryptionKey: strings.Repeat("a", 64)},
		AIAgentInternalKey: strings.Repeat("k", 32),
	}
}

func TestWarnings_SafeConfig(t *testing.T) {
	if got := safeConfig().Warnings(); len(got) != 0 {
		t.Fatalf("Warnings() = %q, want none", got)
	}
	// An S3 install that uses the server's IAM role has no static keys.
	c := safeConfig()
	c.Storage.AccessKeyID, c.Storage.SecretAccessKey = "", ""
	c.Security.EncryptionKey = ""
	if got := c.Warnings(); len(got) != 0 {
		t.Fatalf("Warnings() = %q, want none", got)
	}
}

func TestWarnings_UnsafeValues(t *testing.T) {
	cases := []struct {
		name, want, value string
		set               func(*Config, string)
	}{
		{"example jwt secret", "JWT_SECRET", "change-me-to-a-strong-random-secret-at-least-32-chars", func(c *Config, v string) { c.JWT.Secret = v }},
		{"short jwt secret", "JWT_SECRET", "hunter2hunter2", func(c *Config, v string) { c.JWT.Secret = v }},
		{"placeholder admin password", "ADMIN_PASSWORD", "replace-with-a-strong-admin-password", func(c *Config, v string) { c.Admin.Password = v }},
		{"dev admin password", "ADMIN_PASSWORD", "adminpassword", func(c *Config, v string) { c.Admin.Password = v }},
		{"dev internal key", "INTERNAL_API_KEY", "dev-internal-key-change-in-production", func(c *Config, v string) { c.AIAgentInternalKey = v }},
		{"default storage keys", "STORAGE_", "rustfsadmin", func(c *Config, v string) { c.Storage.SecretAccessKey = v }},
		{"placeholder database password", "database password", "postgres://paca:replace-with-a-strong-postgres-password@db/paca", func(c *Config, v string) { c.Database.DSN = v }},
		{"placeholder valkey password", "Valkey", "redis://:replace-with-a-strong-random-password@valkey:6379/0", func(c *Config, v string) { c.Redis.URL = v }},
		{"dev encryption key", "ENCRYPTION_KEY", "3b4a93a4f2ffa732a5f7cf44b9a37050e49f5f9c3f105c3995432b9dd49e28ac", func(c *Config, v string) { c.Security.EncryptionKey = v }},
		{"insecure cookie over https", "COOKIE_SECURE", "", func(c *Config, _ string) { c.Server.CookieSecure = false }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := safeConfig()
			tc.set(c, tc.value)
			got := c.Warnings()
			if len(got) != 1 || !strings.Contains(got[0], tc.want) {
				t.Fatalf("Warnings() = %q, want one about %s", got, tc.want)
			}
			if tc.value != "" && strings.Contains(got[0], tc.value) {
				t.Fatalf("warning repeats the configured value: %q", got[0])
			}
		})
	}
}

// Plain HTTP end to end is a supported setup: it needs COOKIE_SECURE=false.
func TestWarnings_InsecureCookieOverHTTP(t *testing.T) {
	c := safeConfig()
	c.Server = ServerConfig{PublicURL: "http://paca.lan"}
	if got := c.Warnings(); len(got) != 0 {
		t.Fatalf("Warnings() = %q, want none", got)
	}
}

// The production example must not hand out a working credential: a required
// secret left as it ships has to stop Compose, not start with a public value.
func TestProductionEnvExampleShipsNoCredentials(t *testing.T) {
	data, err := os.ReadFile("../../../../deploy/.env.production.example")
	if err != nil {
		t.Skipf("example not available: %v", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if strings.Contains(line, "="+publishedPlaceholderPrefix) {
			t.Errorf("%q sets a published placeholder as a credential", line)
		}
	}
}
