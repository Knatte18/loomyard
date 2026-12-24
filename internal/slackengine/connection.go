// connection.go tells whether a relay has claimed the machine's connection to Slack.

package slackengine

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lock"
)

// Connected reports whether a relay has claimed the machine's Socket Mode connection.
// The claim holds before the first dial succeeds and while a dropped connection is dialed again.
func Connected(paths MachinePaths) (bool, error) {
	if _, err := os.Stat(filepath.Dir(paths.SocketLockPath)); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	held, acquired, err := lock.TryAcquireWriteLock(paths.SocketLockPath)
	if err != nil {
		return false, err
	}
	if !acquired {
		return true, nil
	}
	return false, held.Release()
}
