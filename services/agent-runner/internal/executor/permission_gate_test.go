package executor

import (
	"testing"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/hooks"
	"github.com/Paca-AI/agent-runner/internal/secret"
)

func buildEnvWithConfig(t *testing.T, cfg agent.Config) map[string]string {
	t.Helper()
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	encryptedKey, err := enc.Encrypt("sk-test")
	if err != nil {
		t.Fatal(err)
	}
	cfg.AgentType = agent.AgentTypeLLM
	cfg.LLMProvider = "openai"
	cfg.LLMModel = "m"
	cfg.LLMAPIKeySecret = encryptedKey
	e := &Executor{encryptor: enc}
	env, err := e.buildAgentContainerEnv(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestBuildAgentContainerEnv_AlwaysUsesApproveForLLM(t *testing.T) {
	tests := []struct {
		name  string
		hooks []hooks.Hook
	}{
		{name: "tool hook", hooks: []hooks.Hook{{ID: "gate", Event: hooks.EventToolCallBefore, Command: "check", Enabled: true}}},
		{name: "disabled hook", hooks: []hooks.Hook{{Event: hooks.EventToolCallBefore, Enabled: false}}},
		{name: "non-tool hook", hooks: []hooks.Hook{{Event: hooks.EventTurnStart, Enabled: true}}},
		{name: "no hooks"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := buildEnvWithConfig(t, agent.Config{Hooks: tt.hooks})
			if env["GOOSE_MODE"] != "approve" {
				t.Fatalf("GOOSE_MODE = %q, want approve", env["GOOSE_MODE"])
			}
		})
	}
}

func TestBuildAgentContainerEnv_UserCannotOverrideGooseMode(t *testing.T) {
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	encryptedValue, err := enc.Encrypt("auto")
	if err != nil {
		t.Fatal(err)
	}
	env := buildEnvWithConfig(t, agent.Config{
		EnvVars: []agent.EnvVar{{Key: "GOOSE_MODE", EncryptedValue: encryptedValue}},
	})
	if env["GOOSE_MODE"] != "approve" {
		t.Fatalf("GOOSE_MODE = %q, want approve despite user env var", env["GOOSE_MODE"])
	}
}
