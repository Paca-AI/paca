package k8s

import (
	"context"
	"fmt"
	"io"
)

// ExecEnvironmentWithInput runs a command inside a static environment's Pod
// with stdin, separate output streams, and a working directory.
func (m *Manager) ExecEnvironmentWithInput(ctx context.Context, backendRef, workdir string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (exitCode int, err error) {
	podName, err := m.podNameForEnvironment(ctx, backendRef)
	if err != nil {
		return 0, err
	}
	execErr := m.streamExecWithWorkdir(ctx, podName, containerName, workdir, cmd, stdin, stdout, stderr)
	if execErr == nil {
		return 0, nil
	}
	if code, ok := exitCodeFromExecErr(execErr); ok {
		return code, nil
	}
	return 0, fmt.Errorf("sandbox/k8s: exec in environment pod %s: %w", podName, execErr)
}

// ExecWithInput runs a command with stdin, separate output streams, and a
// working directory inside a conversation sandbox.
func (m *Manager) ExecWithInput(ctx context.Context, containerID, workdir string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (exitCode int, err error) {
	podName, err := m.podNameForJob(ctx, containerID)
	if err != nil {
		return 0, err
	}
	execErr := m.streamExecWithWorkdir(ctx, podName, containerName, workdir, cmd, stdin, stdout, stderr)
	if execErr == nil {
		return 0, nil
	}
	if code, ok := exitCodeFromExecErr(execErr); ok {
		return code, nil
	}
	return 0, fmt.Errorf("sandbox/k8s: exec in pod %s: %w", podName, execErr)
}

func (m *Manager) streamExecWithWorkdir(ctx context.Context, podName, container, workdir string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if workdir == "" {
		return m.streamExec(ctx, podName, container, cmd, stdin, stdout, stderr)
	}
	wrapped := append([]string{"sh", "-c", `cd -- "$1" && shift && exec "$@"`, "sh", workdir}, cmd...)
	return m.streamExec(ctx, podName, container, wrapped, stdin, stdout, stderr)
}
