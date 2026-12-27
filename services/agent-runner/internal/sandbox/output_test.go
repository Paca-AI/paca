package sandbox

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

func TestCollectOutput_AtLimit(t *testing.T) {
	out, err := CollectOutput(context.Background(), 8, func(_ context.Context, w io.Writer) error {
		_, err := io.WriteString(w, "12345678")
		return err
	})
	if err != nil || out != "12345678" {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestCollectOutput_OverLimitDiscardsAndCancels(t *testing.T) {
	out, err := CollectOutput(context.Background(), 1024, func(ctx context.Context, w io.Writer) error {
		chunk := strings.Repeat("x", 100)
		// An endless command: only cancellation ends it, as with the
		// Kubernetes client, which keeps draining after a failed write.
		for ctx.Err() == nil {
			_, _ = io.WriteString(w, chunk)
		}
		return ctx.Err()
	})
	if !errors.Is(err, ErrExecOutputTooLarge) || out != "" {
		t.Fatalf("got %d bytes, %v", len(out), err)
	}
}

func TestCollectOutput_KeepsOutputOfFailedCommand(t *testing.T) {
	failed := errors.New("exit 1")
	out, err := CollectOutput(context.Background(), 1024, func(_ context.Context, w io.Writer) error {
		_, _ = io.WriteString(w, "boom")
		return failed
	})
	if !errors.Is(err, failed) || out != "boom" {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestOutputBuffer_ConcurrentWritesStayWithinLimit(t *testing.T) {
	b := NewOutputBuffer(1000, nil)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 100 {
				_, _ = b.Write([]byte("0123456789"))
			}
		})
	}
	wg.Wait()
	if !b.Exceeded() || len(b.String()) != 0 {
		t.Fatalf("exceeded=%v len=%d", b.Exceeded(), len(b.String()))
	}
}
