// sync.go is the background pusher that backs the board up to the remote.
// Writes only touch the filesystem; Sync carries those changes to GitHub.
// Concurrent syncs coalesce in the absorbing-lock loop of the fabricengine package;
// this file supplies the commit and push step.
// A top-level push lock serializes pushers across processes;
// concurrent sync processes block, then exit quickly once there is nothing to do,
// and the background pusher waits on the push lock and the board write lock only for a bounded time.
// The write path starts the board's background pusher detached (see spawn.go) so it never waits.
package boardengine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	flock "github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pushledger"
)

// writeLockFile aliases fabriclayout.BoardWriteLockFile, which declares the literal.
// The name lives in fabric's layout because a stencil-seeding commit verb outside boardengine must take the same lock.
const writeLockFile = fabriclayout.BoardWriteLockFile

// Sync commits pending changes and pushes to the remote, looping until clean and unpushed changes are gone.
// It waits for the board's push lock as long as another push holds it.
// Each local change a push's replay lost or refused is recorded in the hub's event record, the push's error or not.
// skipGit disables it entirely;
// skipPush commits locally but skips the push.
// A push that leaves the board level with origin removes the board's entry from the hub's push ledger,
// and a failure to remove it is logged, since the push already landed.
// It passes the pause gate ctx carries, else the process's, before it waits for the push lock,
// and a wait there that the carried gate's context ends returns that context's error.
// The end of ctx also ends a remote git call that runs under it.
func Sync(ctx context.Context, boardPath string, skipGit, skipPush bool) error {
	if err := syncBoard(boardPath, skipGit, skipPush, fabriclayout.LockWaitUnbounded, fabricengine.SyncOptions{Context: ctx}); err != nil || skipGit || skipPush {
		return err
	}
	SettleOwedPush(boardPath)
	return nil
}

// SettleOwedPush removes the board's entry from the hub's push ledger once the board at boardPath is level with origin.
// A caller runs it after each push of the board's checkout,
// so a push by any path ends the owed period the hub's sync age counts, not only a push of the board's pusher.
// A board holding an uncommitted change or a commit origin lacks keeps its entry.
// A failure is logged and not returned: the push already landed, so it leaves only a stale sync age.
func SettleOwedPush(boardPath string) {
	if err := settleOwedPush(boardPath); err != nil {
		logger.Warn("boardengine: the board's owed push stays in the push ledger", "path", boardPath, "error", err)
	}
}

// settleOwedPush removes the board's entry from the hub's push ledger when the board at boardPath is level with origin.
// It removes the entry only while the entry holds the owed start and last attempt read before the level check,
// so an entry a pusher rewrote for a commit made after that check stands.
func settleOwedPush(boardPath string) error {
	hubPath := filepath.Dir(boardPath)
	owed, found, err := pushledger.Read(hubPath, pushledger.BoardKey)
	if err != nil || !found {
		return err
	}
	bolt := fabricengine.NewBolt(boardPath)
	uncommitted, err := bolt.HasUncommitted()
	if err != nil || uncommitted {
		return err
	}
	unpushed, err := bolt.HasUnpushed()
	if err != nil || unpushed {
		return err
	}
	return pushledger.Update(hubPath, pushledger.BoardKey, func(cur pushledger.Entry, found bool) (pushledger.Entry, bool, error) {
		if owedEntryStands(cur, found, owed) {
			return cur, true, nil
		}
		return pushledger.Entry{}, false, nil
	})
}

// owedEntryStands reports whether the push ledger's entry cur outlives the removal of the owed entry.
// It does when the ledger holds an entry whose owed start or last attempt differs from owed's.
func owedEntryStands(cur pushledger.Entry, found bool, owed pushledger.Entry) bool {
	return found && (!cur.FirstOwed.Equal(owed.FirstOwed) || !cur.LastAttempt.Equal(owed.LastAttempt))
}

// syncStepProgressed reports whether a sync step progressed, so that another pass runs:
// it committed, or its push recorded losses.
// The lines a loss appends are a commit the push did not carry, so the next pass pushes them.
func syncStepProgressed(committed bool, losses int) bool {
	return committed || losses > 0
}

