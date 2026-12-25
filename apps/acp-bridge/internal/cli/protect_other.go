//go:build !linux

package cli

// protectProcess is a no-op where there is no /proc/<pid>/environ to hide.
func protectProcess() error { return nil }
