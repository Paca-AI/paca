package executor

import (
	"context"
	"fmt"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

func (e *Executor) coldStart(ctx context.Context, turnCtx context.Context, cfg agent.Config, trigger agent.Trigger, fileSkills []agent.Skill) (*sandbox.Handle, *acp.Client, string, error) {
	containerEnv, err := e.buildAgentContainerEnv(cfg)
	if err != nil {
		return nil, nil, "", err
	}

	// Built before Start, not inline in the NewSession call below, so its
	// stdio servers' env (e.g. the built-in Paca MCP server's PACA_API_KEY)
	// can also be folded into containerEnv here — session/new's
	// _meta.enabledExtensions mechanism (see acp.GooseExtension's doc
	// comment) only accepts a stdio mcp server's env as *names* referencing
	// values already present in the container's own OS environment, not
	// inline values, so those values have to land in containerEnv too, not
	// only in the MCPServerConfig entries themselves.
	mcpServers := e.buildMCPServers(trigger, cfg)
	e.addMCPEnv(containerEnv, cfg, mcpServers)

	gitName := cfg.GitCommitterName
	if gitName == "" {
		gitName = "paca-agent"
	}
	gitEmail := cfg.GitCommitterEmail
	if gitEmail == "" {
		gitEmail = "280579135+paca-agent@users.noreply.github.com"
	}

	handle, err := e.sandboxMgr.Start(ctx, sandbox.Config{
		ConversationID:    trigger.ConversationID.String(),
		Image:             e.opts.Image,
		Env:               containerEnv,
		GitCommitterName:  gitName,
		GitCommitterEmail: gitEmail,
		MCPDevSourceDir:   e.opts.MCPDevSourceDir,
		DockerEnabled:     cfg.DockerEnabled,
	})
	if err != nil {
		return nil, nil, "", sandboxStartError{fmt.Errorf("executor: start sandbox: %w", err)}
	}

	// Written before Initialize/NewSession, not after — Goose's own skills
	// platform extension discovers SKILL.md files from disk (see skills.go's
	// package doc comment), so they must already be there before anything
	// that might read them, not just before the first Prompt call.
	skillsTar, err := buildSkillsTar(fileSkills)
	if err != nil {
		return handle, nil, "", fmt.Errorf("executor: build skills tar: %w", err)
	}
	if skillsTar != nil {
		if err := e.sandboxMgr.CopyToContainer(ctx, handle.ContainerID, sandboxWorkdir, skillsTar); err != nil {
			return handle, nil, "", fmt.Errorf("executor: write skills to sandbox: %w", err)
		}
	}

	// Same "before Initialize" timing as the skills tar above, and for the
	// same reason: goose's default system.md template renders .goosehints
	// unconditionally into the real system-role message on every turn (see
	// hints.go's buildGooseHints doc comment for how this was verified),
	// so it has to exist before anything that might trigger a render.
	hints := buildGooseHints(cfg, fileSkills)
	hintsTar, err := buildHintsTar(hints)
	if err != nil {
		return handle, nil, "", fmt.Errorf("executor: build goosehints tar: %w", err)
	}
	if hintsTar != nil {
		if err := e.sandboxMgr.CopyToContainer(ctx, handle.ContainerID, sandboxWorkdir, hintsTar); err != nil {
			return handle, nil, "", fmt.Errorf("executor: write goosehints to sandbox: %w", err)
		}
	}

	client := acp.NewClient(handle.BaseURL, handle.SecretKey, nil)
	e.configurePermissionGate(turnCtx, client, cfg, trigger, handle.ContainerID, false)
	if err := client.Initialize(turnCtx); err != nil {
		return handle, nil, "", fmt.Errorf("executor: acp initialize: %w", err)
	}

	sessionID, err := client.NewSession(turnCtx, sandboxWorkdir, mcpServers)
	if err != nil {
		// Initialize above already started client's connection-scoped SSE
		// reader goroutine (see client.go's Close doc comment) — dropping
		// client here by returning nil instead of it would otherwise leak
		// that goroutine until whatever eventually stops this sandbox
		// closes the underlying connection out from under it, rather than
		// being torn down cleanly the moment this turn actually fails.
		client.Close()
		return handle, nil, "", fmt.Errorf("executor: acp session/new: %w", err)
	}

	return handle, client, sessionID, nil
}

// configurePermissionGate installs tool.call.before hooks on client for llm
// agents. provider_cli runs Goose with GOOSE_MODE=auto and is intentionally
// excluded until it gets its own blocking design.
