// smoke_procalive_windows_test.go exists so the runtime.GOOS branch in smoke_test.go compiles on Windows.
// posixProcessAlive is unreachable there, as os.Process.Wait on a handle works for a pid that is not a child.
// The real implementation is in smoke_procalive_linux_test.go.

package reedcli

// posixProcessAlive panics on every call, as it is a POSIX-only check.
func posixProcessAlive(pid int) bool {
	panic("posixProcessAlive is POSIX-only and unreachable on windows (processGone never calls it there)")
}
