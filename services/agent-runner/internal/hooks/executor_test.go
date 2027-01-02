package hooks

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"testing"
	"time"
)

func TestExecutorAllowsExitZeroAndSendsPayload(t *testing.T) {
	var got Trigger
	runner := CommandRunnerFunc(func(ctx context.Context, command, workdir string, stdin io.Reader, stdout, stderr io.Writer) error {
		if err := json.NewDecoder(stdin).Decode(&got); err != nil {
			return err
		}
		if workdir != "/work" {
			t.Fatalf("workdir = %q", workdir)
		}
		return nil
	})
	result := NewExecutor(runner).Execute(context.Background(), Hook{Command: "ignored"}, Trigger{Event: EventTurnStart, Workdir: "/work"})
	if result.Decision != DecisionAllow || got.Event != EventTurnStart {
		t.Fatalf("result=%+v trigger=%+v", result, got)
	}
}

func TestSandboxRunnerPassesCommandAndStreams(t *testing.T) {
	var got struct {
		container string
		workdir   string
		command   []string
		payload   []byte
	}
	runner := SandboxRunner{Backend: fakeSandboxExecutor{run: func(container, workdir string, command []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
		got.container, got.workdir, got.command = container, workdir, command
		got.payload, _ = io.ReadAll(stdin)
		_, _ = stdout.Write([]byte("out"))
		_, _ = stderr.Write([]byte("err"))
		return 2, nil
	}}, ContainerID: "container-1"}
	result := NewExecutor(runner).Execute(context.Background(), Hook{Command: "printf ignored"}, Trigger{Workdir: "/work"})
	if result.Decision != DecisionBlock || result.Stdout != "out" || result.Stderr != "err" {
		t.Fatalf("result=%+v", result)
	}
	if got.container != "container-1" || got.workdir != "/work" || len(got.command) != 3 || got.command[0] != "sh" || got.command[1] != "-c" {
		t.Fatalf("execution=%+v", got)
	}
	var payload Trigger
	if err := json.Unmarshal(got.payload, &payload); err != nil || payload.Workdir != "/work" {
		t.Fatalf("payload=%s err=%v", got.payload, err)
	}
}

type fakeSandboxExecutor struct {
	run func(string, string, []string, io.Reader, io.Writer, io.Writer) (int, error)
}

func (f fakeSandboxExecutor) ExecWithInput(ctx context.Context, container, workdir string, command []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	return f.run(container, workdir, command, stdin, stdout, stderr)
}

func atoi(value string) int { n, _ := strconv.Atoi(value); return n }

func TestExecutorMapsExitCodesAndErrors(t *testing.T) {
	for _, test := range []struct {
		command string
		policy  OnError
		want    Decision
	}{
		{"exit 0", OnErrorOpen, DecisionAllow},
		{"exit 2", OnErrorOpen, DecisionBlock},
		{"exit 7", OnErrorOpen, DecisionAllow},
		{"exit 7", OnErrorClosed, DecisionBlock},
	} {
		runner := CommandRunnerFunc(func(_ context.Context, command, _ string, _ io.Reader, _ io.Writer, _ io.Writer) error {
			if command == "exit 0" {
				return nil
			}
			return commandExitError(atoi(command[len("exit "):]))
		})
		var reported *Result
		exec := NewExecutorWithResult(runner, func(_ Hook, r Result) {
			reported = &r
		})
		result := exec.Execute(context.Background(), Hook{Command: test.command, OnError: test.policy}, Trigger{})
		if result.Decision != test.want {
			t.Fatalf("command=%q policy=%s result=%+v", test.command, test.policy, result)
		}
		if reported == nil || reported.Decision != result.Decision || reported.ExitCode != result.ExitCode || reported.Error != result.Error {
			t.Fatalf("command=%q policy=%s OnResult=%+v, want %+v", test.command, test.policy, reported, result)
		}
	}
}

func TestExecutorTimeout(t *testing.T) {
	runner := CommandRunnerFunc(func(ctx context.Context, _ string, _ string, _ io.Reader, _ io.Writer, _ io.Writer) error {
		<-ctx.Done()
		return ctx.Err()
	})
	result := NewExecutor(runner).Execute(context.Background(), Hook{TimeoutSeconds: 1, OnError: OnErrorClosed}, Trigger{})
	if !result.TimedOut || result.ExitCode != -1 || result.Decision != DecisionBlock || result.Duration <= 0 {
		t.Fatalf("result=%+v", result)
	}
}

func TestHookTimeoutIsCapped(t *testing.T) {
	if got := (Hook{TimeoutSeconds: 999}).Timeout(); got != MaxTimeout {
		t.Fatalf("timeout = %s", got)
	}
	if got := (Hook{TimeoutSeconds: int(^uint(0) >> 1)}).Timeout(); got != MaxTimeout {
		t.Fatalf("overflow timeout = %s", got)
	}
	if got := (Hook{}).Timeout(); got != DefaultTimeout {
		t.Fatalf("default timeout = %s", got)
	}
}

func TestLimitedBuffer(t *testing.T) {
	runner := CommandRunnerFunc(func(_ context.Context, _ string, _ string, _ io.Reader, stdout, stderr io.Writer) error {
		_, _ = stdout.Write(make([]byte, MaxOutputBytes+10))
		_, _ = stderr.Write(make([]byte, MaxOutputBytes+10))
		return nil
	})
	result := NewExecutor(runner).Execute(context.Background(), Hook{}, Trigger{})
	if len(result.Stdout) != MaxOutputBytes || len(result.Stderr) != MaxOutputBytes {
		t.Fatalf("output lengths = %d/%d", len(result.Stdout), len(result.Stderr))
	}
}

func TestResultIncludesDuration(t *testing.T) {
	runner := CommandRunnerFunc(func(context.Context, string, string, io.Reader, io.Writer, io.Writer) error {
		time.Sleep(time.Millisecond)
		return nil
	})
	result := NewExecutor(runner).Execute(context.Background(), Hook{}, Trigger{})
	if result.Duration <= 0 {
		t.Fatalf("duration = %s", result.Duration)
	}
}
