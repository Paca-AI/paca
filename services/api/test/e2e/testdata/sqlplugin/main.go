// Command sqlplugin is a WASI-reactor fixture used by the plugin SQL E2E tests:
// it runs whatever statement the request body carries through the real
// paca.db_exec or paca.db_query2 host function and reports the outcome.
//
//	POST .../sql {"fn":"exec"|"query","sql":"...","params":[...]}
//	  -> 200 {"error":"...","rows_affected":n,"result":{...}}
package main

import (
	"encoding/binary"
	"encoding/json"
	"unsafe"
)

var arena [1 << 20]byte

var offset uint32

//go:wasmexport paca_malloc
func malloc(size uint32) uint32 {
	if offset+size > uint32(len(arena)) {
		return 0
	}
	ptr := addr(&arena[offset])
	// Keep allocations 8-byte aligned.
	offset += (size + 7) &^ 7
	return ptr
}

//go:wasmexport ResetAllocator
func resetAllocator() { offset = 0 }

// paca.db_exec(sqlPtr, sqlLen, paramsPtr, paramsLen, rowsAffectedPtr, errPtrPtr, errLenPtr)
//
//go:wasmimport paca db_exec
func hostDBExec(sqlPtr, sqlLen, paramsPtr, paramsLen, rowsPtr, errPtrPtr, errLenPtr int64)

// paca.db_query2(sqlPtr, sqlLen, paramsPtr, paramsLen, resultPtrPtr, resultLenPtr, errPtrPtr, errLenPtr)
//
//go:wasmimport paca db_query2
func hostDBQuery(sqlPtr, sqlLen, paramsPtr, paramsLen, resPtrPtr, resLenPtr, errPtrPtr, errLenPtr int64)

// out receives the values the host writes back. It is package-level so its
// address is a stable linear-memory location.
var out [24]byte

func addr(b *byte) uint32 { return uint32(uintptr(unsafe.Pointer(b))) }

func bytesAt(ptr, length uint32) []byte {
	if length == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(uintptr(ptr))), int(length))
}

// pinned returns the (ptr, len) pair the host functions expect for b.
func pinned(b []byte) (int64, int64) {
	if len(b) == 0 {
		return 0, 0
	}
	return int64(addr(&b[0])), int64(len(b))
}

type sqlRequest struct {
	Fn     string `json:"fn"`
	SQL    string `json:"sql"`
	Params []any  `json:"params"`
}

type sqlReply struct {
	Error        string          `json:"error"`
	RowsAffected uint64          `json:"rows_affected"`
	Result       json.RawMessage `json:"result,omitempty"`
}

func run(req sqlRequest) sqlReply {
	clear(out[:])
	query := []byte(req.SQL)
	params, _ := json.Marshal(req.Params)
	sqlPtr, sqlLen := pinned(query)
	paramsPtr, paramsLen := pinned(params)
	o := int64(addr(&out[0]))
	u32 := func(at int) uint32 { return binary.LittleEndian.Uint32(out[at:]) }
	errAt := func(at int) string { return string(bytesAt(u32(at), u32(at+4))) }

	if req.Fn == "exec" {
		hostDBExec(sqlPtr, sqlLen, paramsPtr, paramsLen, o, o+8, o+12)
		return sqlReply{RowsAffected: binary.LittleEndian.Uint64(out[0:]), Error: errAt(8)}
	}
	hostDBQuery(sqlPtr, sqlLen, paramsPtr, paramsLen, o, o+4, o+8, o+12)
	return sqlReply{Result: append(json.RawMessage(nil), bytesAt(u32(0), u32(4))...), Error: errAt(8)}
}

//go:wasmexport HandleRequest
func handleRequest(reqPtr uint32, reqLen uint32) uint64 {
	var req struct {
		Body []byte `json:"body"`
	}
	_ = json.Unmarshal(bytesAt(reqPtr, reqLen), &req)
	var stmt sqlRequest
	_ = json.Unmarshal(req.Body, &stmt)

	body, _ := json.Marshal(run(stmt))
	resp, _ := json.Marshal(map[string]any{
		"status":  200,
		"headers": map[string]string{"Content-Type": "application/json"},
		"body":    body,
	})
	respPtr := malloc(uint32(len(resp)))
	copy(bytesAt(respPtr, uint32(len(resp))), resp)
	return uint64(respPtr)<<32 | uint64(len(resp))
}

func main() {}
