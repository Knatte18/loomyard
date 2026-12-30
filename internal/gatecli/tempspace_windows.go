// tempspace_windows.go reads the space of a volume on Windows.

package gatecli

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// readTempSpace returns the size of the volume that holds dir and the space on it the caller may still use.
func readTempSpace(dir string) (tempSpace, error) {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return tempSpace{}, fmt.Errorf("read the free space of %s: %w", dir, err)
	}
	var free, size uint64
	if err := windows.GetDiskFreeSpaceEx(path, &free, &size, nil); err != nil {
		return tempSpace{}, fmt.Errorf("read the free space of %s: %w", dir, err)
	}
	return tempSpace{freeMB: int64(free >> 20), sizeMB: int64(size >> 20)}, nil
}
