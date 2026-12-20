// ramroot_linux.go mounts and measures the tmpfs of the RAM root.

package farmserve

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Knatte18/lymnet/netlog"
)

// tmpfsType is the file system type of the RAM root.
const tmpfsType = "tmpfs"

// mountTmpfs mounts a tmpfs of size at the directory dir, unless one is mounted there already.
// One already mounted keeps its size and owner: the farm machine mounts the RAM root for the farm user,
// and a server without root may not change that mount.
func mountTmpfs(dir, size string) error {
	mounted, err := tmpfsMountedAt(dir)
	if err != nil {
		return err
	}
	if mounted {
		netlog.Info("farmserve: keeps the tmpfs mounted at the RAM root", "dir", dir)
		return nil
	}
	return syscall.Mount(tmpfsType, dir, tmpfsType, 0, "size="+size)
}

// tmpfsMountedAt reports whether a tmpfs is mounted at dir itself.
// It reads the mount table, since a statfs of dir answers for whatever file system holds it.
func tmpfsMountedAt(dir string) (bool, error) {
	// The mount table names mount points with their symlinks resolved.
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false, err
	}
	table, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false, fmt.Errorf("read the mount table: %w", err)
	}
	for line := range strings.Lines(string(table)) {
		// The mount point is the fifth field, and the file system type follows the lone dash.
		fields, fileSystem, found := strings.Cut(line, " - ")
		mount := strings.Fields(fields)
		if found && len(mount) > 4 && mount[4] == resolved && strings.HasPrefix(fileSystem, tmpfsType+" ") {
			return true, nil
		}
	}
	return false, nil
}

// freeMB returns the free space of the root in MB.
func (r *ramRoot) freeMB() (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(r.dir, &stat); err != nil {
		return 0, fmt.Errorf("farmserve: read the free space of %s: %w", r.dir, err)
	}
	return int64(stat.Bavail) * int64(stat.Bsize) >> 20, nil
}

// sizeMB returns the size of the root in MB.
func (r *ramRoot) sizeMB() (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(r.dir, &stat); err != nil {
		return 0, fmt.Errorf("farmserve: read the size of %s: %w", r.dir, err)
	}
	return int64(stat.Blocks) * int64(stat.Bsize) >> 20, nil
}

// resizeTmpfs mounts the tmpfs at dir again at sizeMB MB, nosuid and nodev, with its other options kept.
// It needs the capability to mount over that tmpfs, which an own-user server holds over the one it mounted.
func resizeTmpfs(dir string, sizeMB int64) error {
	return syscall.Mount("", dir, "", syscall.MS_REMOUNT|syscall.MS_NOSUID|syscall.MS_NODEV, fmt.Sprintf("size=%dm", sizeMB))
}
