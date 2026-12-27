// Command hostargsplugin is a WASI-reactor fixture that calls paca host
// functions with whatever pointer and length the incoming request asks for,
// the way a hostile plugin could. Used by runtime_hostargs_test.go and
// test/e2e/plugin_hostargs_test.go.
//
// The request's query selects the call:
//
//	fn          log | db_exec | permission_check | event_emit |
//	            activity_record | fetch | outbound_host_request
//	host        outbound_host_request's host; the host's envelope is the
//	            response body
//	url         fetch's target; the host's envelope is the response body
//	ptr, len    passed to the host function unchanged; by default they
//	            describe a small valid string
//	topic       event_emit's topic
//	payload     event_emit's or activity_record's JSON payload
//	malloc=fail makes paca_malloc return 0, so the host cannot write back
//
// A response of status 200 means the host function returned to the guest.
//
// Rebuild after editing with:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared \
//	  -o ../hostargs.wasm .
package main

import (
	"encoding/json"
	"strconv"
	"unsafe"
)

//go:wasmimport paca log
func hostLog(level uint32, msgPtr, msgLen uint64)

//go:wasmimport paca db_exec
func hostDBExec(sqlPtr, sqlLen, paramsPtr, paramsLen, rowsPtr, errPtrPtr, errLenPtr uint64)

//go:wasmimport paca permission_check
func hostPermissionCheck(actionPtr, actionLen uint64) uint32

//go:wasmimport paca event_emit
func hostEventEmit(topicPtr, topicLen, payloadPtr, payloadLen uint64) uint32

//go:wasmimport paca activity_record
func hostActivityRecord(payloadPtr, payloadLen uint64) uint32

//go:wasmimport paca fetch
func hostFetch(reqPtr, reqLen, resPtrPtr, resLenPtr uint64)

//go:wasmimport paca outbound_host_request
func hostOutboundHostRequest(reqPtr, reqLen, resPtrPtr, resLenPtr uint64)

var (
	arena      [1 << 20]byte
	offset     uint32
	failMalloc bool
)

//go:wasmexport paca_malloc
func malloc(size uint32) uint32 {
	if failMalloc {
		return 0
	}
	ptr := addr(&arena[0]) + offset
	offset += size
	return ptr
}

//go:wasmexport ResetAllocator
func resetAllocator() {
	offset = 0
	failMalloc = false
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

	// A statement the host refuses, so db_exec has an error to report.
	text := []byte("DROP TABLE hostargs")
	ptr, length := uint64(addr(&text[0])), uint64(len(text))
	if v, err := strconv.ParseUint(req.Query["ptr"], 10, 64); err == nil {
		ptr = v
	}
	if v, err := strconv.ParseUint(req.Query["len"], 10, 64); err == nil {
		length = v
	}
	failMalloc = req.Query["malloc"] == "fail"

	// What the host writes back: rows affected, then error ptr and len.
	var rows uint64
	var errPtr, errLen, ok uint32
	topic, payload := []byte(req.Query["topic"]+"\x00"), []byte(req.Query["payload"]+"\x00")
	var fetched []byte
	switch req.Query["fn"] {
	case "fetch":
		in, _ := json.Marshal(map[string]string{"method": "GET", "url": req.Query["url"]})
		var resPtr, resLen uint32
		hostFetch(uint64(addr(&in[0])), uint64(len(in)),
			uint64(uintptr(unsafe.Pointer(&resPtr))),
			uint64(uintptr(unsafe.Pointer(&resLen))))
		fetched = unsafe.Slice((*byte)(unsafe.Pointer(uintptr(resPtr))), int(resLen))
	case "outbound_host_request":
		in, _ := json.Marshal(map[string]string{"host": req.Query["host"], "reason": "for the test"})
		var resPtr, resLen uint32
		hostOutboundHostRequest(uint64(addr(&in[0])), uint64(len(in)),
			uint64(uintptr(unsafe.Pointer(&resPtr))),
			uint64(uintptr(unsafe.Pointer(&resLen))))
		fetched = unsafe.Slice((*byte)(unsafe.Pointer(uintptr(resPtr))), int(resLen))
	case "log":
		hostLog(1, ptr, length)
	case "db_exec":
		hostDBExec(ptr, length, 0, 0,
			uint64(uintptr(unsafe.Pointer(&rows))),
			uint64(uintptr(unsafe.Pointer(&errPtr))),
			uint64(uintptr(unsafe.Pointer(&errLen))))
	case "permission_check":
		hostPermissionCheck(ptr, length)
	case "event_emit":
		ok = hostEventEmit(
			uint64(addr(&topic[0])), uint64(len(topic)-1),
			uint64(addr(&payload[0])), uint64(len(payload)-1))
	case "activity_record":
		ok = hostActivityRecord(uint64(addr(&payload[0])), uint64(len(payload)-1))
	}
	failMalloc = false

	body, _ := json.Marshal(map[string]uint32{"error_len": errLen, "ok": ok})
	if fetched != nil {
		body = fetched
	}
	resp, _ := json.Marshal(map[string]any{
		"status":  200,
		"headers": map[string]string{"Content-Type": "application/json"},
		"body":    body,
	})
	out := malloc(uint32(len(resp)))
	copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(out))), len(resp)), resp)
	return uint64(out)<<32 | uint64(len(resp))
}

func main() {}
