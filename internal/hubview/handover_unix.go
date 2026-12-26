//go:build !windows

// handover_unix.go keeps a listening socket open across an exec on Unix.

package hubview

import (
	"fmt"
	"net"
	"syscall"
)

// keepAcrossExec returns a second descriptor of listener's socket, which stays open across an exec,
// and the call that closes it.
// The listener must implement syscall.Conn.
func keepAcrossExec(listener net.Listener) (descriptor int, closeDescriptor func(), err error) {
	raw, err := listener.(syscall.Conn).SyscallConn()
	if err != nil {
		return 0, nil, fmt.Errorf("reach the listener's descriptor: %w", err)
	}
	var dupErr error
	// Dup leaves close-on-exec unset on the new descriptor, unlike the listener's own File method.
	if err := raw.Control(func(fd uintptr) { descriptor, dupErr = syscall.Dup(int(fd)) }); err != nil {
		return 0, nil, fmt.Errorf("reach the listener's descriptor: %w", err)
	}
	if dupErr != nil {
		return 0, nil, fmt.Errorf("duplicate the listener's descriptor: %w", dupErr)
	}
	return descriptor, func() { _ = syscall.Close(descriptor) }, nil
}
