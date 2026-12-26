package mcprun

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/Paca-AI/paca/apps/cli/internal/client"
)

var releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// Command is the program that runs the MCP server: PACA_MCP_COMMAND, or the
// npm package of the CLI's own release.
func Command(getenv func(string) string, version string) ([]string, error) {
	if custom := strings.Fields(getenv("PACA_MCP_COMMAND")); len(custom) > 0 {
		return custom, nil
	}
	npx, err := exec.LookPath("npx")
	if err != nil {
		return nil, errors.New("this needs Node.js (npx) to run the Paca MCP server; install Node.js 22 or later, or set PACA_MCP_COMMAND")
	}
	pkg := "@paca-ai/paca-mcp@latest"
	if releaseVersion.MatchString(version) {
		pkg = "@paca-ai/paca-mcp@" + version
	}
	return []string{npx, "-y", pkg}, nil
}

// Options configure one run of the MCP server.
type Options struct {
	Command []string
	Server  string
	Source  client.Source
	// Env is added to the environment (PACA_PROJECT_ID, PACA_AGENT_ID, ...).
	Env map[string]string
}

// replaced are the variables of the caller's environment the child must not
// see: the proxy's own values take their place.
var replaced = []string{"PACA_API_KEY", "PACA_API_URL", "PACA_SERVER_URL", "PACA_GATEWAY_URL", "PACA_AGENT_ID", "PACA_PROJECT_ID"}

func environment(proxy *Proxy, opts Options) []string {
	var env []string
next:
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		for _, r := range replaced {
			if name == r {
				continue next
			}
		}
		env = append(env, kv)
	}
	env = append(env, "PACA_API_KEY="+proxy.Secret, "PACA_API_URL="+proxy.URL, "PACA_SERVER_URL="+opts.Server)
	for k, v := range opts.Env {
		if v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// start runs the child with a proxy in front of the server. The returned
// function stops the proxy.
func start(ctx context.Context, opts Options, args []string) (*exec.Cmd, func(), error) {
	proxy, err := StartProxy(ctx, opts.Server, opts.Source)
	if err != nil {
		return nil, nil, err
	}
	argv := append(append([]string{}, opts.Command[1:]...), args...)
	cmd := exec.CommandContext(ctx, opts.Command[0], argv...) // #nosec G204 -- npx or the program the user configured
	cmd.Env = environment(proxy, opts)
	cmd.WaitDelay = 5 * time.Second
	return cmd, proxy.Close, nil
}

// Run runs the server's command line (no args: the stdio server) on the given
// streams and returns its exit code.
func Run(ctx context.Context, opts Options, args []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	cmd, stop, err := start(ctx, opts, args)
	if err != nil {
		return 1, err
	}
	defer stop()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 1, fmt.Errorf("run the MCP server: %w", err)
	}
	return 0, nil
}

// Session is a running MCP server spoken to over stdio.
type Session struct {
	cmd    *exec.Cmd
	stop   func()
	in     io.WriteCloser
	out    *bufio.Reader
	errLog bytes.Buffer
	nextID int
}

// Connect starts the server and does the MCP handshake.
func Connect(ctx context.Context, opts Options) (*Session, error) {
	cmd, stop, err := start(ctx, opts, nil)
	if err != nil {
		return nil, err
	}
	s := &Session{cmd: cmd, stop: stop}
	cmd.Stderr = &s.errLog
	in, err := cmd.StdinPipe()
	if err != nil {
		stop()
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		stop()
		return nil, err
	}
	s.in, s.out = in, bufio.NewReader(out)
	if err := cmd.Start(); err != nil {
		stop()
		return nil, fmt.Errorf("run the MCP server: %w", err)
	}
	if _, err := s.Request("initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "paca-cli", "version": "1"},
	}); err != nil {
		s.Close()
		return nil, err
	}
	if err := s.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Session) send(message any) error {
	raw, err := json.Marshal(message)
	if err != nil {
		return err
	}
	_, err = s.in.Write(append(raw, '\n'))
	return err
}

func (s *Session) failed(err error) error {
	// The child's log says why it stopped. Wait for it to be complete.
	_ = s.in.Close()
	_ = s.cmd.Wait()
	log := strings.TrimSpace(s.errLog.String())
	if len(log) > 2000 {
		log = log[len(log)-2000:]
	}
	return fmt.Errorf("the MCP server stopped: %w\n%s", err, log)
}

// Request sends one JSON-RPC request and returns its result.
func (s *Session) Request(method string, params any) (json.RawMessage, error) {
	s.nextID++
	id := s.nextID
	if err := s.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, s.failed(err)
	}
	for {
		line, err := s.out.ReadBytes('\n')
		if err != nil {
			return nil, s.failed(err)
		}
		var msg struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		// Notifications and anything that is not JSON-RPC are skipped.
		if json.Unmarshal(line, &msg) != nil || msg.Method != "" || msg.ID == nil || *msg.ID != id {
			continue
		}
		if msg.Error != nil {
			return nil, errors.New(msg.Error.Message)
		}
		return msg.Result, nil
	}
}

// Close stops the server.
func (s *Session) Close() {
	defer s.stop()
	if s.cmd.ProcessState != nil {
		return
	}
	_ = s.in.Close()
	done := make(chan struct{})
	go func() {
		_ = s.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = s.cmd.Process.Kill()
		<-done
	}
}
