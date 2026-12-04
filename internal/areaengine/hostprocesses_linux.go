//go:build linux

// hostprocesses_linux.go finds the process that holds a file lock and the server that listens on a tmux socket.

package areaengine

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// locksFile is the proc file that lists every file lock the kernel holds.
const locksFile = "locks"

// LockHolder answers the pid of the process holding an exclusive flock on the file of device dev and inode ino.
// It answers false when no process holds one.
// A process waiting for the lock holds none.
// The caller names the file by device and inode, taken from a descriptor it opened, so no path is resolved here.
func (p Proc) LockHolder(dev, ino uint64) (int, bool, error) {
	path := filepath.Join(p.Root, locksFile)
	file, err := os.Open(path)
	if err != nil {
		return 0, false, fmt.Errorf("area: read %s: %w", path, err)
	}
	defer file.Close()
	// The kernel names a locked file as its device's major and minor numbers in hexadecimal and its inode.
	locked := fmt.Sprintf("%02x:%02x:%d", unix.Major(dev), unix.Minor(dev), ino)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		// A line reads `<id>: FLOCK ADVISORY WRITE <pid> <file> <start> <end>`; a waiter's has `->` after its id.
		fields := strings.Fields(scanner.Text())
		if len(fields) < 6 || fields[1] != "FLOCK" || fields[3] != "WRITE" || fields[5] != locked {
			continue
		}
		pid, err := strconv.Atoi(fields[4])
		if err != nil {
			return 0, false, fmt.Errorf("area: %s names the lock holder %q, which is no pid: %w", path, fields[4], err)
		}
		return pid, true, nil
	}
	if err := scanner.Err(); err != nil {
		return 0, false, fmt.Errorf("area: read %s: %w", path, err)
	}
	return 0, false, nil
}

// HostTmuxServer answers the pid of the tmux server listening on the socket at socketPath, as the kernel reports it.
// It answers false when the socket is absent or nothing listens on it.
func HostTmuxServer(socketPath string) (int, bool, error) {
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socketPath, Net: "unix"})
	if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("area: connect to the tmux socket %s: %w", socketPath, err)
	}
	defer conn.Close()
	peer, err := readPeer(conn)
	if err != nil {
		return 0, false, fmt.Errorf("area: tell who listens on the tmux socket %s: %w", socketPath, err)
	}
	defer peer.close()
	return peer.PID, true, nil
}
