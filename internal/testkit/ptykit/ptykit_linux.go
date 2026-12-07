//go:build linux

// ptykit_linux.go opens a pseudo-terminal through Linux's /dev/ptmx ioctls.

package ptykit

import (
	"os"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

// Open returns both ends of a fresh pseudo-terminal: the master and the terminal end a program reads and writes.
// Both ends close when the test ends, and a caller may close either one earlier.
// It fails the test when no pseudo-terminal opens.
func Open(t *testing.T) (master, terminal *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open /dev/ptmx: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	fd := int(master.Fd())
	// A new pseudo-terminal starts locked, and its terminal end opens only once the lock is cleared.
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatalf("clear the pseudo-terminal's lock: %v", err)
	}
	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("read the pseudo-terminal's number: %v", err)
	}
	terminal, err = os.OpenFile("/dev/pts/"+strconv.Itoa(number), os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open the pseudo-terminal's terminal end: %v", err)
	}
	t.Cleanup(func() { _ = terminal.Close() })
	return master, terminal
}
