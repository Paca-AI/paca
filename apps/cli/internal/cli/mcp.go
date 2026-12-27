package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Paca-AI/paca/apps/cli/internal/client"
	"github.com/Paca-AI/paca/apps/cli/internal/mcprun"
)

// mcpOptions prepare a run of the MCP server as whoever the CLI is signed in
// as, pinned to project when it is not empty.
func (a *App) mcpOptions(ctx context.Context, project string) (mcprun.Options, error) {
	c, err := a.client()
	if err != nil {
		return mcprun.Options{}, err
	}
	// Fail here, with a clear message, rather than inside the child.
	if _, err := c.Source.Token(ctx); err != nil {
		return mcprun.Options{}, err
	}
	command, err := mcprun.Command(a.Getenv, a.Version)
	if err != nil {
		return mcprun.Options{}, err
	}
	env := map[string]string{"PACA_AGENT_ID": a.agentID()}
	if project != "" {
		r := &resolver{ctx: ctx, c: c}
		if env["PACA_PROJECT_ID"], err = r.projectID(project); err != nil {
			return mcprun.Options{}, err
		}
	}
	return mcprun.Options{Command: command, Server: c.Server, Source: c.Source, Env: env}, nil
}

func (a *App) addMCP(root *cobra.Command) {
	serve := &cobra.Command{
		Use:   "mcp",
		Short: "Run the Paca MCP server with the CLI's sign-in",
		Long: "Run the MCP server on standard input and output, so an MCP client needs no API key:\n\n" +
			"  claude mcp add paca -- paca mcp\n\n" +
			"--project pins every tool to one project. The server is the npm package\n" +
			"@paca-ai/paca-mcp (Node.js 22 or later); PACA_MCP_COMMAND runs another copy.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Only a project named for this run pins the server, not the
			// saved default.
			project := a.projectFlag
			if project == "" {
				project = a.Getenv("PACA_PROJECT_ID")
			}
			opts, err := a.mcpOptions(cmd.Context(), project)
			if err != nil {
				return err
			}
			code, err := mcprun.Run(cmd.Context(), opts, nil, a.In, a.Out, a.Err)
			if err != nil {
				return err
			}
			if code != 0 {
				return exitCode(code)
			}
			return nil
		},
	}

	tools := &cobra.Command{
		Use:   "tools",
		Short: "List the MCP tools, plugins' included",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.withMCP(cmd.Context(), func(s *mcprun.Session) error {
				list, err := listTools(s)
				if err != nil {
					return err
				}
				if !a.jsonOut {
					for i := range list {
						list[i].Description, _, _ = strings.Cut(list[i].Description, ". ")
						list[i].InputSchema = nil
					}
				}
				raw, err := json.Marshal(list)
				if err != nil {
					return err
				}
				return a.print(&client.Response{Status: http.StatusOK, Data: raw}, "name:TOOL,description:DOES")
			})
		},
	}

	var data string
	var fields []string
	call := &cobra.Command{
		Use:   "call <tool>",
		Short: "Call one MCP tool",
		Long:  "Call an MCP tool, such as one a plugin adds. The current project is passed as\nprojectId when the tool takes one and none is given.",
		Example: "  paca mcp call list_task_statuses -p PACA\n" +
			"  paca mcp call get_task -f taskId=PACA-12",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			arguments := map[string]any{}
			if data != "" {
				raw, err := a.readValue(data)
				if err != nil {
					return err
				}
				if err := json.Unmarshal([]byte(raw), &arguments); err != nil {
					return fmt.Errorf("--data must be a JSON object: %w", err)
				}
			}
			for _, kv := range fields {
				k, v, err := parseField(kv)
				if err != nil {
					return err
				}
				arguments[k] = v
			}
			return a.withMCP(cmd.Context(), func(s *mcprun.Session) error {
				return a.callTool(cmd.Context(), s, args[0], arguments)
			})
		},
	}
	call.Flags().StringVar(&data, "data", "", "the tool's arguments as JSON, or @file, or @- for stdin")
	call.Flags().StringArrayVarP(&fields, "field", "f", nil, "set an argument: key=value, or key:=json")

	serve.AddCommand(tools, call)
	root.AddCommand(serve)
}

func (a *App) withMCP(ctx context.Context, do func(*mcprun.Session) error) error {
	opts, err := a.mcpOptions(ctx, "")
	if err != nil {
		return err
	}
	s, err := mcprun.Connect(ctx, opts)
	if err != nil {
		return err
	}
	defer s.Close()
	return do(s)
}

type mcpTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

func listTools(s *mcprun.Session) ([]mcpTool, error) {
	raw, err := s.Request("tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []mcpTool `json:"tools"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Tools, nil
}

// callTool runs one tool and prints what it answers.
func (a *App) callTool(ctx context.Context, s *mcprun.Session, name string, arguments map[string]any) error {
	list, err := listTools(s)
	if err != nil {
		return err
	}
	var tool *mcpTool
	for i := range list {
		if list[i].Name == name {
			tool = &list[i]
		}
	}
	if tool == nil {
		return fmt.Errorf("no tool called %q; see paca mcp tools", name)
	}
	var schema struct {
		Properties map[string]any `json:"properties"`
	}
	_ = json.Unmarshal(tool.InputSchema, &schema)
	if _, takes := schema.Properties["projectId"]; takes && arguments["projectId"] == nil && a.projectRef() != "" {
		c, err := a.client()
		if err != nil {
			return err
		}
		r := &resolver{ctx: ctx, c: c}
		if arguments["projectId"], err = r.projectID(a.projectRef()); err != nil {
			return err
		}
	}

	raw, err := s.Request("tools/call", map[string]any{"name": name, "arguments": arguments})
	if err != nil {
		return err
	}
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	var text []string
	for _, c := range result.Content {
		if c.Type == "text" {
			text = append(text, c.Text)
		}
	}
	if result.IsError {
		return errors.New(sanitize(strings.Join(text, "\n")))
	}
	if a.jsonOut || len(text) == 0 {
		return a.print(&client.Response{Status: http.StatusOK, Data: raw}, "")
	}
	_, err = fmt.Fprintln(a.Out, sanitize(strings.Join(text, "\n")))
	return err
}
