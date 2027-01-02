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

// ResultSink receives completed hook execution results.
type ResultSink func(Hook, Result)

// CommandRunner executes a hook command and connects its standard streams.
type CommandRunner interface {
	Run(ctx context.Context, command, workdir string, stdin io.Reader, stdout, stderr io.Writer) error
}

// CommandRunnerFunc adapts a function to CommandRunner.
type CommandRunnerFunc func(context.Context, string, string, io.Reader, io.Writer, io.Writer) error

// SandboxExecutor runs a command inside a conversation sandbox.
type SandboxExecutor interface {
	ExecWithInput(ctx context.Context, containerID, workdir string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)
}

// SandboxRunner adapts a sandbox backend to CommandRunner.
type SandboxRunner struct {
	Backend     SandboxExecutor
	ContainerID string
}

// Run executes a command through the configured sandbox backend.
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

// Run executes the adapted hook command.
func (f CommandRunnerFunc) Run(ctx context.Context, command, workdir string, stdin io.Reader, stdout, stderr io.Writer) error {
	return f(ctx, command, workdir, stdin, stdout, stderr)
}

// Executor runs hooks through a command runner.
type Executor struct {
	Runner   CommandRunner
	OnResult ResultSink
}

// NewExecutor creates a hook executor backed by runner.
func NewExecutor(runner CommandRunner) Executor {
	return Executor{Runner: runner}
}

// NewExecutorWithResult creates an executor that reports each completed result.
func NewExecutorWithResult(runner CommandRunner, onResult ResultSink) Executor {
	return Executor{Runner: runner, OnResult: onResult}
}

// Execute sends trigger to hook and returns the resulting decision and metadata.
func (e Executor) Execute(ctx context.Context, hook Hook, trigger Trigger) Result {
	started := time.Now()
	result := Result{Decision: DecisionAllow}
	defer func() {
		if e.OnResult != nil {
			e.OnResult(hook, result)
		}
	}()
	payload, err := json.Marshal(trigger)
	if err != nil {
		result.Error = fmt.Sprintf("marshal trigger: %v", err)
		result.Duration = time.Since(started)
		result = applyErrorPolicy(result, hook)
		return result
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, hook.Timeout())
	defer cancel()
	var stdout, stderr limitedBuffer
	if e.Runner == nil {
		result.Error = "hook command runner is not configured"
		result.Duration = time.Since(started)
		result = applyErrorPolicy(result, hook)
		return result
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
		result = applyErrorPolicy(result, hook)
		return result
	}
	if err != nil && result.ExitCode == 0 {
		result.Error = err.Error()
		result = applyErrorPolicy(result, hook)
		return result
	}
	switch result.ExitCode {
	case 0:
		result.Decision = DecisionAllow
	case 2:
		result.Decision = DecisionBlock
	default:
		result.Error = fmt.Sprintf("hook exited with status %d", result.ExitCode)
		result = applyErrorPolicy(result, hook)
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
