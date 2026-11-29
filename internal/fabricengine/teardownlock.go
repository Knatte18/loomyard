// teardownlock.go — the per-slug teardown lock that orders a pair against its pushes and its removal.
// The lock file lives under the hub scratch directory, outside both worktrees of the pair.
// Neither the file nor a child's working directory or log therefore sits in a tree that a removal deletes.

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
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// ErrPairPushRunning is the sentinel a refusal wraps when another holder keeps the pair's teardown lock past the wait.
// Nothing has been mutated or pushed when it is returned.
// Re-running the refused command once the holder finishes retries it whole.
var ErrPairPushRunning = errors.New("a push of the pair is still running")

// detachedPushHeldHook, nil in production, runs inside DetachedPush while it holds the teardown lock shared.
var detachedPushHeldHook func()

// removeAfterTeardownHook, nil in production, runs inside Remove right after the worktree teardown, before it releases the teardown lock.
var removeAfterTeardownHook func()

// removeAfterLockHook, nil in production, runs inside a removal right after it takes the teardown lock; its error is returned as that step's failure, with both worktrees still in place.
var removeAfterLockHook func() error

// ErrPairBusy is the sentinel a local removal's error wraps when another writer holds a lock the removal would otherwise wait on.
// Nothing has been changed when it is returned, so the caller retries once the writer lets go.
var ErrPairBusy = errors.New("the pair is busy: another writer holds its lock")

// ensureTeardownLockDir creates the directory of slug's teardown lock through an os.Root at the hub,
// so a symlink planted at any component that escapes the hub is refused.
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
// A positive wait polls the lock until it is free or wait has passed, and then reports acquired false.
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

// DetachedPush is the body of the detached push child:
// it pushes the sides req carries under the push lock, yielding to a removal of the pair.
// With req.TeardownSlug set it holds the pair's teardown lock shared for its whole run.
// It exits with a warning and a nil error when a removal holds that lock.
// A child also exits with a warning and a nil error when a worktree path it was given is no longer a directory.
// This holds with or without a teardown slug.
// The check runs before the child creates anything, so it leaves nothing at a removed path.
// A child whose pair's parent lock was not held at spawn (req.ParentLocked) exits when a pause covers it.
// It logs an Info line and returns a nil error before it takes the teardown lock or marks any flag.
// The commits stay local for the next push.
// here names this machine for the takeover read of a rejected records push, as CoalescePushRequest reads it.
func DetachedPush(hubPath string, req fabriclayout.PushSpawn, here fabriclayout.MachineNames) (fabriclayout.PushResult, error) {
	facts := fabriccore.DetachedPushFacts{
		ParentLocked:    req.ParentLocked,
		PauseCovers:     !req.ParentLocked && pauserecord.GateCovered(),
		TeardownSlugSet: req.TeardownSlug != "",
	}
	if skip := fabriccore.DetachedPushSkip(facts); skip != "" {
		logger.Info(skip, "slug", req.TeardownSlug)
		return fabriclayout.PushResult{}, nil
	}

	if facts.TeardownSlugSet {
		if err := ensureTeardownLockDir(hubPath, req.TeardownSlug); err != nil {
			return fabriclayout.PushResult{}, err
		}
		held, acquired, err := lock.TryAcquireReadLock(fabriclayout.TeardownLockPath(hubPath, req.TeardownSlug))
		if err != nil {
			return fabriclayout.PushResult{}, fmt.Errorf("fabricengine: take the teardown lock: %w", err)
		}
		facts.LockTried, facts.LockWon = true, acquired
		if skip := fabriccore.DetachedPushSkip(facts); skip != "" {
			logger.Warn(skip, "slug", req.TeardownSlug)
			return fabriclayout.PushResult{}, nil
		}
		defer func() { _ = held.Release() }()

		if detachedPushHeldHook != nil {
			detachedPushHeldHook()
		}
	}

	for _, worktree := range []string{req.WarpPath, req.WeftPath} {
		if worktree == "" {
			continue
		}
		info, err := os.Stat(worktree)
		facts.PathsRead = true
		facts.PathIsDir = append(facts.PathIsDir, err == nil && info.IsDir())
		if skip := fabriccore.DetachedPushSkip(facts); skip != "" {
			logger.Warn(skip, "path", worktree)
			return fabriclayout.PushResult{}, nil
		}
	}

	return CoalescePushRequest(req, SyncOptions{}, here)
}

// lockPairTeardown takes slug's teardown lock exclusive.
// It waits at most t.teardownWait for a push of the pair or another exclusive holder to let go of it.
// With try set it makes one attempt instead and returns an error wrapping ErrPairBusy when the lock is held.
// It returns the release function, or an error wrapping ErrPairPushRunning when the wait runs out;
// that error names rerun, the re-run of the caller's command that retries it.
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
		return nil, teardownLockRefusal(slug, try, rerun)
	}
	return func() { _ = held.Release() }, nil
}

// teardownLockRefusal is the refusal for a teardown lock of slug that another holder kept.
// With try set it wraps ErrPairBusy after one attempt; otherwise it wraps ErrPairPushRunning and names rerun.
func teardownLockRefusal(slug string, try bool, rerun string) error {
	sentinel := ErrPairPushRunning
	if try {
		sentinel = ErrPairBusy
	}
	return fmt.Errorf("%s: %w", fabriccore.TeardownLockRefusal(slug, try, rerun), sentinel)
}
