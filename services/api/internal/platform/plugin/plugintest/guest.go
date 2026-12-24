// Package plugintest builds WASM guests for tests of the plugin runtime.
package plugintest

// WASM value types.
const (
	I32 byte = 0x7f
	I64 byte = 0x7e
)

// ForwardingGuest assembles a module that imports the paca host function fn and
// exports "call", which passes its arguments to it unchanged and returns what
// it returns. It also exports "memory" and a bump-allocating "paca_malloc".
//
// For a function of one string (tasks_list and friends) it exports
// "HandleRequest" too, which passes the request payload as that string and
// returns the raw result, so Runtime.HandleRequest can drive it.
//
// It is hand-assembled because tasks_list, task_get, project_get and
// members_list return two values, which a go:wasmimport guest cannot declare.
func ForwardingGuest(fn string, params, results []byte) []byte {
	vec := func(items ...[]byte) []byte {
		out := []byte{byte(len(items))}
		for _, it := range items {
			out = append(out, it...)
		}
		return out
	}
	str := func(s string) []byte { return append([]byte{byte(len(s))}, s...) }
	section := func(id byte, body []byte) []byte {
		return append([]byte{id, byte(len(body))}, body...)
	}
	functype := func(p, r []byte) []byte {
		out := append([]byte{0x60, byte(len(p))}, p...)
		return append(append(out, byte(len(r))), r...)
	}
	code := func(ops ...byte) []byte {
		body := append([]byte{0x00}, ops...) // no locals
		return append([]byte{byte(len(body))}, body...)
	}

	var forward []byte
	for i := range params {
		forward = append(forward, 0x20, byte(i)) // local.get i
	}
	forward = append(forward, 0x10, 0x00, 0x0b) // call the import; end

	oneString := len(params) == 2 && len(results) == 2
	types := [][]byte{functype(params, results), functype([]byte{I32}, []byte{I32})}
	funcs := [][]byte{{0x01}, {0x00}}
	exports := [][]byte{
		append(str("memory"), 0x02, 0x00),
		append(str("paca_malloc"), 0x00, 0x01),
		append(str("call"), 0x00, 0x02),
	}
	codes := [][]byte{
		// paca_malloc: return heap; heap += size
		code(0x23, 0x00, 0x23, 0x00, 0x20, 0x00, 0x6a, 0x24, 0x00, 0x0b),
		code(forward...),
	}
	if oneString {
		types = append(types, functype([]byte{I32, I32}, []byte{I64}))
		funcs = append(funcs, []byte{0x02})
		exports = append(exports, append(str("HandleRequest"), 0x00, 0x03))
		body := []byte{
			0x01, 0x01, I64, // one i64 local
			0x20, 0x00, 0xad, 0x20, 0x01, 0xad, // (i64) ptr, (i64) len
			0x10, 0x00, // call the import -> ptr, len
			0x21, 0x02, // local = len
			0x42, 0x20, 0x86, 0x20, 0x02, 0x84, // ptr<<32 | len
			0x0b,
		}
		codes = append(codes, append([]byte{byte(len(body))}, body...))
	}

	m := []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}
	m = append(m, section(1, vec(types...))...)
	m = append(m, section(2, vec(append(append(str("paca"), str(fn)...), 0x00, 0x00)))...)
	m = append(m, section(3, vec(funcs...))...)
	m = append(m, section(5, vec([]byte{0x00, 0x02}))...)                        // 2 pages
	m = append(m, section(6, vec([]byte{I32, 0x01, 0x41, 0x80, 0x08, 0x0b}))...) // heap = 1024
	m = append(m, section(7, vec(exports...))...)
	m = append(m, section(10, vec(codes...))...)
	return m
}
