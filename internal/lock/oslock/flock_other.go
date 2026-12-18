//go:build !linux

// flock_other.go refuses to lock an already open lock file on a platform that has no such lock built.

package oslock

import (
	"errors"
	"os"
)

// LockFile refuses: a lock on an open file is built for Linux only.
func LockFile(file *os.File, wait bool) (*Lock, bool, error) {
	return nil, false, errors.New("lock: a lock that follows no symlink is built for Linux only")
}
