// stop.go ends the creel daemon of one hub.

package creelcli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
)

const (
	// daemonRole is the role an ended daemon is reported under.
	daemonRole = "creel-daemon"
	// endedDaemonReleaseWait bounds the wait for an ended daemon's lock to come free.
	endedDaemonReleaseWait = 5 * time.Second
)

// StopHubDaemon ends the daemon of the location's hub, whoever started it, and returns what it ended.
// location must lie inside a hub.
// A hub whose daemon does not run ends nothing.
// The next creel verb of the hub starts a daemon again.
func StopHubDaemon(location *lymcwd.Location) ([]runproc.Ended, error) {
	lockPath := hubgeom.CreelLockPath(location.HubPath)
	if held, err := lock.Held(lockPath); err != nil || !held {
		return nil, err
	}
	// A probe holds the lock for a moment and records itself, and must never be taken for the daemon.
	free, err := daemonLockFree(lockPath, lock.ProbeGrace)
	if err != nil || free {
		return nil, err
	}
	pid, startTime, found := lock.RunningHolder(lockPath)
	if !found {
		// The daemon may have exited by itself since the lock was last tried.
		free, err = daemonLockFree(lockPath, lock.ProbeGrace)
		if err != nil || free {
			return nil, err
		}
		return nil, fmt.Errorf("creel: the process that holds %s is not known (%s); way forward: end the hub's `lym creel daemon` process by hand", lockPath, lock.HolderNote(lockPath))
	}
	ended, err := runproc.EndProcess(pid, startTime, daemonRole)
	if err != nil {
		return ended, err
	}
	logger.Info("creel: ended the hub daemon", "hub", location.HubPath, "pid", pid)
	// A process reads as gone once its main thread has exited, while its other threads may still hold the lock.
	free, err = daemonLockFree(lockPath, endedDaemonReleaseWait)
	if err == nil && !free {
		err = fmt.Errorf("creel: %s is still held after the daemon, pid %d, was ended (%s)", lockPath, pid, lock.HolderNote(lockPath))
	}
	return ended, err
}

// daemonLockFree reports whether the daemon lock at lockPath comes free within wait, and leaves it free.
func daemonLockFree(lockPath string, wait time.Duration) (bool, error) {
	held, acquired, err := lock.AcquireWriteLockWithin(lockPath, wait)
	if err != nil || !acquired {
		return false, err
	}
	return true, held.Release()
}