// PusherSync commits the board's uncommitted files and pushes the board once.
// It serves a caller that retries on its own schedule, so it never waits without bound.
// A push lock or board write lock still held once the board's push lock wait runs out is an owed failure.
// That failure wraps fabricengine.ErrPushLockBusy.
// An owed failure is returned, leaving the commit for the next push, with no failed-push record and no notice.
// With pushes off it commits and does not push, and with git off it does nothing.
// Its network calls go through the gate ctx carries, else the process's, and end with ctx.
func (b *Board) PusherSync(ctx context.Context) error {
	lockWait := b.pushLockWait
	if lockWait == 0 {
		lockWait = fabriclayout.StatusPushLockWait
	}
	return syncBoard(b.boardPath, b.skipGit, b.skipPush, lockWait, fabricengine.SyncOptions{OwedUnrecorded: true, SingleAttempt: true, Context: ctx})
}

// networkContext returns ctx, or the background, which carries no network gate, when ctx is nil.
func networkContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// syncBoard is Sync with the wait for the push lock and the board write lock, and the options of its push.
// The push lock's pause admission and the push go through the network gate push.Context carries.
func syncBoard(boardPath string, skipGit, skipPush bool, lockWait time.Duration, push fabricengine.SyncOptions) error {
	if skipGit {
		return nil
	}

	bolt := fabricengine.NewBolt(boardPath)

	step := func() (progressed bool, err error) {
		if err := ensureBoardIgnores(boardPath); err != nil {
			return false, err
		}

		committed, err := commitDirty(boardPath, bolt, lockWait)
		if err != nil {
			return false, err
		}
		if skipPush {
			return committed, nil
		}
		losses, err := bolt.Push(push)
		AppendReplayLosses(boardPath, "", losses)
		if err != nil {
			return false, fmt.Errorf("sync push: %w", err)
		}
		return syncStepProgressed(committed, len(losses)), nil
	}

	return bolt.Sync(networkContext(push.Context), lockWait, step)
}

// commitDirty stages and commits the working tree when it has changes, holding the board's write lock.
// It reports whether a commit was made.
// It waits for the write lock up to lockWait, and without bound when lockWait is fabriclayout.LockWaitUnbounded;
// a lock still held after the wait is an error wrapping fabricengine.ErrPushLockBusy.
func commitDirty(boardPath string, bolt *fabricengine.Bolt, lockWait time.Duration) (bool, error) {
	lockPath, err := fabricengine.BoltLockPath(boardPath, writeLockFile)
	if err != nil {
		return false, err
	}
	lock, err := acquireBoardWriteLock(lockPath, lockWait)
	if err != nil {
		return false, err
	}
	defer lock.Release()

	_, committed, err := bolt.Commit("board sync", fabricengine.SyncOptions{})
	if err != nil {
		return false, fmt.Errorf("sync commit: %w", err)
	}
	return committed, nil
}

// acquireBoardWriteLock takes the board write lock at lockPath.
// It waits up to lockWait, and without bound when lockWait is fabriclayout.LockWaitUnbounded.
// A lock still held after the wait is an error wrapping fabricengine.ErrPushLockBusy,
// so a retrying caller reads it as owed.
func acquireBoardWriteLock(lockPath string, lockWait time.Duration) (*flock.FileLock, error) {
	if lockWait == fabriclayout.LockWaitUnbounded {
		lock, err := flock.AcquireWriteLock(lockPath)
		if err != nil {
			return nil, fmt.Errorf("acquire write lock: %w", err)
		}
		return lock, nil
	}
	lock, acquired, err := flock.AcquireWriteLockWithin(lockPath, lockWait)
	if err != nil {
		return nil, fmt.Errorf("acquire write lock: %w", err)
	}
	if !acquired {
		return nil, fmt.Errorf("%w: board write lock %s is still held after %s (%s)", fabricengine.ErrPushLockBusy, lockPath, lockWait, flock.HolderNote(lockPath))
	}
	return lock, nil
}

// ensureBoardIgnores keeps the render manifest ignored in the board's .gitignore.
// It writes the file only when the manifest line is missing.
func ensureBoardIgnores(boardPath string) error {
	gitignorePath := filepath.Join(boardPath, ".gitignore")
	existing, err := os.ReadFile(gitignorePath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read .gitignore: %w", err)
	}

	for _, line := range strings.Split(string(existing), "\n") {
		if strings.TrimSpace(line) == renderManifestFile {
			return nil
		}
	}
	content := string(existing)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += renderManifestFile + "\n"
	if err := os.WriteFile(gitignorePath, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write .gitignore: %w", err)
	}
	return nil
}
