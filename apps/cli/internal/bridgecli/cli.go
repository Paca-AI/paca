// Package bridgecli is "paca agent bridge": it connects ACP agents of Paca to
// coding CLIs on this computer. It still takes the command line of the
// paca-acp-bridge program it replaces.
package bridgecli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Paca-AI/paca/apps/cli/internal/acpclient"
	"github.com/Paca-AI/paca/apps/cli/internal/bridge"
	"github.com/Paca-AI/paca/apps/cli/internal/runner"
)

const usage = `Usage:
  paca agent bridge [<agent>] [flags]        run an agent signed in here (paca agent login)
  paca agent bridge --config <file> [flags]  run several agents
  PACA_ACP_TOKEN=<token> paca agent bridge --agent-id <id> --server <url>
                                             run with a bridge token from the web app`

// SignIn is what is known about the agents signed in on this computer.
type SignIn interface {
	// Server is the server signed in to, or "".
	Server() string
	// Agents are the ids of the agents signed in to server.
	Agents(server string) []string
	// Find is the id of the signed-in agent with that handle or name, or "".
	Find(ctx context.Context, server, ref string) (string, error)
	// Credential connects as an agent that is signed in.
	Credential(server, agentID string) bridge.Credential
	// MCPServers is what the sessions of a signed-in agent run to reach Paca.
	MCPServers(server, agentID string) func(projectID, conversationID string) []acpclient.MCPServer
	// Env is added to the coding CLI's environment, so that paca run by the
	// agent acts as the agent.
	Env(server, agentID string) []string
}

// Options are what Main needs beside its arguments.
type Options struct {
	Version string
	SignIn  SignIn
	Stderr  io.Writer
}

type noSignIn struct{}

func (noSignIn) Server() string         { return "" }
func (noSignIn) Agents(string) []string { return nil }
func (noSignIn) Find(context.Context, string, string) (string, error) {
	return "", nil
}
func (noSignIn) Credential(string, string) bridge.Credential { return nil }
func (noSignIn) Env(string, string) []string                 { return nil }
func (noSignIn) MCPServers(string, string) func(string, string) []acpclient.MCPServer {
	return nil
}

// envOr returns the first of the variables that is set, else fallback.
func envOr(fallback string, keys ...string) string {
	for _, key := range keys {
		if v := os.Getenv(key); v != "" {
			return v
		}
	}
	return fallback
}

