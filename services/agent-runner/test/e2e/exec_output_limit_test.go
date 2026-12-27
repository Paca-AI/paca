package e2e_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

// TestExecOutputIsCapped runs commands in a real sandbox that print more
// than MaxExecOutputBytes: the sandbox's owner controls that, so it must
// fail the one call instead of growing agent-runner's memory.
func TestExecOutputIsCapped(t *testing.T) {
	checkDockerAvailable(t)
	image := agentServerImage(t)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	mgr := newSandboxManager(t)
	handle, err := mgr.Start(ctx, sandbox.Config{ConversationID: uuid.NewString(), Image: image})
	if err != nil {
		t.Fatalf("start sandbox: %v", err)
	}
	defer func() { _ = mgr.Stop(context.Background(), handle) }()

	for name, cmd := range map[string][]string{
		"large file":     {"head", "-c", "33554432", "/dev/zero"},
		"never finishes": {"yes"},
	} {
		t.Run(name, func(t *testing.T) {
			execCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			out, _, err := mgr.Exec(execCtx, handle.ContainerID, cmd)
			if !errors.Is(err, sandbox.ErrExecOutputTooLarge) || out != "" {
				t.Fatalf("got %d bytes, err=%v", len(out), err)
			}
		})
	}

	// The sandbox is still usable, and ordinary output is unaffected.
	out, code, err := mgr.Exec(ctx, handle.ContainerID, []string{"head", "-c", "1048576", "/dev/zero"})
	if err != nil || code != 0 || len(out) != 1<<20 {
		t.Fatalf("got %d bytes, code=%d, err=%v", len(out), code, err)
	}
}
