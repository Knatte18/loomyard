//go:build !windows

// cloexec_unix.go keeps a file descriptor from passing to the programs a farm mode starts.

package farmserve

import "syscall"

// closeOnExec marks fd to be closed in every program this process starts.
func closeOnExec(fd int) {
	syscall.CloseOnExec(fd)
}
