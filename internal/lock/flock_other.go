//go:build !linux

// flock_other.go refuses to lock an already open lock file on a platform that has no such lock built.

package lock

import (
	"errors"
	"os"
)

// flockFile refuses: a lock on a file opened without following a symlink is built for Linux only.
func flockFile(file *os.File, wait bool) (release func() error, locked bool, err error) {
	return nil, false, errors.New("lock: a lock that follows no symlink is built for Linux only")
}
