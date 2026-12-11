//go:build unix

// fifo_unix_test.go makes the FIFO a test leaves where a run's file is read.

package farmserve

import "syscall"

// makeFIFO makes a FIFO at path.
func makeFIFO(path string) error {
	return syscall.Mkfifo(path, 0o600)
}
