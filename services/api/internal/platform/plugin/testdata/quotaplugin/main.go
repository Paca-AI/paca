// Command quotaplugin is a WASI-reactor fixture that writes to the cache,
// key-value storage and log with sizes the request chooses, the way a greedy
// plugin could. Used by test/e2e/plugin_quota_test.go.
//
// The request body selects the call:
//
//	fn     cache_set | cache_get | storage_set | storage_get | log
//	key    the cache or storage key
//	size   length of the value or log message to write
//	ttl    cache_set's ttlSeconds
//	count  how many times to write the log message
//
// The response body is {"ok": <host result>, "len": <length read back>}.
package main

import (
	"encoding/json"
	"strings"
	"unsafe"
)

//go:wasmimport paca cache_set
func hostCacheSet(keyPtr, keyLen, valuePtr, valueLen uint64, ttlSeconds int32) uint32

//go:wasmimport paca cache_get
func hostCacheGet(keyPtr, keyLen, valuePtrPtr, valueLenPtr uint64)

//go:wasmimport paca storage_set
func hostStorageSet(keyPtr, keyLen, valuePtr, valueLen uint64) uint32

//go:wasmimport paca storage_get
func hostStorageGet(keyPtr, keyLen, valuePtrPtr, valueLenPtr uint64)

//go:wasmimport paca log
func hostLog(level uint32, msgPtr, msgLen uint64)

var (
	arena  [4 << 20]byte
	offset uint32
)

//go:wasmexport paca_malloc
func malloc(size uint32) uint32 {
	if offset+size > uint32(len(arena)) {
		return 0
	}
	ptr := addr(&arena[0]) + offset
	offset += size
	return ptr
}

//go:wasmexport ResetAllocator
func resetAllocator() { offset = 0 }

func addr(p *byte) uint32 { return uint32(uintptr(unsafe.Pointer(p))) }

func str(s string) (uint64, uint64) {
	if s == "" {
		return 0, 0
	}
	return uint64(addr(unsafe.StringData(s))), uint64(len(s))
}

//go:wasmexport HandleRequest
func handleRequest(reqPtr, reqLen uint32) uint64 {
	var req struct {
		Body []byte `json:"body"`
	}
	_ = json.Unmarshal(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(reqPtr))), int(reqLen)), &req)
	var in struct {
		Fn, Key   string
		Size, TTL int
		Count     int
	}
	_ = json.Unmarshal(req.Body, &in)

	key, keyLen := str(in.Key)
	value := strings.Repeat("v", in.Size)
	val, valLen := str(value)
	var ok, outPtr, outLen uint32
	switch in.Fn {
	case "cache_set":
		ok = hostCacheSet(key, keyLen, val, valLen, int32(in.TTL))
	case "cache_get":
		hostCacheGet(key, keyLen, uint64(uintptr(unsafe.Pointer(&outPtr))), uint64(uintptr(unsafe.Pointer(&outLen))))
	case "storage_set":
		ok = hostStorageSet(key, keyLen, val, valLen)
	case "storage_get":
		hostStorageGet(key, keyLen, uint64(uintptr(unsafe.Pointer(&outPtr))), uint64(uintptr(unsafe.Pointer(&outLen))))
	case "log":
		for range in.Count {
			hostLog(2, val, valLen)
		}
	}

	body, _ := json.Marshal(map[string]uint32{"ok": ok, "len": outLen})
	resp, _ := json.Marshal(map[string]any{"status": 200, "body": body})
	out := malloc(uint32(len(resp)))
	copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(out))), len(resp)), resp)
	return uint64(out)<<32 | uint64(len(resp))
}

func main() {}
