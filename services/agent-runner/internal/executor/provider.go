package executor

import "strings"

// providerAPIKeyEnvVar maps an agent's llm_provider to the env var Goose
// expects the API key under. Best-effort, covering the providers with an
// obvious single env var — llm_catalog.py's Python equivalent covers a much
// larger LiteLLM-backed catalog than this; extend this table as real agents
// hit an unmapped provider rather than trying to enumerate every provider
// up front.
//
// Every key below was cross-checked directly against aaif-goose/goose
// v1.51.0's own provider registry (crates/goose-providers/src/*.rs plus
// .../declarative/definitions/*.json, and crates/goose/src/providers for
// anthropic/openai/google/openrouter/xai, which predate the goose-providers
// crate split) — not assumed from data/llm_models.json, which had drifted
// badly from what Goose can actually run: it was inherited wholesale from a
// generic ~90-provider LiteLLM catalog mixing in non-chat services
// (image/TTS/STT/web-search) and provider ids Goose has never registered.
// data/llm_models.json was trimmed to match this table's keys (2026-09-15,
// alongside the Goose 1.46.0 -> 1.50.1 bump — see services/agent-server/
// Dockerfile) so every option the model picker offers actually routes
// somewhere real; see this table's `gooseProviderID` sibling below for the
// handful whose GOOSE_PROVIDER id differs from Paca's own llm_provider name.
//
// "bedrock" IS supported through its bearer-token auth mode: Goose's
// aws_bedrock provider reads AWS_BEARER_TOKEN_BEDROCK from the environment
// (see aaif-goose/goose v1.51.0's crates/goose/src/providers/bedrock.rs,
// which builds a bearer-auth Bedrock client when that token is present),
// and AWS_REGION can be supplied through the agent's own environment
// variables. Providers deliberately NOT added despite being real, working
// aaif-goose/goose providers: databricks, azure_foundry, snowflake,
// sagemaker, ollama (local), github_copilot. Each needs more than a single
// bearer-token env var to actually authenticate — a host+token pair with
// the host itself required (DATABRICKS_HOST, confirmed required in
// goose-providers/src/databricks.rs; AZURE_FOUNDRY_ENDPOINT likewise in
// azure_foundry.rs), an OAuth device-code flow (github_copilot), or no
// secret at all, just a reachable host (ollama, OLLAMA_HOST) — this table
// and resolveProviderEnv only ever plumb through one API-key env var, so
// wiring any of these up for real needs a broader mechanism, not a
// model-list correction. Unlike "cohere" below, there's no single key that
// would even partially authenticate one of these — sagemaker expects AWS
// SigV4 credentials, not an API key. They're left out of this map entirely
// rather than mapped to a var that can't work alone; all six were also
// removed from data/llm_models.json's picker for the same reason "cohere"
// was kept out of it below — selecting one today would otherwise silently
// misroute through the "openai" fallback with an unset OPENAI_API_KEY.
//
// "cohere" is kept here even though Goose cannot actually run it (verified
// directly against aaif-goose/goose: no dedicated Rust provider, no
// declarative JSON definition under crates/goose-providers/src/declarative/
// definitions/ — "cohere" only ever appears there as a model-name prefix
// under other aggregator providers, e.g. an OpenRouter-style
// "cohere/command-r..." model id, never as a standalone GOOSE_PROVIDER
// value). Unlike gemini/deepseek below, there's no id gooseProviderID could
// alias it to that would work — removing the entry instead would silently
// reroute a Cohere-configured agent through the generic openai fallback
// below with OPENAI_API_KEY (almost certainly unset for such an agent),
// trading a clear "unknown provider: cohere" failure for a confusing OpenAI
// auth error. Left as a dead end deliberately, same as the bedrock/
// databricks/etc. reasoning above — cohere was also dropped from
// data/llm_models.json's picker (2026-09-15) since there's no way to
// configure it that actually works.
var providerAPIKeyEnvVar = map[string]string{
	"anthropic":         "ANTHROPIC_API_KEY",
	"openai":            "OPENAI_API_KEY",
	"google":            "GOOGLE_API_KEY",
	"gemini":            "GOOGLE_API_KEY",
	"groq":              "GROQ_API_KEY",
	"mistral":           "MISTRAL_API_KEY",
	"cohere":            "COHERE_API_KEY",
	"deepseek":          "DEEPSEEK_API_KEY",
	"openrouter":        "OPENROUTER_API_KEY",
	"xai":               "XAI_API_KEY",
	"cerebras":          "CEREBRAS_API_KEY",
	"moonshot":          "MOONSHOT_API_KEY",
	"minimax":           "MINIMAX_API_KEY",
	"novita":            "NOVITA_API_KEY",
	"ovhcloud":          "OVHCLOUD_API_KEY",
	"perplexity":        "PERPLEXITY_API_KEY",
	"inception":         "INCEPTION_API_KEY",
	"vercel_ai_gateway": "AI_GATEWAY_API_KEY",
	"zai":               "ZHIPU_API_KEY",
	"fireworks_ai":      "FIREWORKS_API_KEY",
	"friendliai":        "FRIENDLI_API_KEY",
	"together_ai":       "TOGETHER_API_KEY",
	"nvidia_nim":        "NVIDIA_API_KEY",
	"dashscope":         "DASHSCOPE_API_KEY",
	"aiml":              "AIMLAPI_API_KEY",
	// "fluxionai" (fluxionai.world) is an AI API gateway that fronts several
	// upstream vendors' models (Claude, GPT, Gemini, Grok, GLM, Kimi, ...)
	// behind its own key. It exposes both an OpenAI-compatible
	// /v1/chat/completions route and an Anthropic-compatible /v1/messages
	// route (confirmed live: both 401 "API key required" rather than 404,
	// so both are real) — but this repo only has a working host-override
	// mechanism for the former (buildAgentContainerEnv's OPENAI_HOST
	// branch in executor.go, which only takes effect when GOOSE_PROVIDER
	// resolves to "openai"; there is no equivalent override for a
	// named/Anthropic-style provider like anthropic/zai/minimax). So
	// "fluxionai" is deliberately keyed to OPENAI_API_KEY and aliased to
	// "openai" below (gooseProviderID) rather than given its own
	// GOOSE_PROVIDER id or routed through the Messages path — see
	// data/llm_models.json's "fluxionai" entry, whose base_url
	// ("https://fluxionai.world", no path) is exactly what OPENAI_HOST
	// needs so Goose's own openai client resolves it to
	// {base_url}/v1/chat/completions.
	"fluxionai": "OPENAI_API_KEY",
	// "runcrate" (runcrate.ai) is an AI cloud with an OpenAI-compatible
	// inference API (/v1/chat/completions) for open-weight models. Like
	// "fluxionai" above it is not a Goose-native provider, so it is keyed to
	// OPENAI_API_KEY and aliased to "openai" below (gooseProviderID); its
	// data/llm_models.json base_url ("https://api.runcrate.ai", no path) is
	// what OPENAI_HOST needs so Goose's openai client resolves it to
	// {base_url}/v1/chat/completions.
	"runcrate": "OPENAI_API_KEY",
	// "aigrow" (aigrow.gg) is a gateway for Claude, GPT, Gemini and other
	// models behind one key. It takes the same route as "fluxionai" above:
	// OPENAI_API_KEY here, the "openai" alias below (gooseProviderID), and a
	// data/llm_models.json base_url without a path ("https://aigrow.gg") for
	// OPENAI_HOST. Goose's openai client then calls /v1/chat/completions, or
	// /v1/responses for the GPT-6 models; aigrow.gg serves both.
	"aigrow": "OPENAI_API_KEY",
	// "martllm" (martllm.com) is an OpenAI-compatible API for chat models
	// from Anthropic, Google, DeepSeek, Moonshot, Qwen, xAI and Z.ai behind
	// one key. Same route as "fluxionai" above: OPENAI_API_KEY here, the
	// "openai" alias below (gooseProviderID), and a data/llm_models.json
	// base_url without a path ("https://api.martllm.com") for OPENAI_HOST, so
	// Goose's openai client calls {base_url}/v1/chat/completions.
	"martllm": "OPENAI_API_KEY",
	// "gmicloud" (GMI Cloud, docs.gmicloud.ai) is an OpenAI-compatible
	// inference API. Same route as "fluxionai" above: OPENAI_API_KEY here,
	// the "openai" alias below (gooseProviderID), and a data/llm_models.json
	// base_url without a path ("https://api.gmi-serving.com") for
	// OPENAI_HOST, so Goose's openai client calls
	// {base_url}/v1/chat/completions.
	"gmicloud": "OPENAI_API_KEY",
	// "voight" (voight.xyz) is an OpenAI-compatible gateway with one key for
	// open and commercial models. Same route as "fluxionai" above:
	// OPENAI_API_KEY here, the "openai" alias below (gooseProviderID), and a
	// data/llm_models.json base_url without a path
	// ("https://gateway.voight.xyz") for OPENAI_HOST, so Goose's openai client
	// calls {base_url}/v1/chat/completions.
	"voight": "OPENAI_API_KEY",
	// "quicksilverpro" (quicksilverpro.io) is an OpenAI-compatible API with
	// one key for models from several vendors. Same route as "fluxionai"
	// above: OPENAI_API_KEY here, the "openai" alias below (gooseProviderID),
	// and a data/llm_models.json base_url without a path
	// ("https://api.quicksilverpro.io") for OPENAI_HOST. Goose's openai client
	// then calls /v1/chat/completions, or /v1/responses for the GPT-6 models;
	// quicksilverpro.io serves both.
	"quicksilverpro": "OPENAI_API_KEY",
	// "aiapi_network" (AI API, aiapi.network) is a hosted OpenAI-compatible
	// API for models from several labs. Same route as "fluxionai" above:
	// OPENAI_API_KEY here, the "openai" alias below (gooseProviderID), and a
	// data/llm_models.json base_url without a path
	// ("https://api.aiapi.network") for OPENAI_HOST. Goose's openai client
	// then calls /v1/chat/completions, or /v1/responses for the GPT-6 models;
	// api.aiapi.network serves both.
	"aiapi_network": "OPENAI_API_KEY",
	// "opencode" (OpenCode Zen) and "opencode_go" (OpenCode Go) are
	// Goose-native declarative providers (definitions opencode_zen.json /
	// opencode_go.json, both on Goose's openai engine) — both read the same
	// OPENCODE_API_KEY. "opencode" maps to Goose's "opencode_zen" id via
	// gooseProviderID below; "opencode_go" matches Goose's id verbatim.
	// OpenCode Go also requires a stable x-opencode-session header, which
	// Goose only started sending for opencode_go in v1.51.0 (PR #11944,
	// `session_id_header_override` in its definition) — hence the Goose pin
	// bump in services/agent-server/Dockerfile.
	"opencode":    "OPENCODE_API_KEY",
	"opencode_go": "OPENCODE_API_KEY",
	// "bedrock" uses AWS Bedrock's bearer-token (API key) auth mode; Goose's
	// aws_bedrock provider reads the token from AWS_BEARER_TOKEN_BEDROCK and
	// still requires a region (AWS_REGION) — see the provider table comment
	// above. The agent's API key field carries the Bedrock API key.
	"bedrock": "AWS_BEARER_TOKEN_BEDROCK",
}

