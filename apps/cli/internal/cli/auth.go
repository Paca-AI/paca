package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Paca-AI/paca/apps/cli/internal/auth"
	"github.com/Paca-AI/paca/apps/cli/internal/client"
	"github.com/Paca-AI/paca/apps/cli/internal/config"
)

// me is the signed-in account.
type me struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	FullName string `json:"full_name"`
}

func (m me) String() string {
	if m.FullName != "" && m.FullName != m.Username {
		return fmt.Sprintf("%s (%s)", m.Username, m.FullName)
	}
	return m.Username
}

func (a *App) addAuth(root *cobra.Command) {
	parent := group(root, "auth")

	var withKey, noBrowser bool
	login := &cobra.Command{
		Use:   "login",
		Short: "Sign in to a Paca server",
		Long: "Sign in in the browser with OAuth, or with an API key read from standard input.\n" +
			"The sign-in is kept in your config directory, never in a repository.",
		Example: "  paca auth login --server https://paca.example.com\n" +
			"  paca auth login --server http://10.0.0.5 --with-api-key < key.txt",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return a.login(cmd, withKey, noBrowser) },
	}
	login.Flags().BoolVar(&withKey, "with-api-key", false, "read an API key from standard input")
	login.Flags().BoolVar(&noBrowser, "no-browser", false, "print the sign-in URL instead of opening it")

	logout := &cobra.Command{
		Use:   "logout",
		Short: "Forget the sign-in and revoke it at the server",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return a.logout(cmd) },
	}

	status := &cobra.Command{
		Use:   "status",
		Short: "Show who you are signed in as",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return a.status(cmd) },
	}
	parent.AddCommand(login, logout, status)
}

func (a *App) login(cmd *cobra.Command, withKey, noBrowser bool) error {
	ctx := cmd.Context()
	server, _, err := a.server()
	if errors.Is(err, client.ErrNotSignedIn) {
		return errors.New("which server? pass --server https://paca.example.com")
	}
	if err != nil {
		return err
	}
	a.warnPlainHTTP(server)

	var cred *config.Credential
	if withKey {
		if a.Interactive {
			_, _ = fmt.Fprint(a.Err, "Paste your API key and press Enter: ")
		}
		line, err := bufio.NewReader(a.In).ReadString('\n')
		key := strings.TrimSpace(line)
		if key == "" {
			if err != nil {
				return fmt.Errorf("read the API key: %w", err)
			}
			return errors.New("no API key was given")
		}
		cred = &config.Credential{Type: config.TypeAPIKey, APIKey: key}
	} else {
		opts := auth.LoginOptions{Server: server, Scopes: auth.UserScopes, NoBrowser: noBrowser, Out: a.Err}
		if a.Interactive {
			opts.In = a.In
		}
		if cred, err = auth.Login(ctx, opts); err != nil {
			return err
		}
	}

	// Check the credential works before keeping it.
	var who me
	source := client.Key(cred.APIKey)
	if cred.Type == config.TypeOAuth {
		source = client.Key(cred.AccessToken)
	}
	if err := client.New(server, source).Get(ctx, "/users/me", nil, &who); err != nil {
		return fmt.Errorf("sign-in check: %w", err)
	}

	var replaced *config.Credential
	if err := config.Update(ctx, func(f *config.File) error {
		srv := f.Server(server)
		replaced, srv.User = srv.User, cred
		f.Current = server
		return nil
	}); err != nil {
		return err
	}
	// The grant this one replaces must not stay usable.
	if replaced != nil && replaced.Type == config.TypeOAuth {
		_ = auth.Revoke(ctx, replaced)
	}
	_, _ = fmt.Fprintf(a.Err, "Signed in to %s as %s.\n", server, who)
	return nil
}

func (a *App) warnPlainHTTP(server string) {
	if strings.HasPrefix(server, "http://") && !isLoopback(server) {
		_, _ = fmt.Fprintln(a.Err, "Warning: this server is plain HTTP; what you send, including your sign-in, is not encrypted.")
	}
}

func isLoopback(server string) bool {
	u, err := url.Parse(server)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return host == "localhost" || host == "::1" || strings.HasPrefix(host, "127.")
}

