package config

import (
	"fmt"
	"strings"
)

// minJWTSecretLen is the shortest JWT_SECRET that is not reported: the size of
// an HS256 key.
const minJWTSecretLen = 32

// publishedPlaceholderPrefix starts every placeholder the shipped env examples
// have carried.
const publishedPlaceholderPrefix = "replace-with-"

// Credentials written down in this repository (env examples and the
// development and test Compose files), so anybody can know them.
var (
	publishedJWTSecrets = []string{
		"change-me-to-a-strong-random-secret-at-least-32-chars",
		"dev-change-in-production",
		"e2e-jwt-secret-not-for-production",
	}
	publishedAdminPasswords = []string{"adminpassword", "e2e-admin-password"}
	publishedInternalKeys   = []string{"dev-internal-key-change-in-production", "e2e-internal-api-key"}
	publishedStorageKeys    = []string{"rustfsadmin", "e2e-rustfs-secret-key"}
	publishedEncryptionKeys = []string{"3b4a93a4f2ffa732a5f7cf44b9a37050e49f5f9c3f105c3995432b9dd49e28ac"}
)

// Warnings lists the settings that are accepted but unsafe for a deployment
// others can reach, each with how to change it. They are warnings and not load
// errors so that an existing installation keeps starting after an upgrade.
// No message contains a configured value.
func (c *Config) Warnings() []string {
	var out []string
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }

	const newSecret = "generate one with: openssl rand -hex 32"
	switch {
	case isPublished(c.JWT.Secret, publishedJWTSecrets):
		add("JWT_SECRET is an example value published in the Paca repository, so anyone can forge a sign-in; %s, then restart (everyone signs in again)", newSecret)
	case len(c.JWT.Secret) < minJWTSecretLen:
		add("JWT_SECRET is shorter than %d characters and can be guessed; %s, then restart (everyone signs in again)", minJWTSecretLen, newSecret)
	}
	if isPublished(c.Admin.Password, publishedAdminPasswords) {
		add("ADMIN_PASSWORD is an example value published in the Paca repository; it only seeds the first account, so changing the variable alone changes no password: change the administrator's password in the app, then set ADMIN_PASSWORD to a new value")
	}
	if isPublished(c.AIAgentInternalKey, publishedInternalKeys) {
		add("INTERNAL_API_KEY (AI_AGENT_INTERNAL_KEY) is an example value published in the Paca repository; %s, set it on the api and agent-runner services and restart both", newSecret)
	}
	if isPublished(c.Storage.AccessKeyID, publishedStorageKeys) || isPublished(c.Storage.SecretAccessKey, publishedStorageKeys) {
		add("STORAGE_ACCESS_KEY_ID / STORAGE_SECRET_ACCESS_KEY are example values published in the Paca repository; %s for each, then restart the object store and the api", newSecret)
	}
	if strings.Contains(c.Database.DSN, publishedPlaceholderPrefix) {
		add("the database password is the placeholder from .env.production.example; change it in Postgres (ALTER USER ... PASSWORD) and in POSTGRES_PASSWORD or DATABASE_URL")
	}
	if strings.Contains(c.Redis.URL, publishedPlaceholderPrefix) {
		add("the Redis/Valkey password is the placeholder from .env.production.example; %s, set VALKEY_PASSWORD (or REDIS_URL) and restart", newSecret)
	}
	if isPublished(c.Security.EncryptionKey, publishedEncryptionKeys) {
		add("ENCRYPTION_KEY is the development key published in the Paca repository, so stored secrets are not protected; values saved with it cannot be read with another key, so set a new one and re-enter every stored secret")
	}
	if !c.Server.CookieSecure && strings.HasPrefix(strings.ToLower(c.Server.PublicURL), "https://") {
		add("COOKIE_SECURE is false although PUBLIC_URL is https, so the session cookie can be sent over plain HTTP; set COOKIE_SECURE=true")
	}
	return out
}

// isPublished reports whether value is one of known, or a placeholder.
func isPublished(value string, known []string) bool {
	if strings.HasPrefix(value, publishedPlaceholderPrefix) {
		return true
	}
	for _, k := range known {
		if value == k {
			return true
		}
	}
	return false
}
