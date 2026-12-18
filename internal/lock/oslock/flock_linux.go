// flock_linux.go locks an already open lock file with flock(2).

package oslock

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// LockFile takes the exclusive flock of the open file, waiting for it when wait is set.
// It reports (lock, true, nil) on success, and (nil, false, nil) when the lock is held and wait is unset.
// The lock's Release unlocks file and closes it; a failed or refused take leaves file open for the caller.
func LockFile(file *os.File, wait bool) (*Lock, bool, error) {
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	var err error
	for {
		err = syscall.Flock(int(file.Fd()), how)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("acquire write lock on %s: %w", file.Name(), err)
	}
	return &Lock{release: func() error {
		return errors.Join(syscall.Flock(int(file.Fd()), syscall.LOCK_UN), file.Close())
	}}, true, nil
}
