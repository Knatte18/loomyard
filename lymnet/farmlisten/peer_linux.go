// peer_linux.go reads the process at the other end of a gate call's socket connection with SO_PEERCRED.
// It holds that process by its SO_PEERPIDFD.
// It also reads whether that process lives in another network namespace than the listener, as a tented session does.

package farmlisten

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// readPeer returns the process that connected to conn, as the kernel recorded it at connect time.
// The peer is tented when its network namespace is not the listener's.
// A peer already reaped is tented and has no pid, so no pid of another process stands for it.
// A kernel that hands out no SO_PEERPIDFD leaves the peer with no pidfd, and its exit cannot be told.
// An error leaves the peer's tenting unknown; the peer returned with it still holds what was read and must be closed.
func readPeer(conn net.Conn) (socketPeer, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return socketPeer{}, errors.New("farmlisten: the gate call's connection is no unix socket connection")
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return socketPeer{}, fmt.Errorf("farmlisten: read the peer of the gate call: %w", err)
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
		return socketPeer{}, fmt.Errorf("farmlisten: read the peer of the gate call: %w", err)
	}
	if credErr != nil {
		if pidfdErr == nil {
			_ = unix.Close(pidfd)
		}
		return socketPeer{}, fmt.Errorf("farmlisten: read the peer credentials of the gate call: %w", credErr)
	}
	found := socketPeer{pid: int(cred.Pid)}
	switch {
	case pidfdErr == nil:
		found.pidfd = os.NewFile(uintptr(pidfd), "gate-call-pidfd")
	// Linux 6.5 to 6.8 answer EINVAL for a reaped peer and later kernels ESRCH.
	case errors.Is(pidfdErr, unix.EINVAL), errors.Is(pidfdErr, unix.ESRCH):
		return socketPeer{reaped: true, tented: true}, nil
	case !errors.Is(pidfdErr, unix.ENOPROTOOPT):
		return socketPeer{}, fmt.Errorf("farmlisten: read the peer pidfd of the gate call: %w", pidfdErr)
	}
	own, err := os.Readlink(netNamespaceLink("self"))
	if err != nil {
		return found, fmt.Errorf("farmlisten: read the listener's network namespace: %w", err)
	}
	peer, err := os.Readlink(netNamespaceLink(strconv.Itoa(found.pid)))
	if err != nil {
		return found, fmt.Errorf("farmlisten: read the network namespace of process %d: %w", found.pid, err)
	}
	found.tented = peer != own
	return found, nil
}

// gone reports whether the peer's process has exited, reaped or not, without waiting for it.
// A peer with no pidfd is gone only when it was already reaped.
func (p socketPeer) gone() (bool, error) {
	if p.pidfd == nil {
		return p.reaped, nil
	}
	// A pidfd polls readable once its process exits and hung up once that process is reaped.
	fds := []unix.PollFd{{Fd: int32(p.pidfd.Fd()), Events: unix.POLLIN}}
	for {
		_, err := unix.Poll(fds, 0)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("farmlisten: poll the peer pidfd: %w", err)
		}
		return fds[0].Revents&(unix.POLLIN|unix.POLLHUP) != 0, nil
	}
}

// netNamespaceLink returns the /proc link that names the network namespace of the process process names.
func netNamespaceLink(process string) string {
	return filepath.Join("/proc", process, "ns", "net")
}
