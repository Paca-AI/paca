package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Paca-AI/paca/apps/cli/internal/acpclient"
	"github.com/Paca-AI/paca/apps/cli/internal/provider"
)

// providerSignIn is how one coding CLI is signed in to its model provider.
type providerSignIn struct {
	// command signs in by itself; else the CLI's ACP adapter is asked.
	command []string
	// preferred are the adapter's methods that use an account (OAuth), the
	// first one offered being the default.
	preferred []string
	// keys are variables that make the CLI use an API key instead.
	keys []string
}

var providerSignIns = map[string]providerSignIn{
	"claude-code": {preferred: []string{"claude-ai-login", "claude-login"}, keys: []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"}},
	"codex":       {preferred: []string{"chat-gpt"}, keys: []string{"CODEX_API_KEY", "OPENAI_API_KEY"}},
	"gemini-cli":  {preferred: []string{"oauth-personal"}, keys: []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}},
	"goose":       {command: []string{"goose", "configure"}},
	"opencode":    {command: []string{"opencode", "auth", "login"}},
}

// signInTimeout bounds a sign-in that waits for a browser.
const signInTimeout = 10 * time.Minute

func (a *App) agentAuthCommand() *cobra.Command {
	var method string
	var list bool
	names := make([]string, 0, len(providerSignIns))
	for name := range providerSignIns {
		names = append(names, name)
	}
	slices.Sort(names)
	cmd := &cobra.Command{
		Use:   "auth <provider>",
		Short: "Sign a coding CLI in with your account instead of an API key",
		Long: "Sign the coding CLI that runs your agent in to its model provider with your\n" +
			"account (a Claude, ChatGPT or Google sign-in), so it needs no API key. The\n" +
			"sign-in stays with that CLI on this computer; Paca never sees it.\n\n" +
			"Providers: " + strings.Join(names, ", "),
		Example:   "  paca agent auth claude-code\n  paca agent auth claude-code --method console-login\n  paca agent auth codex --list",
		Args:      cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		ValidArgs: names,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.agentAuth(cmd.Context(), args[0], method, list)
		},
	}
	cmd.Flags().StringVar(&method, "method", "", "the sign-in method to use (see --list)")
	cmd.Flags().BoolVar(&list, "list", false, "list the sign-in methods of the provider")
	return cmd
}

// attached runs a program on the user's terminal.
func (a *App) attached(ctx context.Context, argv []string, env map[string]string) error {
	// #nosec G204 -- a pinned provider command, or goose/opencode by name
	run := exec.CommandContext(ctx, argv[0], argv[1:]...)
	run.Stdin, run.Stdout, run.Stderr = a.In, a.Out, a.Err
	run.Env = os.Environ()
	for k, v := range env {
		run.Env = append(run.Env, k+"="+v)
	}
	if err := run.Run(); err != nil {
		var exited *exec.ExitError
		if errors.As(err, &exited) {
			return exitCode(exited.ExitCode())
		}
		return fmt.Errorf("run %s: %w", argv[0], err)
	}
	return nil
}

func (a *App) agentAuth(ctx context.Context, name, method string, list bool) error {
	info := providerSignIns[name]
	if info.command != nil {
		if list || method != "" {
			return fmt.Errorf("%s asks for the method itself: run paca agent auth %s", name, name)
		}
		return a.attached(ctx, info.command, nil)
	}
	command, err := provider.ResolveCommand(name, nil)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, signInTimeout)
	defer cancel()

	dir, err := os.MkdirTemp("", "paca-sign-in-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	agent, err := acpclient.Spawn(command, dir, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		return fmt.Errorf("start %s (it needs Node.js): %w", name, err)
	}
	defer func() { _ = agent.Close() }()
	if err := agent.InitializeForSignIn(ctx); err != nil {
		return err
	}
	methods := agent.AuthMethods()
	if len(methods) == 0 {
		return fmt.Errorf("%s offers no sign-in method; sign in with its own command", name)
	}
	if list {
		for _, m := range methods {
			_, _ = fmt.Fprintf(a.Out, "%-22s %s\n", m.ID, strings.TrimSpace(m.Name+": "+m.Description))
		}
		return nil
	}

	want := info.preferred
	if method != "" {
		want = []string{method}
	}
	var chosen *acpclient.AuthMethod
	for _, id := range want {
		if i := slices.IndexFunc(methods, func(m acpclient.AuthMethod) bool { return m.ID == id }); i >= 0 {
			chosen = &methods[i]
			break
		}
	}
	if chosen == nil {
		ids := make([]string, len(methods))
		for i, m := range methods {
			ids[i] = m.ID
		}
		return fmt.Errorf("no such sign-in method here; choose one with --method: %s", strings.Join(ids, ", "))
	}

	_, _ = fmt.Fprintf(a.Err, "Signing in with %q.\n", chosen.Name)
	if chosen.Type == acpclient.AuthTypeTerminal {
		_ = agent.Close()
		err = a.attached(ctx, append(command, chosen.Args...), chosen.Env)
	} else {
		err = agent.Authenticate(ctx, chosen.ID)
	}
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(a.Err, "Signed in. paca agent bridge uses this sign-in.\n")
	for _, key := range info.keys {
		if a.Getenv(key) != "" {
			_, _ = fmt.Fprintf(a.Err, "%s is set here and is used instead of the sign-in: unset it before running the bridge.\n", key)
		}
	}
	return nil
}
