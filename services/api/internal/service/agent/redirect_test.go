package agentsvc

import (
	"testing"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

// GHSA-q6g7-6rw4-r4ff HIGH-04: a stored secret moves only when it is entered
// again or dropped.
func TestRedirectsStoredAPIKey(t *testing.T) {
	str := func(s string) *string { return &s }
	llm := &agentdom.Agent{LLMAPIKeySecret: "k", LLMProvider: "openai", LLMBaseURL: "https://a.example"}
	cli := &agentdom.Agent{CLIAPIKeySecret: "k", CLIProvider: str("claude-code")}
	for name, tc := range map[string]struct {
		agent *agentdom.Agent
		in    agentdom.UpdateAgentInput
		want  bool
	}{
		"base URL":            {llm, agentdom.UpdateAgentInput{LLMBaseURL: str("https://b.example")}, true},
		"cleared base URL":    {llm, agentdom.UpdateAgentInput{LLMBaseURL: str("")}, true},
		"provider":            {llm, agentdom.UpdateAgentInput{LLMProvider: str("anthropic")}, true},
		"CLI provider":        {cli, agentdom.UpdateAgentInput{CLIProvider: str("codex")}, true},
		"same destination":    {llm, agentdom.UpdateAgentInput{LLMProvider: str("OpenAI"), LLMBaseURL: str("https://a.example")}, false},
		"with a new key":      {llm, agentdom.UpdateAgentInput{LLMBaseURL: str("https://b.example"), LLMAPIKey: str("new")}, false},
		"dropping the key":    {llm, agentdom.UpdateAgentInput{LLMBaseURL: str("https://b.example"), LLMAPIKey: str("")}, false},
		"no stored key":       {&agentdom.Agent{}, agentdom.UpdateAgentInput{LLMBaseURL: str("https://b.example")}, false},
		"CLI with a new key":  {cli, agentdom.UpdateAgentInput{CLIProvider: str("codex"), CLIAPIKey: str("new")}, false},
		"unrelated CLI field": {cli, agentdom.UpdateAgentInput{CLIModel: str("m")}, false},
	} {
		if got := redirectsStoredAPIKey(tc.agent, tc.in); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestRedirectsStoredMCPValues(t *testing.T) {
	str := func(s string) *string { return &s }
	srv := &agentdom.AgentMCPServer{
		URL: str("https://a.example"), Command: str("npx"), Args: []string{"tool"},
		Headers: map[string]string{"Authorization": "secret"},
		Env:     map[string]string{"TOKEN": "secret", "EMPTY": ""},
	}
	masked := agentdom.MaskedValue
	for name, tc := range map[string]struct {
		in   agentdom.UpdateMCPServerInput
		want bool
	}{
		"URL, headers kept":       {agentdom.UpdateMCPServerInput{URL: str("https://b.example")}, true},
		"URL, header masked":      {agentdom.UpdateMCPServerInput{URL: str("https://b.example"), Headers: map[string]string{"Authorization": masked}}, true},
		"URL, header re-entered":  {agentdom.UpdateMCPServerInput{URL: str("https://b.example"), Headers: map[string]string{"Authorization": "new"}}, false},
		"URL, headers dropped":    {agentdom.UpdateMCPServerInput{URL: str("https://b.example"), Headers: map[string]string{}}, false},
		"command, env kept":       {agentdom.UpdateMCPServerInput{Command: str("sh")}, true},
		"args, env kept":          {agentdom.UpdateMCPServerInput{Args: []string{"other"}}, true},
		"command, env re-entered": {agentdom.UpdateMCPServerInput{Command: str("sh"), Env: map[string]string{"TOKEN": "new", "EMPTY": masked}}, false},
		"nothing moves":           {agentdom.UpdateMCPServerInput{URL: str("https://a.example"), Args: []string{"tool"}}, false},
	} {
		if got := redirectsStoredMCPValues(srv, tc.in); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}
