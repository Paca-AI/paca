package bridgecli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	agentA = "550e8400-e29b-41d4-a716-446655440000"
	agentB = "550e8400-e29b-41d4-a716-446655440001"
)

func writeFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func configFixture(t *testing.T, server string) (string, configFile) {
	t.Helper()
	dir := t.TempDir()
	source := configFile{Server: server}
	for _, id := range []string{agentA, agentB} {
		workspace := "workspace-" + id
		if err := os.Mkdir(filepath.Join(dir, workspace), 0o700); err != nil {
			t.Fatal(err)
		}
		tokenFile := id + ".token"
		writeFixture(t, filepath.Join(dir, tokenFile), "test-token-"+id+"\n")
		source.Agents = append(source.Agents, agentFile{ID: id, Workspace: workspace, TokenFile: tokenFile})
	}
	return filepath.Join(dir, "agents.json"), source
}

func writeConfig(t *testing.T, path string, source configFile) {
	t.Helper()
	data, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, path, string(data))
}

func TestLoadConfigRejectsInvalidAgents(t *testing.T) {
	tests := []struct {
		name   string
		change func(*configFile)
		want   string
	}{
		{"empty agent list", func(c *configFile) { c.Agents = nil }, "requires at least one agent"},
		{"duplicate identity", func(c *configFile) { c.Agents[1].ID = strings.ToUpper(agentA) }, "duplicate agent_id"},
		{"invalid identity", func(c *configFile) { c.Agents[1].ID = "name" }, "agent_id must be a UUID"},
		{"missing workspace", func(c *configFile) { c.Agents[1].Workspace = "missing" }, "open workspace"},
		{"missing token file", func(c *configFile) { c.Agents[1].TokenFile = "missing" }, "read token_file"},
		{"invalid server", func(c *configFile) { c.Server = "paca.example.com" }, "server must be a URL"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path, source := configFixture(t, "https://paca.example.com")
			test.change(&source)
			writeConfig(t, path, source)
			config, err := loadConfig(path)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("loadConfig error = %v, want %q", err, test.want)
			}
			if len(config.agents) != 0 {
				t.Fatal("an invalid profile must not yield a partial set of agents")
			}
		})
	}
}

func TestConfigRejectsAmbiguousCLIArguments(t *testing.T) {
	tests := [][]string{
		{"run", "--config", "unused.json", "--agent-id", agentA},
		{"run", "--config", ""},
		{"run", "--config", "unused.json", "extra"},
	}
	for _, args := range tests {
		if status := Main(t.Context(), args, Options{Version: "test", Stderr: io.Discard}); status != 2 {
			t.Fatalf("%v exit status = %d, want 2", args, status)
		}
	}
}
