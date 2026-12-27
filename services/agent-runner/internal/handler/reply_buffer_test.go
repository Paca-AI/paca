package handler

import "testing"

func TestReplyDue(t *testing.T) {
	for name, tc := range map[string]struct {
		buffered int
		chunk    string
		want     bool
	}{
		"mid paragraph":                    {buffered: 10, chunk: "hello", want: false},
		"paragraph break":                  {buffered: 10, chunk: "hello\n\n", want: true},
		"under the limit":                  {buffered: maxBufferedReplyBytes - 1, chunk: "x", want: false},
		"no paragraph break, at the limit": {buffered: maxBufferedReplyBytes, chunk: "x", want: true},
	} {
		if got := replyDue(tc.buffered, tc.chunk); got != tc.want {
			t.Errorf("%s: replyDue = %v, want %v", name, got, tc.want)
		}
	}
}
