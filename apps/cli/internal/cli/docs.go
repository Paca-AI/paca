package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	blocknote2md "github.com/Paca-AI/go-blocknote2md"
	"github.com/spf13/cobra"

	"github.com/Paca-AI/paca/apps/cli/internal/client"
	"github.com/Paca-AI/paca/apps/cli/internal/mcprun"
)

type document struct {
	ID          string          `json:"id"`
	Title       string          `json:"title"`
	Content     json.RawMessage `json:"content"`
	ContentHash string          `json:"content_hash"`
}

// docRef reads a document argument: its id, or its path "Folder/Title".
func docPath(base, ref string) (string, url.Values) {
	if uuidPattern.MatchString(ref) {
		return base + "/docs/" + ref, nil
	}
	return base + "/docs/by-path", url.Values{"path": {ref}}
}

func (a *App) addDocs(root *cobra.Command) {
	docs := group(root, "doc")

	read := &cobra.Command{
		Use:   "read <doc>",
		Short: "Print a document as Markdown",
		Long:  "<doc> is a document id or its path, such as \"Guides/Deploying\".\n--json prints the stored document, with the content_hash that --if-match takes.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, base, err := a.inCurrentProject(ctx)
			if err != nil {
				return err
			}
			path, query := docPath(base, args[0])
			res, err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: path, Query: query})
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.print(res, "")
			}
			var doc document
			if err := json.Unmarshal(res.Data, &doc); err != nil {
				return err
			}
			md := ""
			if len(doc.Content) > 0 && string(doc.Content) != "null" {
				if md, err = blocknote2md.Convert(doc.Content, blocknote2md.WithOrigin(c.Server)); err != nil {
					return fmt.Errorf("render the document: %w", err)
				}
			}
			if a.outputFile != "" {
				return a.print(&client.Response{Status: http.StatusOK, Raw: []byte(md)}, "")
			}
			_, err = fmt.Fprint(a.Out, sanitize(md))
			return err
		},
	}

	var file, ifMatch, note, task string
	write := &cobra.Command{
		Use:   "write <path>",
		Short: "Create or replace the document at a path from Markdown",
		Long: "Write Markdown to the document at \"Folder/Title\"; missing folders are created.\n" +
			"It replaces the whole document: to change part of one, use paca doc edit.",
		Example: "  paca doc write Guides/Deploying --file deploy.md\n" +
			"  cat notes.md | paca doc write Notes/Today --file -",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if file == "" {
				return errors.New("give the Markdown with --file <path>, or --file - to read standard input")
			}
			markdown, err := a.readValue("@" + file)
			if err != nil {
				return err
			}
			c, base, err := a.inCurrentProject(ctx)
			if err != nil {
				return err
			}
			r := &resolver{ctx: ctx, c: c, project: strings.TrimPrefix(base, "/projects/")}
			blocks, err := r.blocks(markdown)
			if err != nil {
				return err
			}
			body := map[string]any{"path": args[0], "content": blocks, "client": "paca-cli"}
			if note != "" {
				body["note"] = note
			}
			if task != "" {
				body["task"] = task
			}
			req := client.Request{Method: http.MethodPut, Path: base + "/docs/by-path", Body: body}
			if ifMatch != "" {
				req.Headers = map[string]string{"If-Match": ifMatch}
			}
			res, err := c.Do(ctx, req)
			if err != nil {
				return err
			}
			var doc struct {
				document
				Changed *bool `json:"changed"`
			}
			if err := json.Unmarshal(res.Data, &doc); err != nil {
				return err
			}
			if a.jsonOut {
				return a.print(res, "")
			}
			what := "Updated"
			switch {
			case res.Status == http.StatusCreated:
				what = "Created"
			case doc.Changed != nil && !*doc.Changed:
				what = "Unchanged"
			}
			_, err = fmt.Fprintf(a.Out, "%s %s (%s)\n", what, sanitize(args[0]), doc.ID)
			return err
		},
	}
	write.Flags().StringVarP(&file, "file", "F", "", "Markdown file, or - for standard input")
	write.Flags().StringVar(&ifMatch, "if-match", "", "only write if the content_hash is still this")
	write.Flags().StringVar(&note, "note", "", "why, shown in the document's activity")
	write.Flags().StringVar(&task, "task", "", "the task this belongs to, such as PACA-88")

	docs.AddCommand(read, write, a.docEdit(), a.docGrep(), a.docPull(), a.docPush())
}

