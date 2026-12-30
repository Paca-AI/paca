package e2e_test

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/Paca-AI/agent-runner/internal/acp"
	"github.com/Paca-AI/agent-runner/internal/hooks"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
	"github.com/Paca-AI/agent-runner/test/e2e/fakellm"
)

// TestACPPermissionHookAgainstRealGoose verifies the permission gate against
// a real goose serve container: GOOSE_MODE=approve makes Goose ask before each
// tool call, the sandbox hook allows the first shell command and blocks the
// second, and the blocked command never runs.
func TestACPPermissionHookAgainstRealGoose(t *testing.T) {
	if os.Getenv("PACA_E2E") != "1" {
		t.Skip("set PACA_E2E=1 to run e2e tests (requires Docker)")
	}
	checkDockerAvailable(t)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	host := dockerBridgeGatewayIP(ctx, t)
	if runtime.GOOS == "darwin" {
		host = "host.docker.internal"
	}
	llm := fakellm.New(t,
		// Goose asks the model for a short session title first.
		fakellm.TextReply("E2E hook gate"),
		fakellm.ToolCallReply("developer__shell", map[string]any{"command": "touch /tmp/allowed-tool-ran"}),
		fakellm.ToolCallReply("developer__shell", map[string]any{"command": "touch /tmp/blocked-tool-ran"}),
		fakellm.TextReply("finished"),
	)

	mgr := newSandboxManager(t)
	handle, err := mgr.Start(ctx, sandbox.Config{
		ConversationID: "e2e-acp-permission-hook",
		Image:          rawUpstreamGooseImage(t),
		Env: map[string]string{
			"GOOSE_PROVIDER": "openai",
			"GOOSE_MODEL":    "fake-model",
			"OPENAI_API_KEY": "fake-key",
			"OPENAI_HOST":    llm.BaseURL(host),
			"GOOSE_MODE":     "approve",
		},
		GitCommitterName:  "paca-agent",
		GitCommitterEmail: "agent@example.com",
	})
	if err != nil {
		t.Fatalf("start sandbox: %v", err)
	}
	t.Cleanup(func() {
		if err := mgr.Stop(context.Background(), handle); err != nil {
			t.Errorf("cleanup: stop sandbox: %v", err)
		}
	})

	client := acp.NewClient(handle.BaseURL, handle.SecretKey, nil)
	client.SetPermissionGate(acp.PermissionGate{
		Executor: hooks.NewExecutor(hooks.SandboxRunner{
			Backend:     mgr,
			ContainerID: handle.ContainerID,
		}),
		Hooks: []hooks.Hook{
			{
				ID:             "e2e-shell-gate",
				Event:          hooks.EventToolCallBefore,
				Matcher:        "developer__shell",
				Command:        `payload=$(cat); echo "$payload" > /tmp/hook-payload; case "$payload" in *blocked-tool-ran*) exit 2 ;; esac; exit 0`,
				TimeoutSeconds: 5,
				Blocking:       true,
				OnError:        hooks.OnErrorClosed,
				Enabled:        true,
			},
			{
				ID:             "e2e-shell-after",
				Event:          hooks.EventToolCallAfter,
				Matcher:        "developer__shell",
				Command:        `payload=$(cat); echo "$payload" > /tmp/after-payload; touch /tmp/after-ran; exit 0`,
				TimeoutSeconds: 5,
				OnError:        hooks.OnErrorOpen,
				Enabled:        true,
				Position:       1,
			},
		},
		AgentID:        "e2e-agent",
		ProjectID:      "e2e-project",
		ConversationID: "e2e-conversation",
		Workdir:        "/home/goose",
	})

	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	sessionID, err := client.NewSession(ctx, "/home/goose", nil)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if _, _, err := client.Prompt(
		ctx,
		sessionID,
		[]acp.ContentBlock{acp.TextBlock("run both shell commands")},
		5,
		nil,
	); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	out, code, err := mgr.Exec(ctx, handle.ContainerID, []string{
		"sh", "-c",
		"case \"$(cat /tmp/hook-payload)\" in *tool.call.before*) true ;; *) false ;; esac && test -e /tmp/allowed-tool-ran && test ! -e /tmp/blocked-tool-ran && test -e /tmp/after-ran && case \"$(cat /tmp/after-payload)\" in *tool.call.after*developer__shell*) true ;; *) false ;; esac",
	})
	if err != nil {
		t.Fatalf("check sandbox markers: %v (output=%q)", err, out)
	}
	if code != 0 {
		t.Fatalf("hook gate check failed (code=%d, output=%q)", code, out)
	}
}
