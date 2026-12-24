package agentdom

import "testing"

func TestEnvVarRedirectsAPIKey(t *testing.T) {
	for _, key := range []string{
		"OPENAI_HOST", "openai_base_url", "OPENAI_API_BASE", "ANTHROPIC_HOST", "ANTHROPIC_BASE_URL",
		"ANTHROPIC_BEDROCK_BASE_URL", "GOOGLE_GEMINI_BASE_URL", "AZURE_OPENAI_ENDPOINT",
		"AWS_ENDPOINT_URL_BEDROCK_RUNTIME", "LITELLM_HOST", "HTTPS_PROXY", "http_proxy",
		"NODE_TLS_REJECT_UNAUTHORIZED", "SSL_CERT_FILE",
	} {
		if !EnvVarRedirectsAPIKey(key) {
			t.Errorf("%s: want true", key)
		}
	}
	for _, key := range []string{
		"DB_HOST", "DATABASE_URL", "NO_PROXY", "OPENAI_API_KEY", "OPENAI_ORGANIZATION",
		"AWS_REGION", "GOOGLE_SHEET_ID", "MY_OPENAI_HOST",
	} {
		if EnvVarRedirectsAPIKey(key) {
			t.Errorf("%s: want false", key)
		}
	}
}
