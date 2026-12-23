package executor

import (
	"regexp"

	"github.com/Paca-AI/agent-runner/internal/agent"
)

// A user-defined variable must not move the agent's stored model API key.
// The API rejects adding one while a key is stored; this covers rows saved
// before that rule and the variables of MCP servers. Keep the patterns in sync
// with services/api/internal/domain/agent/redirect.go.
var (
	endpointEnvVarPattern  = regexp.MustCompile(`(?i)^(AI_GATEWAY|AIMLAPI|ANTHROPIC|AWS|AZURE|BEDROCK|CEREBRAS|CODEX|COHERE|DASHSCOPE|DEEPSEEK|FIREWORKS|FRIENDLI|GEMINI|GOOGLE|GOOSE|GROQ|INCEPTION|LITELLM|MINIMAX|MISTRAL|MOONSHOT|NOVITA|NVIDIA|OLLAMA|OPENAI|OPENCODE|OPENROUTER|OVHCLOUD|PERPLEXITY|TOGETHER|XAI|ZHIPU)(_[A-Z0-9]+)*_(HOST|BASE|BASE_URL|API_BASE|ENDPOINT|ENDPOINT_URL[A-Z0-9_]*|URL)$`)
	transportEnvVarPattern = regexp.MustCompile(`(?i)^(HTTPS?_PROXY|ALL_PROXY|NODE_TLS_REJECT_UNAUTHORIZED|NODE_EXTRA_CA_CERTS|SSL_CERT_FILE|SSL_CERT_DIR|REQUESTS_CA_BUNDLE|CURL_CA_BUNDLE|CODEX_CA_CERTIFICATE)$`)
)

func hasStoredAPIKey(cfg agent.Config) bool {
	return cfg.LLMAPIKeySecret != "" || cfg.CLIAPIKeySecret != ""
}

// shadowsBaseURL reports whether an agent environment variable would compete
// with the agent's base URL, which decides where the stored key goes. Proxy and
// CA variables are left alone: a network may need them to reach that URL.
func shadowsBaseURL(cfg agent.Config, key string) bool {
	return hasStoredAPIKey(cfg) && cfg.LLMBaseURL != "" && endpointEnvVarPattern.MatchString(key)
}

// redirectsStoredKey reports whether an MCP server's variable would change
// where the stored key is sent. An MCP server never has a reason to.
func redirectsStoredKey(cfg agent.Config, key string) bool {
	return hasStoredAPIKey(cfg) &&
		(endpointEnvVarPattern.MatchString(key) || transportEnvVarPattern.MatchString(key))
}
