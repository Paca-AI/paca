// Command fetchplugin is a minimal WASI-reactor fixture used by
// runtime_fetch_test.go to exercise the paca.fetch host function against a
// real wazero module. Like testdata/cacheplugin it talks to the host imports
// directly, but with a deliberately small, bounds-checked arena (the real
// SDK's is 1 MiB) so tests can hit the "response does not fit" boundary with
// kilobytes instead of megabytes.
//
// Rebuild after editing with:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared \
//	  -o ../fetch.wasm .
package main

import "unsafe"

// ArenaSize is mirrored by runtime_fetch_test.go.
const arenaSize = 64 * 1024

var mallocBuf [arenaSize]byte
var mallocOffset uint32
var mallocBase uint32

// mallocSpins makes the next paca_malloc loop forever; see ArmSpinningMalloc.
var mallocSpins bool

//go:wasmexport paca_malloc
func malloc(size uint32) uint32 {
	for mallocSpins {
		spinCount++
		if spinCount == 0 {
			return 0
		}
	}
	if mallocBase == 0 {
		mallocBase = uint32(uintptr(unsafe.Pointer(&mallocBuf[0])))
	}
	if mallocOffset+size > uint32(len(mallocBuf)) {
		return 0
	}
	ptr := mallocBase + mallocOffset
	mallocOffset += size
	return ptr
}

//go:wasmexport ResetAllocator
func resetAllocator() {
	mallocOffset = 0
}

// paca.fetch(reqPtr, reqLen, resPtrPtr, resLenPtr)
//
//go:wasmimport paca fetch
func hostFetch(reqPtr, reqLen, resPtrPtr, resLenPtr int64)

var outBuf [8]byte

// Fetch forwards the JSON request at [reqPtr:reqPtr+reqLen] to paca.fetch and
// returns (resPtr<<32 | resLen) of the envelope the host wrote back; a zero
// length means the host delivered nothing.
//
//go:wasmexport Fetch
func Fetch(reqPtr, reqLen uint32) uint64 {
	outPtr := uint32(uintptr(unsafe.Pointer(&outBuf[0])))
	hostFetch(int64(reqPtr), int64(reqLen), int64(outPtr), int64(outPtr+4))
	resPtr := uint32(outBuf[0]) | uint32(outBuf[1])<<8 | uint32(outBuf[2])<<16 | uint32(outBuf[3])<<24
	resLen := uint32(outBuf[4]) | uint32(outBuf[5])<<8 | uint32(outBuf[6])<<16 | uint32(outBuf[7])<<24
	return (uint64(resPtr) << 32) | uint64(resLen)
}

//go:wasmexport HandleRequest
func handleRequest(ptr uint32, length uint32) uint64 { return 0 }

//go:wasmexport HandleEvent
func handleEvent(topicPtr, topicLen, payloadPtr, payloadLen uint32) {}

var spinCount uint64

// ArmSpinningMalloc makes every later paca_malloc on this instance loop
// forever, so the host's next payload write never returns on its own.
// runtime_runaway_test.go uses it to check that the call budget covers the
// write, not only the export.
//
//go:wasmexport ArmSpinningMalloc
func ArmSpinningMalloc(ptr, length uint32) uint64 {
	mallocSpins = true
	return 0
}

// Spin never returns on its own: a tight loop with no calls, so it never
// leaves WASM. runtime_runaway_test.go uses it to check that MaxCallDuration
// ends such a call and that it does not stall the host Go runtime.
//
//go:wasmexport Spin
func Spin(ptr, length uint32) uint64 {
	for {
		spinCount++
		if spinCount == 0 {
			return 0
		}
	}
}

func main() {}
