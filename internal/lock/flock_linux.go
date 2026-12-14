// flock_linux.go locks an already open lock file with flock(2).

package lock

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// flockFile takes the exclusive flock of file, waiting for it when wait is set.
// It reports whether the lock was taken, and returns the release that unlocks and closes file.
func flockFile(file *os.File, wait bool) (release func() error, locked bool, err error) {
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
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
	return func() error {
		return errors.Join(syscall.Flock(int(file.Fd()), syscall.LOCK_UN), file.Close())
	}, true, nil
}
