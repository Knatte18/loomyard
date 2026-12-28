// teardownlock.go holds the per-slug teardown lock that orders a pair against its pushes and its removal.
// The lock file lives under the hub scratch directory, outside both worktrees, so a removal never deletes it.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ErrPairPushRunning is the sentinel a refusal wraps when another holder keeps the pair's teardown lock past the wait.
// Nothing has been mutated or pushed when it is returned.
var ErrPairPushRunning = errors.New("a push of the pair is still running")

// removeAfterTeardownHook, nil in production, runs inside a removal after the worktree teardown
// and before the lock release.
var removeAfterTeardownHook func()

// removeAfterLockHook, nil in production, runs inside a removal right after it takes the teardown lock.
// Its error is returned as that step's failure, with both worktrees still in place.
var removeAfterLockHook func() error

// ErrPairBusy is the sentinel a local removal's error wraps when another writer holds a lock it would otherwise wait on.
// Nothing has been changed when it is returned, so the caller retries once the writer lets go.
var ErrPairBusy = errors.New("the pair is busy: another writer holds its lock")

// ensureTeardownLockDir creates the directory of slug's teardown lock,
// confined to the hub even where a symlink is planted at any component.
func ensureTeardownLockDir(hubPath, slug string) error {
	root, err := os.OpenRoot(hubPath)
	if err != nil {
		return fmt.Errorf("open hub root %s: %w", hubPath, err)
	}
	defer root.Close()

	dirRel, err := hubRel(hubPath, filepath.Dir(fabriclayout.TeardownLockPath(hubPath, slug)))
	if err != nil {
		return err
	}
	if err := root.MkdirAll(dirRel, 0o755); err != nil {
		return fmt.Errorf("create teardown lock dir %s: %w", dirRel, err)
	}
	return nil
}

// teardownSharedPollInterval is the longest pause between two tries at a teardown lock a push waits for.
const teardownSharedPollInterval = time.Second

// acquireTeardownShared takes slug's teardown lock shared and returns its release function.
// A zero wait makes one try.
// A positive wait blocks until the lock is free or wait has passed, and in the second case reports acquired false.
// The wait is bounded and short, so it sits outside the unbounded-wait rule of the daemon wakeups.
func acquireTeardownShared(hubPath, slug string, wait time.Duration) (release func(), acquired bool, err error) {
	if err := ensureTeardownLockDir(hubPath, slug); err != nil {
		return nil, false, err
	}
	lockPath := fabriclayout.TeardownLockPath(hubPath, slug)
	deadline := time.Now().Add(wait)
	for {
		held, ok, err := lock.TryAcquireReadLock(lockPath)
		if err != nil {
			return nil, false, fmt.Errorf("fabricengine: take the teardown lock: %w", err)
		}
		if ok {
			return func() { _ = held.Release() }, true, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, false, nil
		}
		time.Sleep(min(teardownSharedPollInterval, remaining))
	}
}

// lockPairTeardown takes slug's teardown lock exclusive, waiting at most t.teardownWait.
// With try set it makes one attempt instead and returns an error wrapping ErrPairBusy when the lock is held.
// When the wait runs out it returns an error wrapping ErrPairPushRunning that names rerun, the command that retries it.
// A lock file this call creates is recorded in rec, whether or not the lock was won, since the file outlives the call.
func (t *Topology) lockPairTeardown(rec *Mutations, l *lymcwd.Location, slug string, try bool, rerun string) (release func(), err error) {
	lockPath := fabriclayout.TeardownLockPath(l.HubPath, slug)
	existed := pathPresent(lockPath)
	if err := ensureTeardownLockDir(l.HubPath, slug); err != nil {
		return nil, err
	}
	var held *lock.FileLock
	var acquired bool
	if try {
		held, acquired, err = lock.TryAcquireWriteLock(lockPath)
	} else {
		held, acquired, err = lock.AcquireWriteLockWithin(lockPath, t.teardownWait)
	}
	if !existed && pathPresent(lockPath) {
		rec.Append(fabriclayout.KindFileWritten, lockPath, "")
	}
	if err != nil {
		return nil, fmt.Errorf("take the teardown lock of the pair %q: %w", slug, err)
	}
	if !acquired {
		return nil, teardownLockRefusal(lockPath, slug, try, rerun)
	}
	return func() { _ = held.Release() }, nil
}

// teardownLockRefusal returns the refusal for the teardown lock of slug at lockPath that another holder kept.
// With try set it wraps ErrPairBusy after one attempt; otherwise it wraps ErrPairPushRunning and names rerun.
func teardownLockRefusal(lockPath, slug string, try bool, rerun string) error {
	sentinel := ErrPairPushRunning
	if try {
		sentinel = ErrPairBusy
	}
	return fmt.Errorf("%s (%s): %w", fabriccore.TeardownLockRefusal(slug, try, rerun), lock.HolderNote(lockPath), sentinel)
}
