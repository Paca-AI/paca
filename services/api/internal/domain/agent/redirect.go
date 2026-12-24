package agentdom

import "regexp"

// A caller who cannot read a stored secret must not be able to choose where it
// is sent: whatever changes a secret's destination has to carry the secret
// again, or drop it. These are data rules, not authorization.

// endpointEnvVarPattern matches the variables a model SDK reads its endpoint
// from, such as OPENAI_HOST or ANTHROPIC_BASE_URL. Keep in sync with
// services/agent-runner/internal/executor/redirect.go.
var endpointEnvVarPattern = regexp.MustCompile(`(?i)^(AI_GATEWAY|AIMLAPI|ANTHROPIC|AWS|AZURE|BEDROCK|CEREBRAS|CODEX|COHERE|DASHSCOPE|DEEPSEEK|FIREWORKS|FRIENDLI|GEMINI|GOOGLE|GOOSE|GROQ|INCEPTION|LITELLM|MINIMAX|MISTRAL|MOONSHOT|NOVITA|NVIDIA|OLLAMA|OPENAI|OPENCODE|OPENROUTER|OVHCLOUD|PERPLEXITY|TOGETHER|XAI|ZHIPU)(_[A-Z0-9]+)*_(HOST|BASE|BASE_URL|API_BASE|ENDPOINT|ENDPOINT_URL[A-Z0-9_]*|URL)$`)

// transportEnvVarPattern matches the variables that route outgoing requests
// through another server, or change whose certificate is trusted.
var transportEnvVarPattern = regexp.MustCompile(`(?i)^(HTTPS?_PROXY|ALL_PROXY|NODE_TLS_REJECT_UNAUTHORIZED|NODE_EXTRA_CA_CERTS|SSL_CERT_FILE|SSL_CERT_DIR|REQUESTS_CA_BUNDLE|CURL_CA_BUNDLE|CODEX_CA_CERTIFICATE)$`)

// EnvVarRedirectsAPIKey reports whether an environment variable named key can
// change where the agent's model API key is sent.
func EnvVarRedirectsAPIKey(key string) bool {
	return endpointEnvVarPattern.MatchString(key) || transportEnvVarPattern.MatchString(key)
}

// HasStoredAPIKey reports whether a model API key is stored for the agent.
func (a *Agent) HasStoredAPIKey() bool {
	return a.LLMAPIKeySecret != "" || a.CLIAPIKeySecret != ""
}
