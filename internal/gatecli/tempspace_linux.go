// tempspace_linux.go reads the space of a filesystem on Linux.

package gatecli

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// readTempSpace returns the size of the filesystem that holds dir and the space on it the caller may still use.
func readTempSpace(dir string) (tempSpace, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(dir, &stat); err != nil {
		return tempSpace{}, fmt.Errorf("read the free space of %s: %w", dir, err)
	}
	return tempSpace{freeMB: int64(stat.Bavail) * int64(stat.Bsize) >> 20, sizeMB: int64(stat.Blocks) * int64(stat.Bsize) >> 20}, nil
}
