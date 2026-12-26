package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Paca-AI/paca/apps/cli/internal/client"
)

type repository struct {
	ID       string `json:"id"`
	FullPath string `json:"full_path"`
	CloneURL string `json:"clone_url"`
}

func (a *App) repository(ctx context.Context, ref string) (*client.Client, string, repository, error) {
	c, base, err := a.inCurrentProject(ctx)
	if err != nil {
		return nil, "", repository{}, err
	}
	r := &resolver{ctx: ctx, c: c}
	items, err := r.all(base + "/git/repositories")
	if err != nil {
		return nil, "", repository{}, err
	}
	for _, it := range items {
		id, _ := it["id"].(string)
		full, _ := it["full_path"].(string)
		if id == ref || strings.EqualFold(full, ref) {
			clone, _ := it["clone_url"].(string)
			return c, base, repository{ID: id, FullPath: full, CloneURL: clone}, nil
		}
	}
	return nil, "", repository{}, fmt.Errorf("no repository %q is linked to the project; see paca repo list", ref)
}

// shellQuote quotes s for the shell git runs a "!" helper with.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (a *App) addRepoClone(root *cobra.Command) {
	repo := group(root, "repo")

	clone := &cobra.Command{
		Use:   "clone <repo> [directory]",
		Short: "Clone a linked repository",
		Long: "<repo> is a repository id or its path, such as owner/name. Git asks paca for a\n" +
			"short-lived credential when it needs one, so later fetches and pushes work and\n" +
			"no secret is written into the clone.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, base, found, err := a.repository(ctx, args[0])
			if err != nil {
				return err
			}
			u, err := url.Parse(found.CloneURL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return fmt.Errorf("the repository has no usable clone URL: %q", found.CloneURL)
			}
			self, err := os.Executable()
			if err != nil {
				return err
			}
			// The helper is saved in the clone, for this host only.
			helper := "!" + shellQuote(self) + " --server " + shellQuote(c.Server) + " --project " + shellQuote(strings.TrimPrefix(base, "/projects/"))
			if id := a.agentID(); id != "" {
				helper += " --agent " + shellQuote(id)
			}
			helper += " repo credential-helper " + shellQuote(found.ID)
			key := "credential." + u.Scheme + "://" + u.Host + ".helper"
			gitArgs := []string{"clone", "--config", key + "=", "--config", key + "=" + helper, "--", found.CloneURL}
			if len(args) > 1 {
				gitArgs = append(gitArgs, args[1])
			}
			git := exec.CommandContext(ctx, "git", gitArgs...) // #nosec G204 -- git, with the URL after "--"
			git.Stdin, git.Stdout, git.Stderr = a.In, a.Out, a.Err
			if err := git.Run(); err != nil {
				return fmt.Errorf("git clone: %w", err)
			}
			return nil
		},
	}

	helper := &cobra.Command{
		Use:    "credential-helper <repo> <get|store|erase>",
		Short:  "Git credential helper for a linked repository",
		Hidden: true,
		Args:   cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Nothing is stored, so only "get" does anything.
			if args[1] != "get" {
				return nil
			}
			ctx := cmd.Context()
			c, base, found, err := a.repository(ctx, args[0])
			if err != nil {
				return err
			}
			// Answer only for the host of this repository.
			asked := map[string]string{}
			scanner := bufio.NewScanner(a.In)
			for scanner.Scan() && scanner.Text() != "" {
				if k, v, ok := strings.Cut(scanner.Text(), "="); ok {
					asked[k] = v
				}
			}
			u, err := url.Parse(found.CloneURL)
			if err != nil || asked["host"] != u.Host || asked["protocol"] != u.Scheme {
				return nil
			}
			var cred struct {
				Username string `json:"username"`
				Secret   string `json:"secret"`
			}
			path := base + "/git/repositories/" + found.ID + "/credential/"
			err = c.Call(ctx, client.Request{Method: http.MethodPost, Path: path + "write"}, &cred)
			var apiErr *client.APIError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden {
				err = c.Call(ctx, client.Request{Method: http.MethodPost, Path: path + "read"}, &cred)
			}
			if err != nil {
				return err
			}
			if strings.ContainsAny(cred.Username+cred.Secret, "\r\n") {
				return errors.New("the server gave an unusable credential")
			}
			_, err = fmt.Fprintf(a.Out, "username=%s\npassword=%s\n", cred.Username, cred.Secret)
			return err
		},
	}
	repo.AddCommand(clone, helper)
}
