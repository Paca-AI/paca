package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
)

// MaxExecOutputBytes is the most output an Exec/ExecEnvironment call
// collects. Whoever controls the sandbox controls what a command prints, so
// without a cap one `cat` of a huge file takes this process, and every other
// tenant's conversation with it, out of memory.
const MaxExecOutputBytes = 8 << 20

// ErrExecOutputTooLarge is returned when a command prints more than the
// collector's limit. The output is discarded rather than truncated: callers
// merge config files and parse what they read, and a silently cut-off value
// is worse than none.
var ErrExecOutputTooLarge = errors.New("sandbox: command output is too large")

// OutputBuffer collects a command's output up to a limit. It is safe for
// concurrent writes, since stdout and stderr share one buffer and the
// Kubernetes client copies them on separate goroutines.
type OutputBuffer struct {
	mu         sync.Mutex
	buf        bytes.Buffer
	limit      int
	exceeded   bool
	onOverflow func()
}

// NewOutputBuffer returns a buffer holding at most limit bytes. onOverflow,
// if not nil, is called once when a write would pass the limit.
func NewOutputBuffer(limit int, onOverflow func()) *OutputBuffer {
	return &OutputBuffer{limit: limit, onOverflow: onOverflow}
}

// Write implements io.Writer, failing with ErrExecOutputTooLarge once the
// limit would be passed.
func (b *OutputBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.exceeded && len(p) <= b.limit-b.buf.Len() {
		return b.buf.Write(p)
	}
	if !b.exceeded {
		b.exceeded = true
		b.buf = bytes.Buffer{}
		if b.onOverflow != nil {
			b.onOverflow()
		}
	}
	return 0, ErrExecOutputTooLarge
}

// Exceeded reports whether any write passed the limit.
func (b *OutputBuffer) Exceeded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.exceeded
}

// String returns what was collected, or "" once the limit was passed.
func (b *OutputBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// CollectOutput runs run with a writer capped at limit bytes and returns what
// it wrote. run's context is canceled as soon as the limit is passed, so a
// command that never stops printing does not keep the call open.
func CollectOutput(ctx context.Context, limit int, run func(ctx context.Context, out io.Writer) error) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := NewOutputBuffer(limit, cancel)
	err := run(ctx, out)
	if out.Exceeded() {
		return "", fmt.Errorf("%w (limit %d bytes)", ErrExecOutputTooLarge, limit)
	}
	return out.String(), err
}
