// peer_linux.go reads the process of a unix-socket peer with SO_PEERCRED and holds it by its SO_PEERPIDFD.
// It also reads whether the peer lives in another network namespace than the daemon.

package creelengine

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// peerProcess is the process that connected to a connection: its pid and a pidfd that keeps naming that process.
type peerProcess struct {
	pid int
	// pidfd is the peer's process pidfd, or -1 when the kernel hands out none.
	pidfd int
	// reaped is true when the kernel could hand out no pidfd because the peer's process was already reaped.
	reaped bool
}

// readPeer returns the process that connected to conn, as the kernel recorded it at connect time.
// A kernel that hands out no SO_PEERPIDFD leaves the peer with no pidfd, and its exit cannot be told.
// A peer already reaped gets no pidfd either:
// Linux 6.5 to 6.8 answer EINVAL for it and later kernels ESRCH, and both read as a reaped peer.
func readPeer(conn *net.UnixConn) (peerProcess, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return peerProcess{}, fmt.Errorf("creel: read the peer of the connection: %w", err)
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
		return peerProcess{}, fmt.Errorf("creel: read the peer of the connection: %w", err)
	}
	if credErr != nil {
		if pidfdErr == nil {
			_ = unix.Close(pidfd)
		}
		return peerProcess{}, fmt.Errorf("creel: read the peer credentials of the connection: %w", credErr)
	}
	reaped := false
	switch {
	case errors.Is(pidfdErr, unix.ENOPROTOOPT):
		pidfd = -1
	case errors.Is(pidfdErr, unix.EINVAL), errors.Is(pidfdErr, unix.ESRCH):
		pidfd, reaped = -1, true
	case pidfdErr != nil:
		return peerProcess{}, fmt.Errorf("creel: read the peer pidfd of the connection: %w", pidfdErr)
	}
	return peerProcess{pid: int(cred.Pid), pidfd: pidfd, reaped: reaped}, nil
}

// gone reports whether the peer's process has exited, reaped or not.
// Its pidfd polls readable once the process exits and hung up once it is reaped, and either counts.
// The poll sends no signal and does not wait.
func (p peerProcess) gone() (bool, error) {
	if p.pidfd < 0 {
		return p.reaped, nil
	}
	fds := []unix.PollFd{{Fd: int32(p.pidfd), Events: unix.POLLIN}}
	for {
		_, err := unix.Poll(fds, 0)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("creel: poll the peer pidfd: %w", err)
		}
		return fds[0].Revents&(unix.POLLIN|unix.POLLHUP) != 0, nil
	}
}

// otherNetNamespace reports whether the peer's process lives in another network namespace than this process.
// It compares the two namespace links under /proc; a link that cannot be read is an error.
func (p peerProcess) otherNetNamespace() (bool, error) {
	own, err := os.Readlink(netNamespaceLink("self"))
	if err != nil {
		return false, fmt.Errorf("creel: read the daemon's network namespace: %w", err)
	}
	peer, err := os.Readlink(netNamespaceLink(strconv.Itoa(p.pid)))
	if err != nil {
		return false, fmt.Errorf("creel: read the network namespace of process %d: %w", p.pid, err)
	}
	return peer != own, nil
}

// netNamespaceLink returns the /proc link that names the network namespace of the process process names.
func netNamespaceLink(process string) string {
	return filepath.Join("/proc", process, "ns", "net")
}

// close releases the peer's pidfd.
func (p peerProcess) close() {
	if p.pidfd >= 0 {
		_ = unix.Close(p.pidfd)
	}
}
