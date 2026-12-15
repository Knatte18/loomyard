// boltpushretry.go holds the retry of a rejected Bolt push: the fetch, the replay or realign, and the second push.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// retryBoltPush replays or realigns the board's local commits onto origin's and pushes again, after a rejected push.
// It holds the push lock across the replay and the push, and the board write lock across the replay alone,
// so no board write waits on the fetch or the push.
// It stays admitted by the process's pause gate until both locks are released.
// A held write lock or an uncommitted change on a replayed path reports a deferral, with nothing changed.
// A replay that stops returns ErrReplayConflict, and a second rejection returns gitrepo.ErrPushRejected.
// Inside a tent, for the hub's own Bolt checkout, the host fetches and replays or realigns under its own locks.
// A pull the host skips reports a deferral, and the push itself still runs here.
func retryBoltPush(rec *Mutations, reader *snapshotReader, boardDir string) (deferred bool, err error) {
	writeLockPath, err := BoltLockPath(boardDir, fabriclayout.BoardWriteLockFile)
	if err != nil {
		return false, err
	}
	route, err := tentBoardRoute(boardDir)
	if err != nil {
		return false, err
	}
	leaveGate := pauserecord.Admit(pushLockGateOp)
	defer leaveGate()
	repo := reader.repo(boardDir)
	if route != nil {
		skip, _, err := route.pull()
		if err != nil {
			return false, err
		}
		if skip != "" {
			return true, nil
		}
	} else if err := repo.Fetch(); err != nil {
		return false, fmt.Errorf("fabricengine: fetch the board in %s: %w", boardDir, err)
	}
	pushLockPath, err := repo.PushLockPath()
	if err != nil {
		return false, err
	}
	pushLock, err := acquireHookedLock(pushLockPath)
	if err != nil {
		return false, fmt.Errorf("fabricengine: acquire push lock: %w", err)
	}
	defer func() { _ = pushLock.Release() }()
	if route == nil {
		writeLock, held, err := lock.TryAcquireWriteLock(writeLockPath)
		if err != nil {
			return false, fmt.Errorf("fabricengine: acquire board write lock: %w", err)
		}
		if !held {
			return true, nil
		}
		deferred, err = realignOrReplayBoltOntoUpstream(rec, repo, boardDir)
		_ = writeLock.Release()
		if deferred || err != nil {
			return deferred, err
		}
	}
	ns, err := originNamespaceAt(repo, boardDir)
	if err != nil {
		return false, err
	}
	return false, repo.PushRebaseFree(ns)
}
