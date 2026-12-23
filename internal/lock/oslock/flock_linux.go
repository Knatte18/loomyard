// flock_linux.go opens a lock file for its holder record.

package oslock

import (
	"fmt"
	"os"
	"syscall"
)

// openRecordFile opens the existing lock file at lockPath with flag, one of the access modes of os.OpenFile.
// It follows no symlink at lockPath itself and takes only a regular file.
func openRecordFile(lockPath string, flag int) (*os.File, error) {
	// O_NONBLOCK keeps the open of a FIFO standing at the path from waiting for its other end.
	file, err := os.OpenFile(lockPath, flag|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", lockPath)
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}
