//go:build linux

// protocol_linux.go reads the process at the other end of a unix socket with SO_PEERCRED and SO_PEERPIDFD.

package areaengine

import (
	"errors"
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// readPeer answers the process at the other end of conn.
// For a connection a listener accepted that is the process that connected, and for a dialled one the listener's.
// A kernel without SO_PEERPIDFD, or a peer already reaped, leaves the Peer with a PIDFD of -1.
func readPeer(conn *net.UnixConn) (Peer, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return Peer{}, fmt.Errorf("area: read the peer of a connection: %w", err)
	}
	var (
		cred     *unix.Ucred
		credErr  error
		pidfd    int
		pidfdErr error
	)
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		pidfd, pidfdErr = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_PEERPIDFD)
	}); err != nil {
		return Peer{}, fmt.Errorf("area: read the peer of a connection: %w", err)
	}
	switch {
	case errors.Is(pidfdErr, unix.ENOPROTOOPT), errors.Is(pidfdErr, unix.EINVAL), errors.Is(pidfdErr, unix.ESRCH):
		pidfd = -1
	case pidfdErr != nil:
		return Peer{}, fmt.Errorf("area: read the peer pidfd of a connection: %w", pidfdErr)
	}
	if credErr != nil {
		Peer{PIDFD: pidfd}.close()
		return Peer{}, fmt.Errorf("area: read the peer credentials of a connection: %w", credErr)
	}
	return Peer{PID: int(cred.Pid), PIDFD: pidfd}, nil
}

// close releases the peer's pidfd.
func (p Peer) close() {
	if p.PIDFD >= 0 {
		_ = unix.Close(p.PIDFD)
	}
}
