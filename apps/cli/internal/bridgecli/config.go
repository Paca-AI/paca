package bridgecli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type agentTarget struct {
	id        string
	token     string
	workspace string
}

type bridgeConfig struct {
	server        string
	agents        []agentTarget
	allowInsecure bool
}

type configFile struct {
	Server string      `json:"server"`
	Agents []agentFile `json:"agents"`
}

type agentFile struct {
	ID        string `json:"agent_id"`
	TokenFile string `json:"token_file"`
	Workspace string `json:"workspace"`
}

var agentIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// loadConfig validates every agent before the caller starts any connection.
func loadConfig(path string) (bridgeConfig, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return bridgeConfig{}, fmt.Errorf("resolve bridge config path: %w", err)
	}
	file, err := os.Open(path)
	if err != nil {
		return bridgeConfig{}, fmt.Errorf("open bridge config: %w", err)
	}
	defer func() { _ = file.Close() }()

	var source configFile
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&source); err != nil {
		return bridgeConfig{}, fmt.Errorf("decode bridge config: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return bridgeConfig{}, errors.New("bridge config must contain exactly one JSON object")
	}

	server, err := url.Parse(source.Server)
	if err != nil || server.Hostname() == "" || server.User != nil {
		return bridgeConfig{}, errors.New("bridge config server must be a URL with a host and no user info")
	}
	switch server.Scheme {
	case "http", "https", "ws", "wss":
	default:
		return bridgeConfig{}, errors.New("bridge config server must use http, https, ws, or wss")
	}
	if len(source.Agents) == 0 {
		return bridgeConfig{}, errors.New("bridge config requires at least one agent")
	}

	dir := filepath.Dir(path)
	result := bridgeConfig{server: source.Server, agents: make([]agentTarget, 0, len(source.Agents))}
	seen := make(map[string]struct{}, len(source.Agents))
	for index, agent := range source.Agents {
		if !agentIDPattern.MatchString(agent.ID) {
			return bridgeConfig{}, fmt.Errorf("agent %d: agent_id must be a UUID", index+1)
		}
		id := strings.ToLower(agent.ID)
		if _, exists := seen[id]; exists {
			return bridgeConfig{}, fmt.Errorf("duplicate agent_id %s", id)
		}
		seen[id] = struct{}{}
		target, err := loadAgentTarget(dir, id, agent)
		if err != nil {
			return bridgeConfig{}, fmt.Errorf("agent %s: %w", id, err)
		}
		result.agents = append(result.agents, target)
	}
	return result, nil
}

func loadAgentTarget(dir, id string, agent agentFile) (agentTarget, error) {
	if agent.Workspace == "" {
		return agentTarget{}, errors.New("workspace is required")
	}

	workspace := resolveConfigPath(dir, agent.Workspace)
	info, err := os.Stat(workspace)
	if err != nil {
		return agentTarget{}, fmt.Errorf("open workspace: %w", err)
	}
	if !info.IsDir() {
		return agentTarget{}, errors.New("workspace must be a directory")
	}

	// Without a token file the agent connects with its sign-in on this
	// computer (paca agent login).
	if agent.TokenFile == "" {
		return agentTarget{id: id, workspace: workspace}, nil
	}

	tokenBytes, err := os.ReadFile(resolveConfigPath(dir, agent.TokenFile))
	if err != nil {
		return agentTarget{}, fmt.Errorf("read token_file: %w", err)
	}
	token := strings.TrimSpace(string(tokenBytes))
	if token == "" {
		return agentTarget{}, errors.New("token_file is empty")
	}
	return agentTarget{id: id, workspace: workspace, token: token}, nil
}

func resolveConfigPath(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}