func (a *App) logout(cmd *cobra.Command) error {
	ctx := cmd.Context()
	server, _, err := a.server()
	if err != nil {
		return err
	}
	agentID := a.agentID()
	var removed *config.Credential
	if err := config.Update(ctx, func(f *config.File) error {
		srv := f.Server(server)
		if agentID != "" {
			removed = srv.Agents[agentID]
			delete(srv.Agents, agentID)
		} else {
			removed, srv.User = srv.User, nil
		}
		return nil
	}); err != nil {
		return err
	}
	if removed == nil {
		return client.ErrNotSignedIn
	}
	if removed.Type == config.TypeOAuth {
		if err := auth.Revoke(ctx, removed); err != nil {
			_, _ = fmt.Fprintf(a.Err, "Signed out here, but the server did not revoke the sign-in (%v). Revoke it under Settings > Connected apps.\n", err)
			return nil
		}
	}
	_, _ = fmt.Fprintln(a.Err, "Signed out of", server)
	return nil
}

func (a *App) status(cmd *cobra.Command) error {
	ctx := cmd.Context()
	server, cfg, err := a.server()
	if err != nil {
		return err
	}
	method := "PACA_API_KEY"
	if a.Getenv("PACA_API_KEY") == "" || (a.agentID() != "" && hasAgentSignIn(server, a.agentID())) {
		var cred *config.Credential
		if srv := cfg.Servers[server]; srv != nil {
			cred = srv.User
			if id := a.agentID(); id != "" {
				cred = srv.Agents[id]
			}
		}
		switch {
		case cred == nil:
			method = ""
		case cred.Type == config.TypeAPIKey:
			method = "API key"
		default:
			method = "OAuth"
		}
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	var who me
	path := "/users/me"
	if a.agentID() != "" {
		path = "/agents/me"
	}
	res, err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: path})
	if err != nil {
		return err
	}
	if err := json.Unmarshal(res.Data, &who); err != nil {
		return err
	}
	var agents []string
	if srv := cfg.Servers[server]; srv != nil {
		for id := range srv.Agents {
			agents = append(agents, id)
		}
	}
	slices.Sort(agents)
	name := who.String()
	if name == "" {
		var agent struct {
			Name   string `json:"name"`
			Handle string `json:"handle"`
		}
		_ = json.Unmarshal(res.Data, &agent)
		name = strings.TrimSpace(agent.Name + " @" + agent.Handle)
	}
	out := map[string]any{"server": server, "signed_in_as": name, "method": method}
	if len(agents) > 0 {
		out["agent_sign_ins"] = agents
	}
	if project := a.projectRef(); project != "" {
		out["default_project"] = project
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return a.print(&client.Response{Status: http.StatusOK, Data: raw}, "")
}

func (a *App) addConfig(root *cobra.Command) {
	parent := group(root, "config")
	keys := "server or project"
	parent.AddCommand(&cobra.Command{
		Use:   "get <server|project>",
		Short: "Show a saved setting",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			server, cfg, err := a.server()
			if err != nil {
				return err
			}
			switch args[0] {
			case "server":
				_, err = fmt.Fprintln(a.Out, server)
			case "project":
				if srv := cfg.Servers[server]; srv != nil && srv.Project != "" {
					_, err = fmt.Fprintln(a.Out, srv.Project)
				}
			default:
				return fmt.Errorf("unknown setting %q: use %s", args[0], keys)
			}
			return err
		},
	}, &cobra.Command{
		Use:   "set <server|project> <value>",
		Short: "Save a setting",
		Long:  "server: the server used when --server is not given.\nproject: the default project of that server; an empty value clears it.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			switch args[0] {
			case "server":
				server, err := normalizeServer(args[1])
				if err != nil {
					return err
				}
				return config.Update(ctx, func(f *config.File) error {
					f.Server(server)
					f.Current = server
					return nil
				})
			case "project":
				server, _, err := a.server()
				if err != nil {
					return err
				}
				id := ""
				if args[1] != "" {
					c, err := a.client()
					if err != nil {
						return err
					}
					r := &resolver{ctx: ctx, c: c}
					if id, err = r.projectID(args[1]); err != nil {
						return err
					}
				}
				return config.Update(ctx, func(f *config.File) error {
					f.Server(server).Project = id
					return nil
				})
			}
			return fmt.Errorf("unknown setting %q: use %s", args[0], keys)
		},
	})
}

