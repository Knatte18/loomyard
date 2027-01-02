// stopunderway.go tells whether a stop of the hub or of one worktree is under way.
// Meanwhile it refuses the start of an orch or a dobby.

package orchcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
)

// HubStopUnderWay reports whether a stop of the whole hub at hubPath is under way, with a clause naming its process.
func HubStopUnderWay(hubPath string) (holder string, underWay bool, err error) {
	return stopLockHolder(fabriclayout.HubStopLockPath(hubPath))
}

// BeamStopUnderWay reports whether a stop of the worktree at location is under way, with a clause naming its process.
// A stop of the whole hub counts only while it stops this worktree.
func BeamStopUnderWay(location *lymcwd.Location) (holder string, underWay bool, err error) {
	return stopLockHolder(orchPaths(location).StopLockPath)
}

// stopLockHolder reports whether a stop holds the lock at lockPath, with a clause naming the holder.
// A lock whose holder died reads as free.
func stopLockHolder(lockPath string) (holder string, held bool, err error) {
	if _, err := os.Stat(lockPath); errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	// A shared probe never reads another probe as a stop, as two exclusive ones would read each other.
	probe, acquired, err := lock.TryAcquireReadLock(lockPath)
	if err != nil {
		return "", false, err
	}
	if !acquired {
		return lock.HolderNote(lockPath), true, nil
	}
	return "", false, probe.Release()
}

// refuseUnderStop returns an error while a stop of the hub or of the receiver's worktree is under way.
// That error wraps orchengine.ErrStopUnderWay.
// A caller that holds start.lock across this read and its start is never passed by a stop: the stop waits for that lock.
func (c *orchCLI) refuseUnderStop() error {
	worktree := c.location.WorktreeName
	for _, stop := range []struct{ target, lockPath string }{
		{"the whole hub", fabriclayout.HubStopLockPath(c.location.HubPath)},
		{worktree, c.paths.StopLockPath},
	} {
		holder, underWay, err := stopLockHolder(stop.lockPath)
		if err != nil {
			return fmt.Errorf("orch: read whether a stop of %s is under way: %w", stop.target, err)
		}
		if underWay {
			return fmt.Errorf("%w: %s is being stopped (%s); way forward: run `lym beam start` in %s once the stop has ended", orchengine.ErrStopUnderWay, stop.target, holder, worktree)
		}
	}
	return nil
}