// docEdit and docGrep run the MCP server's tools, so that they behave exactly
// as they do for agents: an edit rewrites only the blocks it touches.
func (a *App) docEdit() *cobra.Command {
	var oldText, newText, note, task string
	var replaceAll bool
	cmd := &cobra.Command{
		Use:   "edit <doc>",
		Short: "Replace text in a document, keeping the rest as it is",
		Long:  "Like a find and replace on the Markdown of paca doc read. --old must be unique\nunless --replace-all is set. Either text can be @file. Needs Node.js.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("old") || !cmd.Flags().Changed("new") {
				return errors.New("--old and --new are required")
			}
			arguments := map[string]any{"replaceAll": replaceAll}
			for key, value := range map[string]string{"old_string": oldText, "new_string": newText} {
				text, err := a.readValue(value)
				if err != nil {
					return err
				}
				arguments[key] = text
			}
			if uuidPattern.MatchString(args[0]) {
				arguments["docId"] = args[0]
			} else {
				arguments["path"] = args[0]
			}
			if note != "" {
				arguments["note"] = note
			}
			if task != "" {
				arguments["task"] = task
			}
			return a.projectTool(cmd.Context(), "edit_doc", arguments)
		},
	}
	cmd.Flags().StringVar(&oldText, "old", "", "the text to replace")
	cmd.Flags().StringVar(&newText, "new", "", "the text to put there (empty deletes)")
	cmd.Flags().BoolVar(&replaceAll, "replace-all", false, "replace every occurrence")
	cmd.Flags().StringVar(&note, "note", "", "why, shown in the document's activity")
	cmd.Flags().StringVar(&task, "task", "", "the task this belongs to")
	return cmd
}

func (a *App) docGrep() *cobra.Command {
	var regex, ignoreCase bool
	var path string
	var lines, limit int
	cmd := &cobra.Command{
		Use:   "grep <pattern>",
		Short: "Find lines in the project's documents (needs Node.js)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			arguments := map[string]any{"pattern": args[0], "regex": regex, "ignoreCase": ignoreCase, "context": lines, "limit": limit}
			if path != "" {
				arguments["path"] = path
			}
			return a.projectTool(cmd.Context(), "grep_docs", arguments)
		},
	}
	cmd.Flags().BoolVarP(&regex, "regex", "E", false, "the pattern is a regular expression")
	cmd.Flags().BoolVarP(&ignoreCase, "ignore-case", "i", false, "ignore case")
	cmd.Flags().StringVar(&path, "path", "", "folder or document to search in")
	cmd.Flags().IntVarP(&lines, "context", "C", 0, "lines of context (up to 5)")
	cmd.Flags().IntVar(&limit, "limit", 50, "most matching lines")
	return cmd
}

// projectTool calls an MCP tool on the current project.
func (a *App) projectTool(ctx context.Context, name string, arguments map[string]any) error {
	if a.projectRef() == "" {
		return errNoProject
	}
	return a.withMCP(ctx, func(s *mcprun.Session) error {
		return a.callTool(ctx, s, name, arguments)
	})
}

// mirror runs the MCP package's pull or push.
func (a *App) mirror(ctx context.Context, args []string) error {
	project := a.projectRef()
	if project == "" {
		return errNoProject
	}
	opts, err := a.mcpOptions(ctx, project)
	if err != nil {
		return err
	}
	args = append(args, "--project", opts.Env["PACA_PROJECT_ID"])
	code, err := mcprun.Run(ctx, opts, args, a.In, a.Out, a.Err)
	if err != nil {
		return err
	}
	if code != 0 {
		return exitCode(code)
	}
	return nil
}

// passFlags turns the flags that were set back into command-line arguments.
func passFlags(cmd *cobra.Command, names ...string) []string {
	var out []string
	for _, name := range names {
		f := cmd.Flags().Lookup(name)
		if f == nil || !f.Changed {
			continue
		}
		if f.Value.Type() == "bool" {
			if f.Value.String() == "true" {
				out = append(out, "--"+name)
			}
			continue
		}
		out = append(out, "--"+name+"="+f.Value.String())
	}
	return out
}

func (a *App) docPull() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Mirror the project's documents to Markdown files (needs Node.js)",
		Long:  "Files edited here are merged with the changes made in Paca.\nExit 2 means a file was kept or has conflict markers.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.mirror(cmd.Context(), append([]string{"pull"}, passFlags(cmd, "dir", "force", "images")...))
		},
	}
	cmd.Flags().String("dir", ".paca/docs", "the mirror folder")
	cmd.Flags().Bool("force", false, "discard edits made here")
	cmd.Flags().Bool("images", false, "download the documents' images too")
	return cmd
}

func (a *App) docPush() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "push <file>",
		Short: "Write a repository file to a document (needs Node.js)",
		Long: "Push a file to the document at --path (default Plans/<name>, or\n" +
			"Specifications/<name> under a specs folder). A file of a pull mirror goes back\n" +
			"to its document. Exit 2 means the Paca copy changed.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.mirror(cmd.Context(), append([]string{"push", args[0]}, passFlags(cmd, "path", "note", "task", "lock", "force", "dry-run", "prune-images")...))
		},
	}
	cmd.Flags().String("path", "", "the document path, Folder/Title")
	cmd.Flags().String("note", "", "why, shown in the document's activity")
	cmd.Flags().String("task", "", "the task this belongs to")
	cmd.Flags().Bool("lock", false, "lock the document against edits in Paca")
	cmd.Flags().Bool("force", false, "overwrite a changed document")
	cmd.Flags().Bool("dry-run", false, "show what would change")
	cmd.Flags().Bool("prune-images", false, "delete images the file no longer shows")
	return cmd
}
