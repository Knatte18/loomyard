//go:build !windows

// shareaddress_unix.go lets a socket be bound to an address whose port another socket holds.

package peerservice

import (
	"errors"
	"syscall"
)

// shareAddress sets SO_REUSEADDR on the socket of raw before it is bound.
// It has the signature of the Control field of net.ListenConfig.
func shareAddress(_, _ string, raw syscall.RawConn) error {
	var failed error
	err := raw.Control(func(fd uintptr) {
		failed = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
	})
	return errors.Join(err, failed)
}