// envBool reports whether env var key is set to a true value ("1", "true", ...).
func envBool(key string) bool {
	v, err := strconv.ParseBool(os.Getenv(key))
	return err == nil && v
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

// Main runs the bridge until ctx is done and returns the exit code.
func Main(ctx context.Context, args []string, opts Options) int {
	if opts.SignIn == nil {
		opts.SignIn = noSignIn{}
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	fail := func(format string, a ...any) int {
		_, _ = fmt.Fprintf(opts.Stderr, "error: "+format+"\n", a...)
		return 2
	}
	// The old program took "run" before its flags.
	if len(args) > 0 && args[0] == "run" {
		args = args[1:]
	}

	fs := flag.NewFlagSet("bridge", flag.ContinueOnError)
	fs.SetOutput(opts.Stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(opts.Stderr, usage+"\n\nFlags:")
		fs.PrintDefaults()
	}
	configPath := fs.String("config", "", "JSON configuration for running multiple ACP agents")
	var agentID string
	fs.StringVar(&agentID, "agent-id", "", "the ACP agent's id (or PACA_ACP_AGENT_ID)")
	fs.StringVar(&agentID, "agent", "", "same as --agent-id")
	// No default from the environment: flag usage output prints defaults.
	token := fs.String("token", "",
		"deprecated, visible in the process list: set PACA_ACP_TOKEN instead")
	server := fs.String("server", envOr("", "PACA_ACP_SERVER", "PACA_API_URL"),
		"your Paca instance's URL (or PACA_ACP_SERVER)")
	cwd, _ := os.Getwd()
	workspace := fs.String("workspace", cwd, "directory the coding CLI works in")
	logLevel := fs.String("log-level", "INFO", "log level: DEBUG, INFO, WARN or ERROR")
	sessionScope := fs.String("session-scope", envOr(runner.ScopeTask, "PACA_SESSION_SCOPE"),
		"how conversations map to coding sessions: task (one per task), conversation or agent (or PACA_SESSION_SCOPE)")
	idleMinutes := fs.Int("session-idle-minutes", envIntOr("PACA_SESSION_IDLE_MINUTES", 30),
		"reclaim a session after this many idle minutes, 0 to never (or PACA_SESSION_IDLE_MINUTES)")
	authMethod := fs.String("auth-method", os.Getenv("PACA_ACP_AUTH_METHOD"),
		"ACP authentication method to use when the coding CLI offers several (or PACA_ACP_AUTH_METHOD)")
	allowInsecure := fs.Bool("allow-insecure", envBool("PACA_ACP_ALLOW_INSECURE"),
		"allow an unencrypted http:// or ws:// server on another machine, where the credentials and all "+
			"conversation traffic can be read on the network (or PACA_ACP_ALLOW_INSECURE=1)")
	noMCP := fs.Bool("no-mcp", false, "do not give the coding CLI the Paca MCP server")

	// The agent id may come before the flags.
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}

	var useConfig, tokenFlag bool
	var conflicts []string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "config":
			useConfig = true
		case "agent-id", "agent", "token", "workspace":
			conflicts = append(conflicts, "--"+f.Name)
		case "server":
			conflicts = append(conflicts, "--server")
		}
		tokenFlag = tokenFlag || f.Name == "token"
	})
	if !tokenFlag {
		*token = os.Getenv("PACA_ACP_TOKEN")
	}
	log := newLogger(opts.Stderr, *logLevel)

	var config bridgeConfig
	if useConfig {
		if *configPath == "" || len(positional) != 0 {
			return fail("--config requires a file path and accepts no positional arguments")
		}
		if len(conflicts) > 0 {
			return fail("--config cannot be combined with %s", strings.Join(conflicts, ", "))
		}
		var err error
		if config, err = loadConfig(*configPath); err != nil {
			return fail("%v", err)
		}
	} else {
		if len(positional) > 1 || (len(positional) == 1 && agentID != "") {
			return fail("give one agent id")
		}
		if len(positional) == 1 {
			agentID = positional[0]
		}
		if *server == "" {
			*server = opts.SignIn.Server()
		}
		if *server == "" {
			return fail("--server is required (or PACA_ACP_SERVER), e.g. https://paca.example.com")
		}
		*server = strings.TrimRight(*server, "/")
		if agentID == "" {
			agentID = envOr("", "PACA_ACP_AGENT_ID", "PACA_AGENT_ID")
		}
		if agentID == "" {
			switch signed := opts.SignIn.Agents(*server); len(signed) {
			case 0:
				return fail("which agent? sign one in with: paca agent login <agent>")
			case 1:
				agentID = signed[0]
			default:
				return fail("several agents are signed in; name one of: %s", strings.Join(signed, ", "))
			}
		}
		config = bridgeConfig{
			server: *server,
			agents: []agentTarget{{id: agentID, token: *token, workspace: *workspace}},
		}
	}

	config.server = strings.TrimRight(config.server, "/")
	if err := bridge.CheckServerURL(config.server, *allowInsecure); err != nil {
		return fail("%v", err)
	}
	if bridge.CheckServerURL(config.server, false) != nil {
		log.Warn("connecting without encryption: the credentials and all conversation traffic " +
			"can be read by anyone on the network path")
	}
	config.allowInsecure = *allowInsecure

	signed := opts.SignIn.Agents(config.server)
	for i, agent := range config.agents {
		if agent.token != "" || slices.Contains(signed, agent.id) {
			continue
		}
		// What was typed to sign in, a handle or name, names the agent too.
		id, err := opts.SignIn.Find(ctx, config.server, agent.id)
		if err != nil {
			return fail("looking for agent %s: %v", agent.id, err)
		}
		if id == "" {
			return fail("agent %s is not signed in: run paca agent login %s, or give its bridge token", agent.id, agent.id)
		}
		config.agents[i].id = id
	}

	if tokenFlag {
		log.Warn("--token is deprecated: it is visible to other processes on this machine. " +
			"Set the PACA_ACP_TOKEN environment variable instead")
	}
	if err := protectProcess(); err != nil {
		log.Warn("could not hide the bridge's memory from other processes", "error", err)
	}

	return runBridges(ctx, config, opts.Version, runner.Config{
		Scope:       *sessionScope,
		IdleTimeout: time.Duration(*idleMinutes) * time.Minute,
		AuthMethod:  *authMethod,
	}, log, signInFor(opts.SignIn, config.server, signed, *noMCP))
}

// prepare sets up how one agent connects and what its sessions are given.
type prepare func(agent agentTarget, settings *runner.Config) bridge.Credential

func signInFor(signIn SignIn, server string, signed []string, noMCP bool) prepare {
	return func(agent agentTarget, settings *runner.Config) bridge.Credential {
		isSigned := slices.Contains(signed, agent.id)
		if isSigned {
			settings.Env = signIn.Env(server, agent.id)
			if !noMCP {
				settings.MCPServers = signIn.MCPServers(server, agent.id)
			}
		}
		if agent.token != "" {
			return bridge.Token(agent.token)
		}
		return signIn.Credential(server, agent.id)
	}
}

func runBridges(ctx context.Context, config bridgeConfig, version string, settings runner.Config, log *slog.Logger, prepare prepare) int {
	var workers sync.WaitGroup
	var failed atomic.Bool
	for _, agent := range config.agents {
		workers.Go(func() {
			agentLog := log.With("agent_id", agent.id)
			cfg := settings
			cfg.AgentID = agent.id
			credential := prepare(agent, &cfg)
			agentLog.Info("paca agent bridge starting", "version", version, "workspace", agent.workspace,
				"session_scope", cfg.Scope, "session_idle_minutes", int(cfg.IdleTimeout/time.Minute))
			client := bridge.New(config.server, agent.id, credential, agent.workspace, agentLog,
				runner.New(agent.workspace, cfg, agentLog))
			client.AllowInsecure = config.allowInsecure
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

func newLogger(w io.Writer, level string) *slog.Logger {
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
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: lvl}))
}
