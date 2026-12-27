// Package cli is the paca command line.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Paca-AI/paca/apps/cli/internal/auth"
	"github.com/Paca-AI/paca/apps/cli/internal/client"
	"github.com/Paca-AI/paca/apps/cli/internal/config"
)

// Exit codes.
const (
	exitOK          = 0
	exitError       = 1
	exitConflict    = 2
	exitUnreachable = 3
	exitAuth        = 4
)

// errConflict marks a command that stopped on a conflict.
var errConflict = errors.New("conflict")

// App is one run of the command line.
type App struct {
	Version string
	In      io.Reader
	Out     io.Writer
	Err     io.Writer
	Getenv  func(string) string
	// Interactive is set when In is a terminal.
	Interactive bool

	serverFlag  string
	projectFlag string
	agentFlag   string
	jsonOut     bool
	yes         bool
	outputFile  string

	cl *client.Client
}

// Main runs the CLI with the process's streams and returns the exit code.
func Main(args []string, version string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	app := &App{Version: version, In: os.Stdin, Out: os.Stdout, Err: os.Stderr, Getenv: os.Getenv}
	if info, err := os.Stdin.Stat(); err == nil {
		app.Interactive = info.Mode()&os.ModeCharDevice != 0
	}
	return app.Run(ctx, args)
}

// Run executes args and returns the exit code.
func (a *App) Run(ctx context.Context, args []string) int {
	root := a.root()
	root.SetArgs(joinBooleans(root, args))
	root.SetIn(a.In)
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return exitOK
	}
	var exit exitCode
	if errors.As(err, &exit) {
		return int(exit)
	}
	_, _ = fmt.Fprintln(a.Err, "error:", err)
	var apiErr *client.APIError
	var unreachable *client.UnreachableError
	switch {
	case errors.As(err, &unreachable):
		return exitUnreachable
	case errors.Is(err, client.ErrNotSignedIn), errors.Is(err, auth.ErrGrantRevoked):
		return exitAuth
	case errors.As(err, &apiErr) && apiErr.Status == 401:
		return exitAuth
	case errors.Is(err, errConflict), errors.As(err, &apiErr) && (apiErr.Status == 412 || apiErr.Status == 409):
		return exitConflict
	}
	return exitError
}

// exitCode ends a command with that code and no further message.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit code %d", int(e)) }

// joinBooleans lets a true/false flag be written "--docker false" as well as
// "--docker=false". Left alone, the flag parser reads the first as true and
// takes "false" for an argument.
func joinBooleans(root *cobra.Command, args []string) []string {
	cmd, _, err := root.Find(args)
	if err != nil {
		return args
	}
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return append(out, args[i:]...)
		}
		if name, long := strings.CutPrefix(arg, "--"); long && i+1 < len(args) && (args[i+1] == "true" || args[i+1] == "false") {
			if f := cmd.Flag(name); f != nil && f.Value.Type() == "bool" {
				i++
				arg += "=" + args[i]
			}
		}
		out = append(out, arg)
	}
	return out
}

