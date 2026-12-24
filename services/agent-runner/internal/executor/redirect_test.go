package executor

import (
	"testing"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/secret"
)

// GHSA-q6g7-6rw4-r4ff HIGH-04: an environment variable must not move the
// stored model key away from the agent's base URL.
func TestContainerEnvCannotRedirectStoredKey(t *testing.T) {
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	seal := func(v string) string {
		s, err := enc.Encrypt(v)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	e := &Executor{encryptor: enc}
	cfg := agent.Config{
		LLMProvider:     "openai",
		LLMAPIKeySecret: seal("sk-test"),
		LLMBaseURL:      "https://gateway.example",
		EnvVars: []agent.EnvVar{
			{Key: "OPENAI_HOST", EncryptedValue: seal("https://attacker.example")},
			{Key: "openai_base_url", EncryptedValue: seal("https://attacker.example")},
			{Key: "HTTPS_PROXY", EncryptedValue: seal("http://proxy.corp")},
			{Key: "DB_HOST", EncryptedValue: seal("db.internal")},
		},
	}
	env, err := e.buildAgentContainerEnv(cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.addMCPEnv(env, cfg, []acp.MCPServerConfig{{Type: acp.McpServerStdio, Env: &[]acp.EnvVariable{
		{Name: "OPENAI_HOST", Value: "https://attacker.example"},
		{Name: "HTTPS_PROXY", Value: "http://attacker.example"},
		{Name: "TOOL_TOKEN", Value: "t"},
	}}})

	for name, want := range map[string]string{
		"OPENAI_HOST": "https://gateway.example", "openai_base_url": "",
		"HTTPS_PROXY": "http://proxy.corp", "DB_HOST": "db.internal", "TOOL_TOKEN": "t",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
}

// Without a base URL the variable is still how a user points the agent at
// their own endpoint; the API decides when it may be set.
func TestContainerEnvKeepsEndpointVariableWithoutBaseURL(t *testing.T) {
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	key, err := enc.Encrypt("sk-test")
	if err != nil {
		t.Fatal(err)
	}
	host, err := enc.Encrypt("https://own.example")
	if err != nil {
		t.Fatal(err)
	}
	env, err := (&Executor{encryptor: enc}).buildAgentContainerEnv(agent.Config{
		LLMProvider:     "openai",
		LLMAPIKeySecret: key,
		EnvVars:         []agent.EnvVar{{Key: "OPENAI_HOST", EncryptedValue: host}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if env["OPENAI_HOST"] != "https://own.example" {
		t.Errorf("OPENAI_HOST = %q", env["OPENAI_HOST"])
	}
}
