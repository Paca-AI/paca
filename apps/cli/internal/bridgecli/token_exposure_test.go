package bridgecli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// bridgeHelperEnv makes TestBridgeHelperProcess run the real CLI entrypoint,
// so the bridge under test is its own process with its own environment.
const bridgeHelperEnv = "PACA_TEST_BRIDGE_HELPER"

const secretToken = "bridge-token-must-not-leak"

func TestBridgeHelperProcess(t *testing.T) {
	if os.Getenv(bridgeHelperEnv) != "1" {
		t.Skip("helper process")
	}
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	os.Exit(Main(context.Background(), args[1:], Options{Version: "test"}))
}

func TestSpawnedAgentCannotReadBridgeToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell")
	}
	connections := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := websocket.Accept(w, r, nil); err == nil {
			connections <- conn
		}
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	dir := t.TempDir()
	bridge := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBridgeHelperProcess$", "--",
		"run", "--agent-id", agentA, "--server", server.URL, "--workspace", dir)
	bridge.Env = append(os.Environ(), bridgeHelperEnv+"=1", "PACA_ACP_TOKEN="+secretToken, "HOME="+dir)
	if err := bridge.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = bridge.Wait() })

	var conn *websocket.Conn
	select {
	case conn = <-connections:
	case <-ctx.Done():
		t.Fatal("bridge never connected")
	}
	var hello helloFrame
	if err := wsjson.Read(ctx, conn, &hello); err != nil {
		t.Fatal(err)
	}
	if hello.Token != secretToken {
		t.Fatalf("hello token = %q, want the one from PACA_ACP_TOKEN", hello.Token)
	}
	acknowledge(t, ctx, conn)

	// The "agent" records what an ordinary subprocess can see: its own
	// environment and, on Linux, the bridge's.
	script := `env > child.env
if [ -r /proc/self/environ ]; then cat /proc/$PPID/environ > parent.env 2>/dev/null; fi
touch done`
	if err := wsjson.Write(ctx, conn, map[string]any{
		"type": "start_turn", "conversation_id": "c1", "message": "hi",
		"acp_provider": "custom", "acp_command": []string{"sh", "-c", script},
	}); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "done")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("agent command never ran")
		case <-time.After(20 * time.Millisecond):
		}
	}

	childEnv, err := os.ReadFile(filepath.Join(dir, "child.env"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(childEnv), secretToken) {
		t.Error("spawned agent inherited the bridge token in its environment")
	}
	// root (CAP_SYS_PTRACE) can read any process, so the second check only
	// means something for an ordinary user.
	if os.Geteuid() != 0 {
		parentEnv, _ := os.ReadFile(filepath.Join(dir, "parent.env"))
		if strings.Contains(string(parentEnv), secretToken) {
			t.Error("spawned agent read the bridge token from the bridge's /proc environ")
		}
	}
}

func TestUsageDoesNotPrintTokenFromEnvironment(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestBridgeHelperProcess$", "--", "run", "--no-such-flag")
	cmd.Env = append(os.Environ(), bridgeHelperEnv+"=1", "PACA_ACP_TOKEN="+secretToken)
	out, _ := cmd.CombinedOutput()
	if strings.Contains(string(out), secretToken) {
		t.Errorf("usage output printed the token:\n%s", out)
	}
}

// Older setups pass --token; they must keep connecting, with a warning.
func TestTokenFlagStillWorksButWarns(t *testing.T) {
	hellos := make(chan helloFrame, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		var hello helloFrame
		if wsjson.Read(r.Context(), conn, &hello) == nil {
			hellos <- hello
		}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	bridge := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBridgeHelperProcess$", "--",
		"run", "--agent-id", agentA, "--token", secretToken, "--server", server.URL)
	bridge.Env = append(os.Environ(), bridgeHelperEnv+"=1", "PACA_ACP_TOKEN=ignored")
	bridge.Stderr = &stderr
	if err := bridge.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case hello := <-hellos:
		if hello.Token != secretToken {
			t.Errorf("hello token = %q, want the --token value over the environment", hello.Token)
		}
	case <-ctx.Done():
		t.Error("bridge never connected")
	}
	cancel()
	_ = bridge.Wait() // flushes stderr into the buffer
	if !strings.Contains(stderr.String(), "--token is deprecated") {
		t.Errorf("no deprecation warning in:\n%s", stderr.String())
	}
	if strings.Contains(stderr.String(), secretToken) {
		t.Errorf("the token was logged:\n%s", stderr.String())
	}
}
