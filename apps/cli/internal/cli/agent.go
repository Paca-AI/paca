package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Paca-AI/paca/apps/cli/internal/acpclient"
	"github.com/Paca-AI/paca/apps/cli/internal/auth"
	"github.com/Paca-AI/paca/apps/cli/internal/bridge"
	"github.com/Paca-AI/paca/apps/cli/internal/bridgecli"
	"github.com/Paca-AI/paca/apps/cli/internal/client"
	"github.com/Paca-AI/paca/apps/cli/internal/config"
)

// LegacyBridgeArgs turns the arguments of paca-acp-bridge into paca's.
func LegacyBridgeArgs(args []string) []string {
	if len(args) == 1 && args[0] == "version" {
		return []string{"--version"}
	}
	return append([]string{"agent", "bridge"}, args...)
}

func (a *App) addAgentCommands(root *cobra.Command) {
	parent := group(root, "agent")

	var noBrowser bool
	login := &cobra.Command{
		Use:   "login <agent>",
		Short: "Sign this computer in as an agent that runs on it",
		Long: "Sign in as one ACP agent with OAuth, so that paca agent bridge needs no token\n" +
			"or API key. You approve it in the browser; that takes permission to manage the\n" +
			"agent. The sign-in acts as the agent, never as you.\n\n" +
			"<agent> is an id, or a handle or name when you are also signed in yourself.\n" +
			"For an agent of a project, give the project with --project.\n" +
			"Remove it with: paca auth logout --agent <id>",
		Example: "  paca agent login builder --project PACA\n" +
			"  paca agent login 9f1c...e2 --project 3ab0...11 --server https://paca.example.com",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return a.agentLogin(cmd, args[0], noBrowser) },
	}
	login.Flags().BoolVar(&noBrowser, "no-browser", false, "print the sign-in URL instead of opening it")

	run := &cobra.Command{
		Use:   "bridge [<agent>] [flags]",
		Short: "Connect agents to a coding CLI on this computer",
		Long: "Run ACP agents: take their work from Paca and give it to Claude Code, Codex,\n" +
			"Gemini CLI, OpenCode or Goose here. <agent> is an id, or the handle or name of\n" +
			"a signed-in agent. See paca agent bridge --help for flags.",
		// The bridge reads its own flags: it keeps the command line of the
		// paca-acp-bridge program.
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			code := bridgecli.Main(cmd.Context(), args, bridgecli.Options{Version: a.Version, SignIn: signIns{a}, Stderr: a.Err})
			if code != 0 {
				return exitCode(code)
			}
			return nil
		},
	}
	parent.AddCommand(login, run, a.agentAuthCommand())
}

// agentIdentity is GET /agents/me.
type agentIdentity struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Handle string `json:"handle"`
}

func (a *App) agentLogin(cmd *cobra.Command, ref string, noBrowser bool) error {
	ctx := cmd.Context()
	server, cfg, err := a.server()
	if errors.Is(err, client.ErrNotSignedIn) {
		return errors.New("which server? pass --server https://paca.example.com")
	}
	if err != nil {
		return err
	}
	a.warnPlainHTTP(server)
	agentID, projectID, err := a.findAgent(ctx, server, cfg, ref)
	if err != nil {
		return err
	}

	extra := url.Values{"agent_id": {agentID}}
	if projectID != "" {
		extra.Set("project_id", projectID)
	} else {
		_, _ = fmt.Fprintln(a.Err, "If the page says the agent was not found, it belongs to a project: add --project <project-id>.")
	}
	name := "Paca bridge"
	if host, err := os.Hostname(); err == nil {
		name += " on " + host
	}
	opts := auth.LoginOptions{Server: server, Scopes: auth.AgentScopes, Extra: extra, ClientName: name, NoBrowser: noBrowser, Out: a.Err}
	if a.Interactive {
		opts.In = a.In
	}
	cred, err := auth.Login(ctx, opts)
	if err != nil {
		return err
	}

	var who agentIdentity
	if err := client.New(server, client.Key(cred.AccessToken)).Get(ctx, "/agents/me", nil, &who); err != nil {
		return fmt.Errorf("sign-in check: %w", err)
	}
	if !strings.EqualFold(who.ID, agentID) {
		_ = auth.Revoke(ctx, cred)
		return errors.New("the server signed in a different agent than the one asked for")
	}

	var replaced *config.Credential
	var current string
	if err := config.Update(ctx, func(f *config.File) error {
		srv := f.Server(server)
		if srv.Agents == nil {
			srv.Agents = map[string]*config.Credential{}
		}
		replaced, srv.Agents[who.ID] = srv.Agents[who.ID], cred
		if f.Current == "" {
			f.Current = server
		}
		current = f.Current
		return nil
	}); err != nil {
		return err
	}
	if replaced != nil && replaced.Type == config.TypeOAuth {
		_ = auth.Revoke(ctx, replaced)
	}

	run := "paca agent bridge " + who.ID
	if current != server {
		run += " --server " + server
	}
	_, _ = fmt.Fprintf(a.Err, "This computer is signed in as agent %s (@%s).\nRun it with:\n\n  %s\n", who.Name, who.Handle, run)
	return nil
}

