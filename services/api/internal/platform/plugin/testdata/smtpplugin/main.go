// Command smtpplugin is a WASI-reactor fixture that passes the incoming
// request's "host" and "port" query values to paca.send_email, the way a
// hostile plugin could, and answers with the host's envelope. Used by
// test/e2e/plugin_smtp_test.go.
package main

import (
	"encoding/json"
	"strconv"
	"unsafe"
)

//go:wasmimport paca send_email
func hostSendEmail(reqPtr, reqLen, resPtrPtr, resLenPtr uint64)

var (
	arena  [1 << 20]byte
	offset uint32
)

//go:wasmexport paca_malloc
func malloc(size uint32) uint32 {
	ptr := addr(&arena[0]) + offset
	offset += size
	return ptr
}

//go:wasmexport ResetAllocator
func resetAllocator() {
	offset = 0
}

func addr(p *byte) uint32 {
	return uint32(uintptr(unsafe.Pointer(p)))
}

//go:wasmexport HandleRequest
func handleRequest(reqPtr, reqLen uint32) uint64 {
	var req struct {
		Query map[string]string `json:"query"`
	}
	_ = json.Unmarshal(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(reqPtr))), int(reqLen)), &req)

	port, _ := strconv.Atoi(req.Query["port"])
	in, _ := json.Marshal(map[string]any{
		"host": req.Query["host"], "port": port,
		"from": "a@example.com", "to": "b@example.com", "text_body": "x",
	})
	var resPtr, resLen uint32
	hostSendEmail(uint64(addr(&in[0])), uint64(len(in)),
		uint64(uintptr(unsafe.Pointer(&resPtr))),
		uint64(uintptr(unsafe.Pointer(&resLen))))

	resp, _ := json.Marshal(map[string]any{
		"status":  200,
		"headers": map[string]string{"Content-Type": "application/json"},
		"body":    unsafe.Slice((*byte)(unsafe.Pointer(uintptr(resPtr))), int(resLen)),
	})
	out := malloc(uint32(len(resp)))
	copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(out))), len(resp)), resp)
	return uint64(out)<<32 | uint64(len(resp))
}

func main() {}
