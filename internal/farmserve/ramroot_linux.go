// ramroot_linux.go mounts and measures the tmpfs of the RAM root.

package farmserve

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/logger"
)

// tmpfsType is the file system type of the RAM root.
const tmpfsType = "tmpfs"

// mountTmpfs mounts a tmpfs of size at the directory dir, or resizes the one mounted there.
// A resize the kernel refuses is warned about and leaves the old size, which is no error.
func mountTmpfs(dir, size string) error {
	mounted, err := tmpfsMountedAt(dir)
	if err != nil {
		return err
	}
	options := "size=" + size
	if !mounted {
		return syscall.Mount(tmpfsType, dir, tmpfsType, 0, options)
	}
	err = syscall.Mount(tmpfsType, dir, tmpfsType, syscall.MS_REMOUNT, options)
	// The kernel answers EINVAL for a size below what the tmpfs already holds.
	if errors.Is(err, syscall.EINVAL) {
		logger.Warn("farmserve: the RAM root refused its new size and keeps the old one", "dir", dir, "size", size, "err", err)
		return nil
	}
	return err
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