// findAgent turns what was typed into the agent's id and, for an agent of a
// project, the project's. Names are looked up with your own sign-in.
func (a *App) findAgent(ctx context.Context, server string, cfg *config.File, ref string) (agentID, projectID string, err error) {
	project := a.projectFlag
	if project == "" {
		project = a.Getenv("PACA_PROJECT_ID")
	}
	isID := uuidPattern.MatchString(ref)
	if isID && (project == "" || uuidPattern.MatchString(project)) {
		return ref, project, nil
	}
	if project == "" && cfg.Servers[server] != nil {
		project = cfg.Servers[server].Project
	}

	var source client.Source = &client.Stored{Server: server}
	if key := a.Getenv("PACA_API_KEY"); key != "" {
		source = client.Key(key)
	}
	r := &resolver{ctx: ctx, c: client.New(server, source), project: project}
	if project != "" {
		if projectID, err = r.projectID(project); err != nil {
			return "", "", err
		}
		r.project = projectID
		agentID, err = r.named("agent", "/agents", strings.TrimPrefix(ref, "@"), "handle", "name")
		return agentID, projectID, err
	}
	agents, err := r.all("/admin/agents")
	if err != nil {
		return "", "", err
	}
	agentID, err = match(agents, "global agent", strings.TrimPrefix(ref, "@"), "handle", "name")
	return agentID, "", err
}

// signIns is what the bridge knows about the agents signed in here.
type signIns struct{ app *App }

var _ bridgecli.SignIn = signIns{}

func (s signIns) stored(server string) *config.Server {
	cfg, err := config.Load()
	if err != nil {
		return nil
	}
	normal, err := normalizeServer(server)
	if err != nil {
		return nil
	}
	return cfg.Servers[normal]
}

// Server is the server signed in to.
func (s signIns) Server() string {
	cfg, err := config.Load()
	if err != nil {
		return ""
	}
	return cfg.Current
}

// Agents are the agents signed in to server.
func (s signIns) Agents(server string) []string {
	srv := s.stored(server)
	if srv == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(srv.Agents))
}

// Find asks each signed-in agent who it is, and returns the one ref names.
func (s signIns) Find(ctx context.Context, server, ref string) (string, error) {
	normal, err := normalizeServer(server)
	if err != nil {
		return "", err
	}
	ref = strings.TrimPrefix(ref, "@")
	var found []string
	var failed error
	for _, id := range s.Agents(server) {
		var who agentIdentity
		c := client.New(normal, &client.Stored{Server: normal, AgentID: id})
		if err := c.Get(ctx, "/agents/me", nil, &who); err != nil {
			// A sign-in that has ended names nobody.
			if !signInEnded(err) {
				failed = err
			}
			continue
		}
		if strings.EqualFold(who.Handle, ref) || strings.EqualFold(who.Name, ref) {
			found = append(found, id)
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return "", fmt.Errorf("several signed-in agents are called %q; use an id: %s", ref, strings.Join(found, ", "))
	}
	return "", failed
}

// Credential asks, before each connection, for a short-lived bridge ticket
// with the agent's sign-in.
func (s signIns) Credential(server, agentID string) bridge.Credential {
	normal, err := normalizeServer(server)
	if err != nil {
		return func(context.Context) (map[string]string, error) { return nil, bridge.Fatal(err) }
	}
	c := client.New(normal, &client.Stored{Server: normal, AgentID: agentID})
	return func(ctx context.Context) (map[string]string, error) {
		res, err := c.Do(ctx, client.Request{Method: http.MethodPost, Path: "/agents/me/bridge-ticket"})
		if err != nil {
			if signInEnded(err) {
				return nil, bridge.Fatal(fmt.Errorf("%w; sign in again with: paca agent login %s", err, agentID))
			}
			return nil, err
		}
		var out struct {
			Ticket string `json:"ticket"`
		}
		if err := json.Unmarshal(res.Data, &out); err != nil || out.Ticket == "" {
			return nil, errors.New("the server answered without a bridge ticket")
		}
		return map[string]string{"ticket": out.Ticket}, nil
	}
}

// signInEnded reports an error that trying again cannot fix.
func signInEnded(err error) bool {
	var apiErr *client.APIError
	return errors.Is(err, client.ErrNotSignedIn) || errors.Is(err, auth.ErrGrantRevoked) ||
		errors.As(err, &apiErr) && (apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden)
}

// MCPServers gives a session the Paca MCP server, run by this program with the
// agent's sign-in, so no key is written into the coding CLI's configuration.
func (s signIns) MCPServers(server, agentID string) func(projectID, conversationID string) []acpclient.MCPServer {
	self, err := os.Executable()
	if err != nil {
		return nil
	}
	return func(projectID, conversationID string) []acpclient.MCPServer {
		env := []acpclient.EnvVariable{{Name: "PACA_AGENT_ID", Value: agentID}}
		add := func(name, value string) {
			if value != "" {
				env = append(env, acpclient.EnvVariable{Name: name, Value: value})
			}
		}
		add("PACA_CONFIG_DIR", s.app.Getenv("PACA_CONFIG_DIR"))
		add("PACA_MCP_COMMAND", s.app.Getenv("PACA_MCP_COMMAND"))
		add("PACA_PROJECT_ID", projectID)
		add("PACA_CONVERSATION_ID", conversationID)
		return []acpclient.MCPServer{{
			Name: "paca", Command: self,
			Args: []string{"--server", server, "--agent", agentID, "mcp"},
			Env:  env,
		}}
	}
}

// Env makes paca, when the agent runs it, act as the agent.
func (s signIns) Env(server, agentID string) []string {
	return []string{"PACA_AGENT_ID=" + agentID, "PACA_API_URL=" + server}
}
