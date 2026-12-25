package bridgecli

import "syscall"

// protectProcess marks the bridge non-dumpable, so other processes of the same
// user — the spawned agent in particular — can't read the token out of its
// /proc/<pid>/environ or memory. Subprocesses are unaffected: execve restores
// the flag. It does not hide the command line.
func protectProcess() error {
	const prSetDumpable = 4
	if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, prSetDumpable, 0, 0); errno != 0 {
		return errno
	}
	return nil
}
