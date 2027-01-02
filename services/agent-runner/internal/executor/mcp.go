package executor

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

const pacaMCPBinPath = "/usr/bin/paca"

// buildMCPServers mirrors builder.py's build_mcp_config: the agent's own
// configured servers first, with the built-in Paca MCP server always
// appended last so it can't be overridden by a same-named user entry.
//
// The wire shape here is verified against ACP's real schema.json
// ($defs.McpServer — a Rust internally-tagged enum requiring a "type"
// discriminator, with env as an array of {name,value} pairs, not a JSON
// object) — an earlier, hand-guessed version of this function that omitted
// both made goose serve's session/new hang forever rather than return an
// error.
//
// User-configured "oauth"-transport servers (agent.MCPServer.Transport ==
// "oauth", the fourth value the agents_mcp_servers DB CHECK allows) have no
// direct equivalent in ACP's three-way stdio/http/sse enum and are skipped
// entirely for now — mapping OAuth to an http entry's bearer-token header
// wasn't attempted this pass.
func (e *Executor) buildMCPServers(trigger agent.Trigger, cfg agent.Config) []acp.MCPServerConfig {
	if cfg.AgentType == agent.AgentTypeProviderCLI {
		// Goose ignores its own ACP-level extension/MCP-server config
		// entirely once a CLI provider is active (see
		// internal/executor/providercli's package doc comment) — building
		// this list would be wasted work whose result is silently
		// discarded. A provider_cli agent's MCP servers instead reach the
		// model via syncProviderCLIConfig, written into the underlying
		// CLI's own config files.
		return nil
	}
	servers := make([]acp.MCPServerConfig, 0, len(cfg.MCPServers)+1)
	for _, s := range cfg.MCPServers {
		if !s.IsEnabled {
			continue
		}
		switch s.Transport {
		case "stdio":
			args := s.Args
			if args == nil {
				args = []string{}
			}
			userEnv := envMapToList(s.Env)
			servers = append(servers, acp.MCPServerConfig{
				Type:    acp.McpServerStdio,
				Name:    s.ServerName,
				Command: s.Command,
				Args:    &args,
				Env:     &userEnv,
			})
		case "http":
			headers := headersMapToList(s.Headers)
			servers = append(servers, acp.MCPServerConfig{
				Type:    acp.McpServerHTTP,
				Name:    s.ServerName,
				URL:     s.URL,
				Headers: &headers,
			})
		case "sse":
			headers := headersMapToList(s.Headers)
			servers = append(servers, acp.MCPServerConfig{
				Type:    acp.McpServerSSE,
				Name:    s.ServerName,
				URL:     s.URL,
				Headers: &headers,
			})
			// "oauth": skipped — see doc comment above.
		}
	}

	command, args, env, ok := e.pacaMCPServerCommandAndEnv(trigger, cfg)
	if !ok {
		return servers
	}
	pacaEnv := envMapToList(env)
	servers = append(servers, acp.MCPServerConfig{
		Type:    acp.McpServerStdio,
		Name:    "paca",
		Command: command,
		Args:    &args,
		Env:     &pacaEnv,
	})
	return servers
}

