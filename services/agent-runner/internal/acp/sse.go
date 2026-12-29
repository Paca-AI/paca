package acp

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// maxMessageBytes is the largest message accepted from goose serve: one SSE
// event, or initialize's plain JSON response. The sandbox is where the agent
// runs arbitrary commands, so what answers on this port is not trusted, and
// without a cap one endless line takes this process out of memory. Far above
// anything goose sends: it writes large tool results to a file instead.
const maxMessageBytes = 16 << 20

// errMessageTooLarge is returned for a message above maxMessageBytes.
var errMessageTooLarge = errors.New("acp: message from the sandbox is too large")

// sseReader pulls one event's `data:` payload at a time off an SSE stream.
// Minimal on purpose: goose serve's /acp responses were only ever observed
// using `data:` lines (one per event) and bare `: ` comment/keepalive
// lines — no `event:`/`id:`/`retry:` fields — but per the SSE spec, a
// single event's data can legitimately span multiple `data:` lines (joined
// by "\n"), so that case is still handled. Any other field name is ignored
// rather than rejected, so an unexpected field added upstream doesn't break
// parsing of the fields we do care about.
type sseReader struct {
	r *bufio.Reader
}

func newSSEReader(r io.Reader) *sseReader {
	return &sseReader{r: bufio.NewReader(r)}
}

// Next returns the next event's joined data payload. Returns io.EOF once
// the underlying stream is exhausted with no more events pending, and
// errMessageTooLarge for an event above maxMessageBytes.
func (s *sseReader) Next() ([]byte, error) {
	var data bytes.Buffer
	lines := 0
	for {
		line, err := s.readLine()
		if errors.Is(err, errMessageTooLarge) {
			return nil, err
		}
		trimmed := strings.TrimRight(line, "\r\n")

		if trimmed == "" {
			// Blank line: end of this event. Only treat it as one if any
			// data was actually accumulated — bare blank lines between
			// events (or a trailing one before EOF) carry nothing.
			if lines > 0 {
				return data.Bytes(), nil
			}
			if err != nil {
				return nil, err
			}
			continue
		}

		if val, ok := strings.CutPrefix(trimmed, "data:"); ok {
			val = strings.TrimPrefix(val, " ")
			// The separator counts too, so endless empty data lines are
			// bounded like any others.
			if data.Len()+len(val)+1 > maxMessageBytes {
				return nil, fmt.Errorf("%w (limit %d bytes)", errMessageTooLarge, maxMessageBytes)
			}
			if lines > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(val)
			lines++
		}
		// Comment lines (leading ':') and any other field are ignored.

		if err != nil {
			if lines > 0 {
				return data.Bytes(), nil
			}
			return nil, err
		}
	}
}

// readLine is bufio.Reader.ReadString('\n') with a length limit.
func (s *sseReader) readLine() (string, error) {
	// Room for the "data: " prefix and the line ending around a payload of
	// exactly maxMessageBytes.
	const maxLineBytes = maxMessageBytes + 8
	var line []byte
	for {
		chunk, err := s.r.ReadSlice('\n')
		if len(line)+len(chunk) > maxLineBytes {
			return "", fmt.Errorf("%w (limit %d bytes)", errMessageTooLarge, maxMessageBytes)
		}
		line = append(line, chunk...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return string(line), err
		}
	}
}
