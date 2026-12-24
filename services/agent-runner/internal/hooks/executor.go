package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

type CommandRunner interface {
	Run(ctx context.Context, command, workdir string, stdin io.Reader, stdout, stderr io.Writer) error
}

type CommandRunnerFunc func(context.Context, string, string, io.Reader, io.Writer, io.Writer) error

type SandboxExecutor interface {
	ExecWithInput(ctx context.Context, containerID, workdir string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)
}

type SandboxRunner struct {
	Backend     SandboxExecutor
	ContainerID string
}

func (r SandboxRunner) Run(ctx context.Context, command, workdir string, stdin io.Reader, stdout, stderr io.Writer) error {
	exitCode, err := r.Backend.ExecWithInput(ctx, r.ContainerID, workdir, []string{"sh", "-c", command}, stdin, stdout, stderr)
	if err != nil {
		return err
	}
	if exitCode != 0 {
		return commandExitError(exitCode)
	}
	return nil
}

type commandExitError int

func (e commandExitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e commandExitError) ExitCode() int { return int(e) }

func (f CommandRunnerFunc) Run(ctx context.Context, command, workdir string, stdin io.Reader, stdout, stderr io.Writer) error {
	return f(ctx, command, workdir, stdin, stdout, stderr)
}

type Executor struct {
	Runner CommandRunner
}

func NewExecutor(runner CommandRunner) Executor {
	return Executor{Runner: runner}
}

func (e Executor) Execute(ctx context.Context, hook Hook, trigger Trigger) Result {
	started := time.Now()
	result := Result{Decision: DecisionAllow}
	payload, err := json.Marshal(trigger)
	if err != nil {
		result.Error = fmt.Sprintf("marshal trigger: %v", err)
		result.Duration = time.Since(started)
		return applyErrorPolicy(result, hook)
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, hook.Timeout())
	defer cancel()
	var stdout, stderr limitedBuffer
	if e.Runner == nil {
		result.Error = "hook command runner is not configured"
		result.Duration = time.Since(started)
		return applyErrorPolicy(result, hook)
	}
	err = e.Runner.Run(timeoutCtx, hook.Command, trigger.Workdir, bytes.NewReader(payload), &stdout, &stderr)
	result.Stdout = stdout.String()
	result.Stderr = stderr.String()
	result.Duration = time.Since(started)
	result.ExitCode = exitCode(err)
	if timeoutCtx.Err() == context.DeadlineExceeded {
		result.TimedOut = true
		result.ExitCode = -1
		result.Error = "hook timed out"
		return applyErrorPolicy(result, hook)
	}
	if err != nil && result.ExitCode == 0 {
		result.Error = err.Error()
		return applyErrorPolicy(result, hook)
	}
	switch result.ExitCode {
	case 0:
		result.Decision = DecisionAllow
	case 2:
		result.Decision = DecisionBlock
	default:
		result.Error = fmt.Sprintf("hook exited with status %d", result.ExitCode)
		return applyErrorPolicy(result, hook)
	}
	return result
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr interface{ ExitCode() int }
	if !errors.As(err, &exitErr) {
		return 0
	}
	return exitErr.ExitCode()
}

func applyErrorPolicy(result Result, hook Hook) Result {
	if hook.OnError == OnErrorClosed {
		result.Decision = DecisionBlock
	}
	return result
}

type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	inputLen := len(p)
	remaining := MaxOutputBytes - b.Len()
	if remaining <= 0 {
		return inputLen, nil
	}
	if len(p) > remaining {
		p = p[:remaining]
	}
	_, _ = b.Buffer.Write(p)
	return inputLen, nil
}
