package executor

import (
	"testing"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/secret"
)

func buildEnvForTest(t *testing.T, provider, baseURL string) map[string]string {
	t.Helper()
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	sec, err := enc.Encrypt("sk-test")
	if err != nil {
		t.Fatal(err)
	}
	e := &Executor{encryptor: enc}
	env, err := e.buildAgentContainerEnv(agent.Config{
		AgentType:       agent.AgentTypeLLM,
		LLMProvider:     provider,
		LLMModel:        "m",
		LLMAPIKeySecret: sec,
		LLMBaseURL:      baseURL,
	})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestBuildAgentContainerEnv_AnthropicBaseURLUsesAnthropicHost(t *testing.T) {
	env := buildEnvForTest(t, "anthropic", "http://gw.example")
	if env["ANTHROPIC_HOST"] != "http://gw.example" {
		t.Errorf("ANTHROPIC_HOST = %q, want the base url", env["ANTHROPIC_HOST"])
	}
	if _, ok := env["OPENAI_HOST"]; ok {
		t.Errorf("OPENAI_HOST should be unset for anthropic")
	}
}

func TestBuildAgentContainerEnv_AnthropicWithoutBaseURLKeepsDefault(t *testing.T) {
	env := buildEnvForTest(t, "anthropic", "")
	if _, ok := env["ANTHROPIC_HOST"]; ok {
		t.Errorf("ANTHROPIC_HOST should be unset")
	}
}

func TestBuildAgentContainerEnv_OpenAIBaseURLStillUsesOpenAIHost(t *testing.T) {
	env := buildEnvForTest(t, "openai", "http://gw.example")
	if env["OPENAI_HOST"] != "http://gw.example" {
		t.Errorf("OPENAI_HOST = %q", env["OPENAI_HOST"])
	}
}

func TestBuildAgentContainerEnv_AppTitleOnlyForTrustedRouter(t *testing.T) {
	env := buildEnvForTest(t, "trustedrouter", "https://api.trustedrouter.com")
	if env["OPENAI_CUSTOM_HEADERS"] != "X-Title=Paca" {
		t.Errorf("OPENAI_CUSTOM_HEADERS = %q, want X-Title=Paca", env["OPENAI_CUSTOM_HEADERS"])
	}
	for _, provider := range []string{"openai", "martllm"} {
		env := buildEnvForTest(t, provider, "http://gw.example")
		if v, ok := env["OPENAI_CUSTOM_HEADERS"]; ok {
			t.Errorf("OPENAI_CUSTOM_HEADERS = %q for %s, want unset", v, provider)
		}
	}
}
