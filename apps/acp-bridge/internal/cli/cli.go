// Package cli is the `paca-acp-bridge run ...` entrypoint: flag/env
// parsing and signal handling, matching the old Python bridge's cli.py.
package cli

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Paca-AI/paca/apps/acp-bridge/internal/bridge"
	"github.com/Paca-AI/paca/apps/acp-bridge/internal/runner"
)

const usage = "usage: PACA_ACP_TOKEN=<token> paca-acp-bridge run --agent-id <id> --server <url> " +
	"[--workspace <path>] [--log-level <level>] [--session-scope <scope>] [--session-idle-minutes <n>] [--auth-method <id>]\n" +
	"       paca-acp-bridge run --config <file> [--log-level <level>] [--session-scope <scope>] [--session-idle-minutes <n>] [--auth-method <id>]\n" +
	"       paca-acp-bridge version"

// envOr returns os.Getenv(key) if set and non-empty, else fallback.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// envIntOr returns the integer in env var key, or fallback if unset/invalid.
func envIntOr(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

// Main is the CLI's entrypoint, returning the process exit code. version is
// this build's version string (see cmd/paca-acp-bridge/main.go), reported
// by `paca-acp-bridge version` and logged once at startup.
func Main(argv []string, version string) int {
	if len(argv) > 0 && (argv[0] == "version" || argv[0] == "--version") {
		fmt.Println("paca-acp-bridge " + version)
		return 0
	}
	if len(argv) == 0 || argv[0] != "run" {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}

	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	configPath := fs.String("config", "", "JSON configuration for running multiple ACP agents")
	agentID := fs.String("agent-id", os.Getenv("PACA_ACP_AGENT_ID"),
		"The ACP agent's id (or PACA_ACP_AGENT_ID)")
	// No default from the environment: flag usage output prints defaults.
	token := fs.String("token", "",
		"Deprecated, visible in the process list: set PACA_ACP_TOKEN instead")
	server := fs.String("server", os.Getenv("PACA_ACP_SERVER"),
		"Your Paca instance's base URL, e.g. https://paca.example.com (or PACA_ACP_SERVER)")
	cwd, _ := os.Getwd()
	workspace := fs.String("workspace", cwd,
		"Directory the ACP server operates on (default: current directory)")
	logLevel := fs.String("log-level", "INFO", "Log level: DEBUG, INFO, WARN, or ERROR")
	sessionScope := fs.String("session-scope", envOr("PACA_SESSION_SCOPE", runner.ScopeTask),
		"How conversations map to Claude Code sessions: task (default; one session per task, "+
			"context shared across a task's conversations), conversation (upstream; one per conversation), "+
			"or agent (one per agent). Or PACA_SESSION_SCOPE.")
	idleMinutes := fs.Int("session-idle-minutes", envIntOr("PACA_SESSION_IDLE_MINUTES", 30),
		"Reclaim a session after this many idle minutes (0 disables). Or PACA_SESSION_IDLE_MINUTES.")
	authMethod := fs.String("auth-method", os.Getenv("PACA_ACP_AUTH_METHOD"),
		"ACP authentication method id to use when the agent advertises one (or PACA_ACP_AUTH_METHOD); "+
			"default: the only advertised method, when there is exactly one")

	if err := fs.Parse(argv[1:]); err != nil {
		return 2
	}

	var useConfig, tokenFlag bool
	var conflicts []string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "config":
			useConfig = true
		case "agent-id", "token", "server", "workspace":
			conflicts = append(conflicts, "--"+f.Name)
		}
		tokenFlag = tokenFlag || f.Name == "token"
	})
	if !tokenFlag {
		*token = os.Getenv("PACA_ACP_TOKEN")
	}
	log := newLogger(*logLevel)

	var config bridgeConfig
	if useConfig {
		if *configPath == "" || fs.NArg() != 0 {
			fmt.Fprintln(os.Stderr, "error: --config requires a file path and accepts no positional arguments")
			return 2
		}
		if len(conflicts) > 0 {
			fmt.Fprintln(os.Stderr, "error: --config cannot be combined with "+strings.Join(conflicts, ", "))
			return 2
		}
		var err error
		config, err = loadConfig(*configPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 2
		}
	} else {
		if *agentID == "" || *token == "" {
			fmt.Fprintln(os.Stderr, "error: --agent-id (or PACA_ACP_AGENT_ID) and PACA_ACP_TOKEN are required")
			return 2
		}
		if *server == "" {
			fmt.Fprintln(os.Stderr,
				"error: --server is required (or PACA_ACP_SERVER) — e.g. https://your-paca-instance.example.com")
			return 2
		}
		config = bridgeConfig{
			server: *server,
			agents: []agentTarget{{id: *agentID, token: *token, workspace: *workspace}},
		}
	}

	// signal.NotifyContext, not the default SIGTERM-kills-immediately
	// behavior: a process manager stopping a backgrounded daemon sends
	// SIGTERM, and without this the connection (and whatever turn_status
	// was mid-flight) would be torn down with no chance to close cleanly
	// at all — this at least gives RunForever's own cleanup (closing the
	// WebSocket) a chance to run before the process exits.
	if tokenFlag {
		log.Warn("--token is deprecated: it is visible to other processes on this machine. " +
			"Set the PACA_ACP_TOKEN environment variable instead")
	}
	if err := protectProcess(); err != nil {
		log.Warn("could not hide the bridge's memory from other processes", "error", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return runBridges(ctx, config, version, runner.Config{
		Scope:       *sessionScope,
		IdleTimeout: time.Duration(*idleMinutes) * time.Minute,
		AuthMethod:  *authMethod,
	}, log)
}

func runBridges(ctx context.Context, config bridgeConfig, version string, settings runner.Config, log *slog.Logger) int {
	var workers sync.WaitGroup
	var failed atomic.Bool
	for _, agent := range config.agents {
		workers.Go(func() {
			agentLog := log.With("agent_id", agent.id)
			cfg := settings
			cfg.AgentID = agent.id
			agentLog.Info("paca-acp-bridge starting", "version", version, "workspace", agent.workspace,
				"session_scope", cfg.Scope, "session_idle_minutes", int(cfg.IdleTimeout/time.Minute))
			client := bridge.New(config.server, agent.id, agent.token, agent.workspace, agentLog,
				runner.New(agent.workspace, cfg, agentLog))
			if err := client.RunForever(ctx); err != nil && ctx.Err() == nil {
				agentLog.Error("bridge exited with error", "error", err)
				failed.Store(true)
			}
		})
	}
	workers.Wait()
	if failed.Load() {
		return 1
	}
	return 0
}

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToUpper(level) {
	case "DEBUG":
		lvl = slog.LevelDebug
	case "WARN", "WARNING":
		lvl = slog.LevelWarn
	case "ERROR":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))
}
