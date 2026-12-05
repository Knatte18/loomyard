//go:build linux

// openbeneath_linux.go opens paths under a root without ever following a symbolic link.

package areaengine

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// OpenBeneath opens rel under root with flags and mode, and follows no symbolic link on the way.
// It opens a descriptor on root itself, then resolves rel from it with RESOLVE_NO_SYMLINKS and RESOLVE_BENEATH.
// A link anywhere on the path, or a rel that leaves root, fails with the kernel's error, which names root and rel.
func OpenBeneath(root, rel string, flags int, mode uint32) (*os.File, error) {
	rootFD, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("area: open the root %s: %w", root, err)
	}
	defer unix.Close(rootFD)
	how := unix.OpenHow{
		Flags:   uint64(flags | unix.O_CLOEXEC),
		Mode:    uint64(mode),
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH,
	}
	fd, err := unix.Openat2(rootFD, rel, &how)
	if err != nil {
		return nil, fmt.Errorf("area: open %s beneath %s: %w", rel, root, err)
	}
	return os.NewFile(uintptr(fd), filepath.Join(root, rel)), nil
}

// DialBeneath connects to the unix socket at rel under root, and follows no symbolic link on the way.
// It opens the socket's path with OpenBeneath and O_PATH, and connects through the descriptor,
// so a link planted at the socket's path or above it reaches nothing.
func DialBeneath(root, rel string) (*net.UnixConn, error) {
	socket, err := OpenBeneath(root, rel, unix.O_PATH, 0)
	if err != nil {
		return nil, err
	}
	defer socket.Close()
	address := "/proc/self/fd/" + strconv.Itoa(int(socket.Fd()))
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: address, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("area: connect to %s beneath %s: %w", rel, root, err)
	}
	return conn, nil
}

// OpenWorktree opens the worktree named name directly under hubRoot as a directory, and follows no symbolic link.
// It refuses a name CheckWorktreeName refuses.
func OpenWorktree(hubRoot, name string) (*os.File, error) {
	if err := CheckWorktreeName(name); err != nil {
		return nil, err
	}
	return OpenBeneath(hubRoot, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
}

// ChdirWorktree changes the working directory to the worktree named name directly under hubRoot, and answers its path.
// It opens the worktree as OpenWorktree does and enters it through the descriptor.
// It refuses a descriptor whose directory, as the kernel names it, has a parent other than hubRoot, a canonical path.
func ChdirWorktree(hubRoot, name string) (string, error) {
	worktree, err := OpenWorktree(hubRoot, name)
	if err != nil {
		return "", err
	}
	defer worktree.Close()
	cwd, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(worktree.Fd())))
	if err != nil {
		return "", fmt.Errorf("area: read the path of the worktree %s: %w", name, err)
	}
	if filepath.Dir(cwd) != hubRoot {
		return "", fmt.Errorf("area: the worktree %s opened as %s, whose parent is not the hub root %s", name, cwd, hubRoot)
	}
	if err := unix.Fchdir(int(worktree.Fd())); err != nil {
		return "", fmt.Errorf("area: change to the worktree %s beneath %s: %w", name, hubRoot, err)
	}
	return cwd, nil
}

// ChdirBeneath changes the working directory to the directory rel under root, and follows no symbolic link on the way.
func ChdirBeneath(root, rel string) error {
	directory, err := OpenBeneath(root, rel, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer directory.Close()
	if err := unix.Fchdir(int(directory.Fd())); err != nil {
		return fmt.Errorf("area: change to %s beneath %s: %w", rel, root, err)
	}
	return nil
}
