package executor

import (
	"testing"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/hooks"
	"github.com/Paca-AI/agent-runner/internal/secret"
)

func buildEnvWithHooks(t *testing.T, hookList []hooks.Hook) map[string]string {
	t.Helper()
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	encryptedKey, err := enc.Encrypt("sk-test")
	if err != nil {
		t.Fatal(err)
	}
	e := &Executor{encryptor: enc}
	env, err := e.buildAgentContainerEnv(agent.Config{
		AgentType:       agent.AgentTypeLLM,
		LLMProvider:     "openai",
		LLMModel:        "m",
		LLMAPIKeySecret: encryptedKey,
		Hooks:           hookList,
	})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestBuildAgentContainerEnv_SetsApproveForToolBeforeHooks(t *testing.T) {
	env := buildEnvWithHooks(t, []hooks.Hook{{
		ID:      "gate",
		Event:   hooks.EventToolCallBefore,
		Command: "check",
		Enabled: true,
	}})
	if env["GOOSE_MODE"] != "approve" {
		t.Fatalf("GOOSE_MODE = %q, want approve", env["GOOSE_MODE"])
	}
}

func TestBuildAgentContainerEnv_LeavesGooseModeWithoutBlockingHooks(t *testing.T) {
	tests := []struct {
		name  string
		hooks []hooks.Hook
	}{
		{name: "no hooks"},
		{name: "disabled tool hook", hooks: []hooks.Hook{{Event: hooks.EventToolCallBefore, Enabled: false}}},
		{name: "non-tool hook", hooks: []hooks.Hook{{Event: hooks.EventTurnStart, Enabled: true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := buildEnvWithHooks(t, tt.hooks)
			if got, ok := env["GOOSE_MODE"]; ok {
				t.Fatalf("GOOSE_MODE = %q, want unset", got)
			}
		})
	}
}