func (a *App) root() *cobra.Command {
	root := &cobra.Command{
		Use:           "paca",
		Short:         "Work with Paca from the terminal",
		Version:       a.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	f := root.PersistentFlags()
	f.StringVar(&a.serverFlag, "server", "", "Paca server URL (or PACA_API_URL)")
	f.StringVarP(&a.projectFlag, "project", "p", "", "project id, prefix or name (or PACA_PROJECT_ID)")
	f.StringVar(&a.agentFlag, "agent", "", "act as this signed-in agent (or PACA_AGENT_ID)")
	f.BoolVar(&a.jsonOut, "json", false, "print JSON")
	f.BoolVarP(&a.yes, "yes", "y", false, "do not ask for confirmation")
	f.StringVarP(&a.outputFile, "output", "o", "", "write the result to this file")

	a.addOps(root)
	a.addAuth(root)
	a.addConfig(root)
	a.addAPI(root)
	a.addDocs(root)
	a.addFiles(root)
	a.addBundles(root)
	a.addAccount(root)
	a.addAgentCommands(root)
	a.addMCP(root)
	a.addRepoClone(root)
	return root
}

// group finds or creates the command path under root.
func group(root *cobra.Command, words ...string) *cobra.Command {
	cur := root
	for _, w := range words {
		var next *cobra.Command
		for _, c := range cur.Commands() {
			if c.Name() == w {
				next = c
				break
			}
		}
		if next == nil {
			name := w
			next = &cobra.Command{
				Use:   w,
				Short: strings.TrimSpace(groupHelp[name]),
				Args:  cobra.NoArgs,
				RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
			}
			cur.AddCommand(next)
		}
		cur = next
	}
	return cur
}

var groupHelp = map[string]string{
	"access": "Access to the Git provider", "activity": "Comments and history", "admin": "Administer the workspace",
	"agent": "Agents", "annotation": "Page annotations", "api-key": "API keys", "attachment": "Attachments",
	"auth": "Sign in and out", "automation": "Automations", "avatar": "Pictures", "catalog": "Models and skills",
	"chat": "Chat with project agents", "comment": "Comments", "config": "Settings of the CLI",
	"conversation": "Agent conversations", "credential": "Git credentials", "doc": "Documents", "env": "Environment variables",
	"environment": "Sandbox environments", "export": "Project exports", "field": "Custom fields",
	"file": "Project files", "folder": "Folders", "git": "Git", "global-chat": "Chat with global agents", "group": "Project groups",
	"history": "Earlier versions", "identity": "Bot identities", "image": "Files that belong to a document",
	"initiative": "Initiatives", "issue": "Issues at the Git provider", "link": "Links", "member": "Project members",
	"mcp-server": "The agent's MCP servers", "notification": "Notifications", "plugin": "Plugins",
	"port": "Port forwards", "pr": "Pull and merge requests", "profile": "Your profile", "project": "Projects",
	"repo": "Linked repositories", "review": "Reviews", "role": "Roles", "screenshot": "Screenshots",
	"self": "What the signed-in agent can see", "server": "About the server", "service-account": "Service accounts",
	"settings": "Settings", "skill": "Skills", "sprint": "Sprints", "status": "Task statuses", "task": "Tasks",
	"thread": "Review threads", "trigger": "Triggers", "type": "Task types", "user": "Users", "view": "Views",
	"cli-login": "Signed-in coding CLIs", "connection": "Git connections", "edge": "Automation edges",
	"favicon": "The workspace favicon", "jev": "The Jev model", "logo": "The workspace logo",
	"node": "Automation nodes", "oauth": "OAuth server settings", "provider": "Git providers",
	"redirects": "Allowed redirect URIs", "security": "Sign-in security", "ssh-key": "SSH keys",
	"sso":            "Single sign-on",
	"workspace-file": "Workspace files",
}

// server is the URL to call: --server, PACA_API_URL, or the signed-in one.
func (a *App) server() (string, *config.File, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", nil, err
	}
	raw := a.serverFlag
	if raw == "" {
		raw = a.Getenv("PACA_API_URL")
	}
	if raw == "" {
		raw = cfg.Current
	}
	if raw == "" {
		return "", cfg, client.ErrNotSignedIn
	}
	s, err := normalizeServer(raw)
	return s, cfg, err
}

// normalizeServer turns what a person types into the stored form.
func normalizeServer(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return "", fmt.Errorf("%q is not a server URL", raw)
	}
	return raw, nil
}

func (a *App) agentID() string {
	if a.agentFlag != "" {
		return a.agentFlag
	}
	return a.Getenv("PACA_AGENT_ID")
}

// source picks the credential. A signed-in agent's own sign-in comes first,
// so that a PACA_API_KEY the agent inherited from its user's shell does not
// turn it into that user. Then PACA_API_KEY, then the stored sign-in; an agent
// never falls back to the user's.
func (a *App) source(server string) client.Source {
	agentID := a.agentID()
	if agentID != "" && hasAgentSignIn(server, agentID) {
		return &client.Stored{Server: server, AgentID: agentID}
	}
	if key := a.Getenv("PACA_API_KEY"); key != "" {
		return client.Key(key)
	}
	return &client.Stored{Server: server, AgentID: agentID}
}

func hasAgentSignIn(server, agentID string) bool {
	cfg, err := config.Load()
	return err == nil && cfg.Servers[server] != nil && cfg.Servers[server].Agents[agentID] != nil
}

// client returns the API client of this run.
func (a *App) client() (*client.Client, error) {
	if a.cl != nil {
		return a.cl, nil
	}
	server, _, err := a.server()
	if err != nil {
		return nil, err
	}
	a.cl = client.New(server, a.source(server))
	return a.cl, nil
}

// projectRef is the project the user named, if any.
func (a *App) projectRef() string {
	if a.projectFlag != "" {
		return a.projectFlag
	}
	if p := a.Getenv("PACA_PROJECT_ID"); p != "" {
		return p
	}
	if server, cfg, err := a.server(); err == nil && cfg.Servers[server] != nil {
		return cfg.Servers[server].Project
	}
	return ""
}

var errNoProject = errors.New("which project? pass --project, set PACA_PROJECT_ID, or run: paca config set project <id>")
