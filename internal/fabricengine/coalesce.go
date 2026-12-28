// coalesce.go holds coalescePush, the loop that runs a step under one absorbing lock until it stops progressing.

package fabricengine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// pushLockGateOp names the pause-gate operation a process marks while it wants or holds a push lock.
// A pusher stays admitted from before its first lock until it releases the last,
// so a pause holds a pusher only while it holds no lock that other pushers wait on.
const pushLockGateOp = "push-lock"

// coalescePush runs step under one absorbing lock until step reports progressed=false or an error,
// and releases the lock before it returns.
// It waits at most lockWait for the lock, and fabriclayout.LockWaitUnbounded waits until the lock is free.
// A lock still held once the wait runs out returns an error wrapping ErrPushLockBusy, with step never run.
// It stays admitted through the pause gate ctx carries, else the process's, until the release.
// The end of the carried gate's context ends a wait at that gate, with no lock taken.
// The end of ctx ends an unbounded wait for the lock.
func coalescePush(ctx context.Context, lockPath string, lockWait time.Duration, step func() (progressed bool, err error)) error {
	leaveGate, err := pauserecord.AdmitContext(ctx, pushLockGateOp)
	if err != nil {
		return fmt.Errorf("fabricengine: take the push lock %s: %w", lockPath, err)
	}
	defer leaveGate()
	l, acquired, err := acquirePushLock(ctx, lockWait)(lockPath)
	if err != nil {
		return err
	}
	if !acquired {
		return fmt.Errorf("%w: %s is still held after %s (%s)", ErrPushLockBusy, lockPath, lockWait, lock.HolderNote(lockPath))
	}
	defer func() { _ = l.Release() }()

	for {
		progressed, err := step()
		if err != nil {
			return err
		}
		if !progressed {
			return nil
		}
	}
}

// headOrEmpty returns the HEAD SHA of the repository at path, or "" when HEAD is unborn.
// An empty path returns "" and never resolves to the process's working directory.
func headOrEmpty(reader *snapshotReader, path string) (string, error) {
	if path == "" {
		return "", nil
	}
	sha, err := reader.repo(path).CurrentSHA()
	if err == nil {
		return sha, nil
	}
	if errors.Is(err, gitrepo.ErrNoCommits) {
		return "", nil
	}
	return "", err
}