// pacaMCPServerCommandAndEnv resolves the built-in Paca MCP server's launch
// command/args and its PACA_*-prefixed env vars — shared between
// buildMCPServers' ACP-shaped entry (llm-type agents, appended to Goose's
// own session/new MCP list) and buildPacaMCPServerForCLI's agent.MCPServer-
// shaped entry (provider_cli agents, synced into the underlying CLI's own
// config — see syncProviderCLIConfig). ok is false when no AgentKeys issuer
// or PacaAPIURL is configured, or issuing the agent's key fails: the
// conditions under which neither caller should include this server.
func (e *Executor) pacaMCPServerCommandAndEnv(trigger agent.Trigger, cfg agent.Config) (command string, args []string, env map[string]string, ok bool) {
	if e.opts.AgentKeys == nil || e.opts.PacaAPIURL == "" {
		return "", nil, nil, false
	}
	keyCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	apiKey, err := e.opts.AgentKeys.APIKeyFor(keyCtx, cfg.ID)
	if err != nil {
		e.log.Warn("executor: failed to get the agent's API key; the Paca MCP server is omitted",
			"agent_id", cfg.ID, "error", err)
		return "", nil, nil, false
	}
	env = map[string]string{
		"PACA_API_KEY":     apiKey,
		"PACA_API_URL":     e.opts.PacaAPIURL,
		"PACA_GATEWAY_URL": e.opts.PacaGatewayURL,
		"PACA_AGENT_ID":    cfg.ID.String(),
		// The conversation this MCP server instance is running as part of —
		// always set (trigger.ConversationID is required, never uuid.Nil).
		"PACA_CONVERSATION_ID": trigger.ConversationID.String(),
	}
	if trigger.ProjectID != uuid.Nil {
		env["PACA_PROJECT_ID"] = trigger.ProjectID.String()
	}
	if trigger.ActorMemberID != nil {
		// The person who started this run, for ask_user_question's default
		// "owner" mention. Passed here because the conversation holding it is an
		// owner-private chat, which the agent API does not return.
		env["PACA_OWNER_MEMBER_ID"] = trigger.ActorMemberID.String()
	}
	if len(trigger.RepoPluginIDs) > 0 {
		// Read by apps/mcp's repo-tools.ts to scope list_repositories and
		// gate whether the repo tool set is shown to the agent at all — see
		// PacaConfig.repoPluginIds's doc comment there.
		env["PACA_REPO_PLUGIN_IDS"] = strings.Join(trigger.RepoPluginIDs, ",")
	}
	if trigger.Workdir != nil {
		// Only set for an environment-attached conversation (trigger.Workdir
		// is nil for an ephemeral one) — tells apps/mcp's clone_repository
		// where THIS conversation's actual working directory is, so its
		// default target dir (otherwise hardcoded to the ephemeral
		// sandbox's own /home/goose/repo — see DEFAULT_REPO_DIR's doc
		// comment there) resolves to the environment folder the agent was
		// actually attached to instead. Without this, an agent that calls
		// clone_repository without an explicit targetDir clones into the
		// wrong place even though session/new's own cwd was set correctly.
		env["PACA_WORKDIR"] = *trigger.Workdir
	}
	// Dev override: run the Paca MCP server from a locally-mounted apps/mcp
	// checkout (see sandbox.Config.MCPDevSourceDir /
	// sandbox.EnvironmentConfig.MCPDevSourceDir) instead of the image's
	// globally npm-installed @paca-ai/paca-mcp, so a local source change is
	// live on the next conversation without an npm publish + image rebuild.
	// /usr/bin/node is the same absolute-path requirement pacaMCPBinPath's
	// doc comment explains — ACP rejects a bare command name resolved via
	// PATH lookup.
	//
	// Applies to both ephemeral and environment-attached conversations:
	// both sandbox.Config (docker.Manager.Start) and
	// sandbox.EnvironmentConfig (docker.Manager.createAndStartEnvironment
	// Container, shared by CreateEnvironment/StartEnvironment's self-heal
	// recreate) bind-mount MCPDevSourceDir at sandbox.MCPDevMountPath on
	// the docker backend; the kubernetes backend rejects a non-empty
	// MCPDevSourceDir outright in both Manager.Start and
	// Manager.CreateEnvironment, so this path is never reachable there.
	// This used to be ephemeral-only — using the dev command path for an
	// environment-attached conversation while only the ephemeral path had
	// the bind mount pointed /usr/bin/node at a file that was never
	// mounted into that container, so the "paca" MCP subprocess failed to
	// start at all, silently zeroing out its tools with no protocol-level
	// error (same "Tool 'X' not found" symptom
	// recreateEnvironmentIfMissingEnv's PACA_API_KEY sibling bug produces,
	// for an unrelated reason) — fixed by adding the missing mount instead
	// of leaving the gate in place, so local apps/mcp iteration works the
	// same way for both conversation kinds. The npm-installed
	// pacaMCPBinPath, by contrast, is baked into every image regardless of
	// backend, so it always exists.
	command, args = pacaMCPBinPath, []string{}
	if e.opts.MCPDevSourceDir != "" {
		command = "/usr/bin/node"
		args = []string{sandbox.MCPDevMountPath + "/build/index.js"}
	}
	return command, args, env, true
}

// buildPacaMCPServerForCLI is buildMCPServers' provider_cli counterpart:
// the built-in Paca MCP server as an agent.MCPServer entry, ready to append
// onto cfg.MCPServers before handing the combined list to a
// providercli.Adapter's SyncFiles — so a provider_cli agent gets the same
// Paca-platform tools (task/comment context, read_conversation, repo
// tools, etc.) an llm-type agent's ACP session/new list gets, synced into
// the underlying CLI's own MCP config instead (Goose's own ACP-level list
// is ignored entirely once a CLI provider is active — see
// buildMCPServers' short-circuit and internal/executor/providercli's
// package doc comment). Returns ok=false under the identical condition
// pacaMCPServerCommandAndEnv does (e.opts.PacaAPIKey unset).
func (e *Executor) buildPacaMCPServerForCLI(trigger agent.Trigger, cfg agent.Config) (srv agent.MCPServer, ok bool) {
	command, args, env, ok := e.pacaMCPServerCommandAndEnv(trigger, cfg)
	if !ok {
		return agent.MCPServer{}, false
	}
	return agent.MCPServer{
		ServerName: "paca",
		Transport:  "stdio",
		Command:    command,
		Args:       args,
		Env:        env,
		IsEnabled:  true,
	}, true
}

// headersMapToList turns a server's configured headers into ACP's list form.
// Always non-nil: the http/sse variants of acp.MCPServerConfig require the
// `headers` field to be present (see acp.MCPServerConfig.Headers). Sorted by
// name so the JSON sent to goose is stable across runs.
func headersMapToList(headers map[string]string) []acp.HTTPHeader {
	out := make([]acp.HTTPHeader, 0, len(headers))
	for k, v := range headers {
		out = append(out, acp.HTTPHeader{Name: k, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func envMapToList(env map[string]string) []acp.EnvVariable {
	out := make([]acp.EnvVariable, 0, len(env))
	for k, v := range env {
		out = append(out, acp.EnvVariable{Name: k, Value: v})
	}
	return out
}
