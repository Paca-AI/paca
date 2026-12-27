package bridgecli

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The reproduction: the real CLI is pointed at a plaintext server on a
// non-loopback name. A CONNECT/forward proxy stands in for the network, so the
// test sees exactly what would have gone over the wire.
func TestRunRefusesPlaintextToNonLoopbackServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	seen := make(chan struct{}, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		seen <- struct{}{}
		_, _ = io.Copy(io.Discard, conn)
	}()

	for _, server := range []string{"http://paca.example.com", "ws://paca.example.com", "http://192.168.1.10"} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBridgeHelperProcess$", "--",
			"run", "--agent-id", agentA, "--server", server, "--workspace", t.TempDir())
		cmd.Env = append(os.Environ(), bridgeHelperEnv+"=1", "PACA_ACP_TOKEN="+secretToken,
			"HTTP_PROXY=http://"+listener.Addr().String(), "NO_PROXY=")
		out, _ := cmd.CombinedOutput()
		cancel()
		select {
		case <-seen:
			t.Fatalf("%s: the bridge opened a plaintext connection", server)
		default:
		}
		if cmd.ProcessState.ExitCode() != 2 || !strings.Contains(string(out), "--allow-insecure") {
			t.Fatalf("%s: exit = %d, output:\n%s", server, cmd.ProcessState.ExitCode(), out)
		}
	}
}

func TestRunAllowsPlaintextOnlyWhenOptedOut(t *testing.T) {
	// The server name doesn't resolve; HTTP_PROXY stands in for the network.
	for name, opt := range map[string]struct {
		env  string
		args []string
	}{
		"flag": {args: []string{"--allow-insecure"}},
		"env":  {env: "1"},
	} {
		t.Run(name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			seen := make(chan struct{})
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				close(seen)
				_ = conn.Close()
			}()

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			args := append([]string{"-test.run=^TestBridgeHelperProcess$", "--",
				"run", "--agent-id", agentA, "--server", "http://paca.example.com", "--workspace", t.TempDir()}, opt.args...)
			cmd := exec.CommandContext(ctx, os.Args[0], args...)
			cmd.Env = append(os.Environ(), bridgeHelperEnv+"=1", "PACA_ACP_TOKEN="+secretToken,
				"PACA_ACP_ALLOW_INSECURE="+opt.env, "HTTP_PROXY=http://"+listener.Addr().String(), "NO_PROXY=")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { cancel(); _ = cmd.Wait() })
			select {
			case <-seen:
			case <-ctx.Done():
				t.Fatal("the opted-out bridge never connected")
			}
		})
	}
}
