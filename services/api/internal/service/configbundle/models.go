package configbundle

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// RunnerModels checks LLM model availability against agent-runner's static
// catalogue (GET {baseURL}/llm/models, the same source the agent pages show).
type RunnerModels struct {
	baseURL string
	client  *http.Client
}

// NewRunnerModels builds the checker on the agent-runner base URL. A nil
// client gets a bounded default (the call must never hang the request).
func NewRunnerModels(baseURL string, client *http.Client) *RunnerModels {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &RunnerModels{baseURL: baseURL, client: client}
}

// HasModel reports whether provider lists model. An unreachable runner is an
// error (the caller turns it into a warning), not "model missing".
func (m *RunnerModels) HasModel(ctx context.Context, provider, model string) (bool, error) {
	if m.baseURL == "" {
		return false, fmt.Errorf("agent-runner URL is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.baseURL+"/llm/models", nil)
	if err != nil {
		return false, err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("agent-runner returned %s", resp.Status)
	}
	// {"<provider>": {"models": ["..."], "base_url": "..."}}
	var catalog map[string]struct {
		Models []string `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&catalog); err != nil {
		return false, err
	}
	p, ok := catalog[provider]
	if !ok {
		return false, nil
	}
	for _, name := range p.Models {
		if name == model {
			return true, nil
		}
	}
	return false, nil
}
