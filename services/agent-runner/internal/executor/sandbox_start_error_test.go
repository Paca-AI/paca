package executor

import (
	"errors"
	"fmt"
	"testing"
)

func TestSandboxStartError(t *testing.T) {
	cause := errors.New("pod never became ready")
	err := fmt.Errorf("outer: %w", sandboxStartError{fmt.Errorf("executor: start sandbox: %w", cause)})

	if !errors.Is(err, ErrSandboxStart) {
		t.Fatal("errors.Is(err, ErrSandboxStart) = false, want true")
	}
	if !errors.Is(err, cause) {
		t.Fatal("the underlying cause must stay reachable through the marker")
	}
	// The message is shown to users as the conversation's error, so marking
	// it must not change it.
	if want := "outer: executor: start sandbox: pod never became ready"; err.Error() != want {
		t.Fatalf("err.Error() = %q, want %q", err.Error(), want)
	}
	if errors.Is(errors.New("other"), ErrSandboxStart) {
		t.Fatal("an unrelated error must not match ErrSandboxStart")
	}
}
