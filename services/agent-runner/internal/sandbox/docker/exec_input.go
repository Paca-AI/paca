package docker

import (
	"context"
	"fmt"
	"io"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

// ExecEnvironmentWithInput runs a command inside a static environment's
// container with stdin, separate output streams, and a working directory.
func (m *Manager) ExecEnvironmentWithInput(ctx context.Context, backendRef, workdir string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (exitCode int, err error) {
	return m.ExecWithInput(ctx, backendRef, workdir, cmd, stdin, stdout, stderr)
}

// ExecWithInput runs a command with stdin, separate output streams, and a
// working directory inside a conversation sandbox.
func (m *Manager) ExecWithInput(ctx context.Context, containerID, workdir string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (exitCode int, err error) {
	created, err := m.docker.ExecCreate(ctx, containerID, client.ExecCreateOptions{
		AttachStdin: true, AttachStdout: true, AttachStderr: true,
		WorkingDir: workdir, Cmd: cmd,
	})
	if err != nil {
		return 0, fmt.Errorf("sandbox/docker: exec create: %w", err)
	}
	attached, err := m.docker.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return 0, fmt.Errorf("sandbox/docker: exec attach: %w", err)
	}
	defer attached.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			attached.Close()
		case <-done:
		}
	}()
	go func() {
		_, _ = io.Copy(attached.Conn, stdin)
		_ = attached.CloseWrite()
	}()
	if _, err := stdcopy.StdCopy(stdout, stderr, attached.Reader); err != nil && ctx.Err() == nil {
		return 0, fmt.Errorf("sandbox/docker: exec read output: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	inspected, err := m.docker.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
	if err != nil {
		return 0, fmt.Errorf("sandbox/docker: exec inspect: %w", err)
	}
	return inspected.ExitCode, nil
}
