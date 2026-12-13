//go:build linux

// beneath_linux.go resolves paths under a root through openat2 with RESOLVE_NO_SYMLINKS and RESOLVE_BENEATH.

package beneath

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// Open opens rel under root with flags and mode, and follows no symbolic link on the way.
// It opens a descriptor on root itself, then resolves rel from it with RESOLVE_NO_SYMLINKS and RESOLVE_BENEATH.
// A link anywhere on the path, or a rel that leaves root, fails with the kernel's error, which names root and rel.
func Open(root, rel string, flags int, mode uint32) (*os.File, error) {
	rootFD, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("beneath: open the root %s: %w", root, err)
	}
	defer unix.Close(rootFD)
	how := unix.OpenHow{
		Flags:   uint64(flags | unix.O_CLOEXEC),
		Mode:    uint64(mode),
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH,
	}
	fd, err := unix.Openat2(rootFD, rel, &how)
	if err != nil {
		return nil, fmt.Errorf("beneath: open %s beneath %s: %w", rel, root, err)
	}
	return os.NewFile(uintptr(fd), filepath.Join(root, rel)), nil
}

// Dial connects to the unix socket at rel under root, and follows no symbolic link on the way.
// It opens the socket's path with Open and O_PATH, and connects through the descriptor,
// so a link planted at the socket's path or above it reaches nothing.
func Dial(root, rel string) (*net.UnixConn, error) {
	socket, err := Open(root, rel, unix.O_PATH, 0)
	if err != nil {
		return nil, err
	}
	defer socket.Close()
	address := "/proc/self/fd/" + strconv.Itoa(int(socket.Fd()))
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: address, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("beneath: connect to %s beneath %s: %w", rel, root, err)
	}
	return conn, nil
}