// gooseProviderID translates a Paca llm_provider value onto the provider id
// Goose actually registers it under, for the cases where the two names
// diverge — an unmapped GOOSE_PROVIDER value here means every conversation
// for that provider fails to initialize its LLM provider at all. Every
// entry verified directly against aaif-goose/goose v1.51.0's source, not
// just its docs (which get this wrong — see the "gemini" entry's own
// history):
//   - "gemini" -> "google": Paca accepts "gemini" (matching the model
//     catalog's naming), but Goose's own provider registry
//     (crates/goose-providers/src/google.rs's GOOGLE_PROVIDER_NAME) calls it
//     "google". Confirmed via the provider's own source, not the public
//     docs site — a page claiming to be Goose's provider docs
//     (goose-docs.ai) asserted the internal id is "gemini" itself, which
//     doesn't match any of the three real Gemini-related provider names in
//     the source ("google", "gemini-cli", "gemini_oauth").
//   - "deepseek" -> "custom_deepseek": Goose's declarative provider
//     definition for DeepSeek (declarative/definitions/deepseek.json) is
//     registered under "custom_deepseek", not "deepseek".
//   - "fireworks_ai" -> "fireworks-ai": declarative/definitions/fireworks.json
//     registers a hyphen, not an underscore.
//   - "friendliai" -> "friendli", "together_ai" -> "together",
//     "nvidia_nim" -> "nvidia": Paca kept its own pre-existing catalog key
//     (avoiding a churn-only rename of any agent already configured with
//     the old value) where Goose's declarative definition file registers a
//     shorter or differently-punctuated id.
//   - "dashscope" -> "alibaba": Paca's key names the API product
//     (Alibaba's DashScope), Goose's declarative/definitions/alibaba.json
//     names the vendor; same DASHSCOPE_API_KEY either way.
//   - "aiml" -> "aimlapi": declarative/definitions/aimlapi.json; Paca's
//     shorter pre-existing key is kept as-is for the same no-churn reason
//     as friendliai/together_ai/nvidia_nim above.
//   - "fluxionai" -> "openai": not a Goose-native provider at all — this is
//     the deliberate "route through Goose's own openai client" case
//     explained above providerAPIKeyEnvVar's "fluxionai" entry, not a
//     same-vendor rename like the others in this list.
//   - "runcrate" -> "openai": same "route through Goose's own openai
//     client" case as "fluxionai" above.
//   - "aigrow" -> "openai": same "route through Goose's own openai client"
//     case as "fluxionai" above.
//   - "martllm" -> "openai": same "route through Goose's own openai
//     client" case as "fluxionai" above.
//   - "gmicloud" -> "openai": same "route through Goose's own openai
//     client" case as "fluxionai" above.
//   - "voight" -> "openai": same "route through Goose's own openai
//     client" case as "fluxionai" above.
//   - "quicksilverpro" -> "openai": same "route through Goose's own openai
//     client" case as "fluxionai" above.
//   - "aiapi_network" -> "openai": same "route through Goose's own openai
//     client" case as "fluxionai" above.
//   - "opencode" -> "opencode_zen": Goose's bundled OpenCode Zen
//     definition registers under "opencode_zen", not the catalog/provider
//     name "opencode" users know. "opencode_go" already matches Goose's
//     own id verbatim, so it needs no alias entry.
//   - "bedrock" -> "aws_bedrock": Goose's Bedrock provider registers under
//     BEDROCK_PROVIDER_NAME = "aws_bedrock" (crates/goose/src/providers/
//     bedrock.rs, v1.51.0), not the catalog/vendor name "bedrock".
var gooseProviderID = map[string]string{
	"gemini":         "google",
	"deepseek":       "custom_deepseek",
	"fireworks_ai":   "fireworks-ai",
	"friendliai":     "friendli",
	"together_ai":    "together",
	"nvidia_nim":     "nvidia",
	"dashscope":      "alibaba",
	"aiml":           "aimlapi",
	"fluxionai":      "openai",
	"runcrate":       "openai",
	"aigrow":         "openai",
	"martllm":        "openai",
	"gmicloud":       "openai",
	"voight":         "openai",
	"quicksilverpro": "openai",
	"aiapi_network":  "openai",
	"opencode":       "opencode_zen",
	"bedrock":        "aws_bedrock",
}

// resolveProviderEnv maps a Paca llm_provider value onto the Goose
// GOOSE_PROVIDER value and the env var its API key needs. Providers outside
// the table above fall back to routing through Goose's own "openai"
// provider with an explicit base URL — the same "treat as an OpenAI-
// compatible endpoint" fallback build_llm() uses in builder.py for
// providers outside its own catalog.
func resolveProviderEnv(llmProvider string) (gooseProvider, apiKeyEnvVar string) {
	provider := strings.ToLower(llmProvider)
	envVar, ok := providerAPIKeyEnvVar[provider]
	if !ok {
		return "openai", "OPENAI_API_KEY"
	}
	if alias, ok := gooseProviderID[provider]; ok {
		provider = alias
	}
	return provider, envVar
}
