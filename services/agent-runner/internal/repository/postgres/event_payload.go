package postgres

import "bytes"

// jsonbSafeEventPayload replaces JSON \u0000 escapes with U+FFFD before the
// payload reaches agent_conversation_events.payload (jsonb). Postgres cannot
// store U+0000 in jsonb and rejects the insert with SQLSTATE 22P05, which
// silently dropped the event from conversation history whenever an agent's
// tool output carried a NUL byte. An escaped backslash (\u0000 as literal
// text) is left untouched: only an odd backslash run starts an escape.
func jsonbSafeEventPayload(payload []byte) []byte {
	if !bytes.Contains(payload, []byte("0000")) {
		return payload
	}
	out := make([]byte, 0, len(payload))
	for i := 0; i < len(payload); i++ {
		if payload[i] != '\\' {
			out = append(out, payload[i])
			continue
		}
		n := 1
		for i+n < len(payload) && payload[i+n] == '\\' {
			n++
		}
		out = append(out, payload[i:i+n]...)
		if n%2 == 1 && i+n+4 < len(payload) && payload[i+n] == 'u' && allZeroHex(payload[i+n+1:i+n+5]) {
			out = append(out, `uFFFD`...)
			i += n + 4
			continue
		}
		i += n - 1
	}
	return out
}

func allZeroHex(b []byte) bool {
	for _, c := range b {
		if c != '0' {
			return false
		}
	}
	return true
}