// addAPI adds "paca api", which reaches any endpoint.
func (a *App) addAPI(root *cobra.Command) {
	var fields, headers, query []string
	var data string
	cmd := &cobra.Command{
		Use:   "api <METHOD> <path>",
		Short: "Call any API endpoint",
		Long:  "Call an endpoint and print what it answers. A path without /api/ is under /api/v1.\n{project} in the path is the current project.",
		Example: "  paca api GET /users/me\n" +
			"  paca api POST /projects/{project}/tasks -f title='Fix it' -f importance:=3\n" +
			"  paca api GET /plugins/com.example.plugin/things",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			method, path := strings.ToUpper(args[0]), args[1]
			if strings.Contains(path, "{project}") {
				r := &resolver{ctx: cmd.Context(), c: c}
				id, err := r.projectID(a.projectRef())
				if err != nil {
					return err
				}
				path = strings.ReplaceAll(path, "{project}", id)
			}
			// A path on another host must never get the credential.
			if strings.Contains(path, "://") {
				return errors.New("give a path on the Paca server, not a URL")
			}
			req := client.Request{Method: method, Path: path, Headers: map[string]string{}, Query: url.Values{}}
			body := map[string]any{}
			if data != "" {
				raw, err := a.readValue(data)
				if err != nil {
					return err
				}
				if !json.Valid([]byte(raw)) {
					return errors.New("--data is not valid JSON")
				}
				if len(fields) == 0 {
					req.Body = []byte(raw)
				} else if err := json.Unmarshal([]byte(raw), &body); err != nil {
					return fmt.Errorf("--field needs --data to be an object: %w", err)
				}
			}
			for _, kv := range fields {
				k, v, err := parseField(kv)
				if err != nil {
					return err
				}
				body[k] = v
				req.Body = body
			}
			for _, h := range headers {
				k, v, ok := strings.Cut(h, ":")
				if !ok {
					return fmt.Errorf("--header takes Name: value, got %q", h)
				}
				req.Headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
			for _, kv := range query {
				k, v, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("--query takes key=value, got %q", kv)
				}
				req.Query.Add(k, v)
			}
			res, err := c.Do(cmd.Context(), req)
			if err != nil {
				return err
			}
			// The answer as it came: "api" is for scripts.
			a.jsonOut = true
			return a.print(res, "")
		},
	}
	cmd.Flags().StringArrayVarP(&fields, "field", "f", nil, "set a body field: key=value, or key:=json")
	cmd.Flags().StringArrayVarP(&headers, "header", "H", nil, "add a header: 'Name: value'")
	cmd.Flags().StringArrayVar(&query, "query", nil, "add a query parameter: key=value")
	cmd.Flags().StringVar(&data, "data", "", "the request body as JSON, or @file, or @- for stdin")
	root.AddCommand(cmd)
}

// accountPages are the web pages for what only a signed-in browser may do.
var accountPages = map[string]struct{ path, what string }{
	"profile":     {"/account", "your name, email and picture"},
	"security":    {"/account/security", "password, two-factor, passkeys, sessions and connected apps"},
	"api-keys":    {"/account/api-keys", "your API keys"},
	"preferences": {"/account/preferences", "language and appearance"},
}

func (a *App) addAccount(root *cobra.Command) {
	names := make([]string, 0, len(accountPages))
	long := "Account security is changed in the web app only: an API key or a CLI sign-in cannot.\n\nPages:\n"
	for name := range accountPages {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		long += fmt.Sprintf("  %-12s %s\n", name, accountPages[name].what)
	}
	parent := group(root, "account")
	parent.Short = "Open the account pages of the web app"
	var noBrowser bool
	open := &cobra.Command{
		Use:       "open [page]",
		Short:     "Open an account page in the browser",
		Long:      long,
		Args:      cobra.MatchAll(cobra.MaximumNArgs(1), cobra.OnlyValidArgs),
		ValidArgs: names,
		RunE: func(_ *cobra.Command, args []string) error {
			server, _, err := a.server()
			if err != nil {
				return err
			}
			page := "security"
			if len(args) > 0 {
				page = args[0]
			}
			target := server + accountPages[page].path
			_, _ = fmt.Fprintln(a.Out, target)
			if !noBrowser && a.Interactive {
				_ = auth.OpenBrowser(target)
			}
			return nil
		},
	}
	open.Flags().BoolVar(&noBrowser, "no-browser", false, "only print the address")
	parent.AddCommand(open)
}
