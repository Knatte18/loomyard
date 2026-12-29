// boltpushretry.go holds the retry of a rejected Bolt push: the fetch, the replay or realign, and the second push.

package fabricengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// retryBoltPush replays or realigns the board's local commits onto origin's and pushes again, after a rejected push.
// It takes the push lock and the board write lock itself, and no board write waits on the fetch or the push.
// It stays admitted by the pause gate the reader's context carries, else the process's, until both locks are released.
// The end of that context ends the fetch, the push and the wait for the push lock.
// A write lock still held after writeLockWait reports a deferral with nothing changed.
// So does an uncommitted change on a replayed path.
// A replay that stops returns ErrReplayConflict, and a second rejection returns gitrepo.ErrPushRejected.
func retryBoltPush(rec *Mutations, reader *snapshotReader, boardDir string, writeLockWait time.Duration) (deferred bool, err error) {
	writeLockPath, err := BoltLockPath(boardDir, fabriclayout.BoardWriteLockFile)
	if err != nil {
		return false, err
	}
	leaveGate, err := pauserecord.AdmitContext(reader.callContext(), pushLockGateOp)
	if err != nil {
		return false, fmt.Errorf("fabricengine: replay the board at %s: %w", boardDir, err)
	}
	defer leaveGate()
	repo := reader.repo(boardDir)
	if err := reader.fetchAndDropCleanAnswers(repo); err != nil {
		return false, fmt.Errorf("fabricengine: fetch the board in %s: %w", boardDir, err)
	}
	pushLockPath, err := repo.PushLockPath()
	if err != nil {
		return false, err
	}
	pushLock, err := acquireHookedLock(reader.callContext(), pushLockPath)
	if err != nil {
		return false, fmt.Errorf("fabricengine: acquire push lock: %w", err)
	}
	defer func() { _ = pushLock.Release() }()
	writeLock, acquired, err := lock.AcquireWriteLockWithin(writeLockPath, writeLockWait)
	if err != nil {
		return false, fmt.Errorf("fabricengine: acquire board write lock: %w", err)
	}
	if !acquired {
		return true, nil
	}
	deferred, err = realignOrReplayBoltOntoUpstream(rec, repo, boardDir)
	_ = writeLock.Release()
	if deferred || err != nil {
		return deferred, err
	}
	return false, publishCheckout(reader, boardDir)
}
