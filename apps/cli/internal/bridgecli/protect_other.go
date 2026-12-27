//go:build !linux

package bridgecli

// protectProcess is a no-op where there is no /proc/<pid>/environ to hide.
func protectProcess() error { return nil }
