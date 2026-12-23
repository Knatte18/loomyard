// coalesce.go holds coalescePush, the loop that runs a step under one absorbing lock until it stops progressing.
// It also holds the two-sided rebase-free push built on that loop.

package fabricengine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// pushLockGateOp names the pause-gate operation a process marks while it wants or holds a push lock.
// A pusher stays admitted from before its first lock until it releases the last,
// so a pause holds a pusher only while it holds no lock that other pushers wait on.
const pushLockGateOp = "push-lock"

// coalescePush runs step under one absorbing lock, looping while step reports progressed=true.
// It waits at most lockWait for the lock, and fabriclayout.LockWaitUnbounded waits until the lock is free.
// A lock still held once the wait runs out returns an error wrapping ErrPushLockBusy, with step never run.
// It returns on the first false or error from step and releases the lock.
// It stays admitted through the pause gate ctx carries, else the process's, until the release.
// A wait there that the carried gate's context ends returns that context's error, with no lock taken.
// The end of ctx ends an unbounded wait for the lock the same way.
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

// pushSideDetached pushes one side of a detached push and reports whether the side landed.
// A side with a ceiling in opts landed once origin holds the ceiling.
// A recorded push failure, a deferral and an ended branch leave the commits unpushed for a later push:
// each returns landed false and a nil error.
func pushSideDetached(rec *Mutations, hubPath, side, path string, opts SyncOptions, retryRecords func(reader *snapshotReader, path string) (bool, error)) (landed bool, err error) {
	if opts.ceiling != "" {
		unpushed, err := unpushedUnder(path, opts.ceiling)
		if err != nil || !unpushed {
			return err == nil, err
		}
	}
	err = pushClassified(rec, hubPath, side, path, opts, retryRecords)
	var failed *PushFailedError
	switch {
	case err == nil:
	case errors.As(err, &failed):
		logger.Warn("fabricengine: push failed and was recorded; commits left unpushed", "path", path, "class", string(failed.Record.Class), "error", err)
		return false, nil
	default:
		return false, err
	}
	unpushed, err := unpushedUnder(path, opts.ceiling)
	if err != nil {
		return false, fmt.Errorf("fabricengine: push %s side at %s: %w", side, path, err)
	}
	return !unpushed, nil
}

// CoalescePushBothAt pushes warp and weft under fabric's absorbing push lock.
// It loops until neither side's HEAD advances, and it honors SkipGit and SkipPush.
// weftPath must be non-empty, since the lock lives under its .weft/ directory.
// warpPath may be empty, in which case only the weft side is pushed.
// It blocks until the lock is free.
func CoalescePushBothAt(warpPath, weftPath string, opts SyncOptions) (res fabriclayout.PushResult, err error) {
	return coalescePushSides(fabriclayout.PushSpawn{WarpPath: warpPath, WeftPath: weftPath}, opts, fabriclayout.MachineNames{}, "CoalescePushBothAt", acquirePushLock(opts.callContext(), fabriclayout.LockWaitUnbounded))
}

// CoalescePushRequest pushes the sides req carries under fabric.push.lock.
// When the lock is held, it returns nil at once with nothing pushed.
// It leaves its commits to the lock holder through the pending flags it marked first.
// req.WeftPath must be non-empty, since the lock lives under the records worktree.
// A takeover entry of a machine here does not hold returns a *TakeoverError, with no side pushed after the rejection.
func CoalescePushRequest(req fabriclayout.PushSpawn, opts SyncOptions, here fabriclayout.MachineNames) (res fabriclayout.PushResult, err error) {
	return coalescePushSides(req, opts, here, "CoalescePushRequest", lock.TryAcquireWriteLock)
}

// coalescePushSides runs the two-sided rebase-free push of req under fabric.push.lock.
// It takes the lock through acquire and flags the sides req carries as owed.
// A rejected records push reads on origin the run req.TeardownSlug names, or req.PauseSlug for the prime.
// caller names the public entry point in the error for a missing weft path.
// A process that supplied no run-records paths, or with non-zero here no status codec, is refused before the lock.
// For the duration of the call it installs a gate deferral:
// a pause at the gate before an acquire of the lock puts the flags of the owed sides back, and the process exits.
func coalescePushSides(req fabriclayout.PushSpawn, opts SyncOptions, here fabriclayout.MachineNames, caller string, acquire func(lockPath string) (*lock.FileLock, bool, error)) (res fabriclayout.PushResult, err error) {
	warpPath, weftPath := req.WarpPath, req.WeftPath
	hubRoot := ""
	if warpPath != "" {
		hubRoot = filepath.Dir(warpPath)
	}
	rec := NewMutations(hubRoot)
	defer func() { res.Mutations = rec.Snapshot() }()

	needed := []fabriccore.RequiredSeam{fabriccore.SeamRunRecordPaths}
	if !here.IsZero() {
		needed = append(needed, fabriccore.SeamStatusCodec)
	}
	if err := refuseUnsuppliedSeams(needed...); err != nil {
		return fabriclayout.PushResult{}, err
	}
	if opts.SkipGit || opts.SkipPush {
		return fabriclayout.PushResult{}, nil
	}
	if weftPath == "" {
		return fabriclayout.PushResult{}, fmt.Errorf("fabricengine: %s requires a weft path for the absorbing push lock", caller)
	}

	hubPath := filepath.Dir(weftPath)
	reads := newSnapshotReader(hubPath, nil)
	lockDir, err := ensureWeftLockDirAt(reads.repo(weftPath), weftPath)
	if err != nil {
		return fabriclayout.PushResult{}, err
	}
	// A review pair's branches carry another author's name, so neither side is ever pushed.
	if review, err := isReviewSibling(hubPath, filepath.Base(weftPath)); err != nil || review {
		return fabriclayout.PushResult{}, err
	}
	runSlug := req.TeardownSlug
	if runSlug == "" {
		runSlug = req.PauseSlug
	}

	owed := map[string]fabriclayout.PushSpawn{pushSideRecords: {WeftPath: weftPath, PauseSlug: req.PauseSlug, TeardownSlug: req.TeardownSlug, ParentLocked: req.ParentLocked}}
	if warpPath != "" {
		owed[pushSideCode] = fabriclayout.PushSpawn{WarpPath: warpPath, PauseSlug: req.PauseSlug, TeardownSlug: req.TeardownSlug, ParentLocked: req.ParentLocked}
	}

	codeOpts := opts
	codeOpts.AfterRecords = true
	defer pauserecord.SetGateDeferral(pushDeferral(lockDir, owed, exitDeferred))()

	readHeads := func() (map[string]string, error) {
		warp, err := headOrEmpty(reads, warpPath)
		if err != nil {
			return nil, err
		}
		weft, err := headOrEmpty(reads, weftPath)
		if err != nil {
			return nil, err
		}
		return map[string]string{pushSideCode: warp, pushSideRecords: weft}, nil
	}

	step := func() (progressed bool, err error) {
		before, err := readHeads()
		if err != nil {
			return false, err
		}

		// The records side goes first, and the code side only once the records side landed.
		recordsLanded := true
		if before[pushSideRecords] != "" {
			recordsOpts := opts
			heldSlug, _ := fabriclayout.WeftWarpSlug(filepath.Base(weftPath))
			if recordsOpts.ceiling, err = recordsCeilingAt(newSnapshotReader(hubPath, nil), hubPath, weftPath, heldSlug); err != nil {
				return false, err
			}
			retryWeft := func(reader *snapshotReader, path string) (bool, error) {
				return retryWeftPush(rec, reader, hubPath, path, runSlug, here, recordsOpts.ceiling)
			}
			recordsLanded, err = pushSideDetached(rec, hubPath, fabriclayout.RepoRecords, weftPath, recordsOpts, retryWeft)
			if err != nil {
				return false, err
			}
		}
		if recordsLanded && warpPath != "" && before[pushSideCode] != "" {
			if _, err := pushSideDetached(rec, hubPath, fabriclayout.RepoCode, warpPath, codeOpts, nil); err != nil {
				return false, err
			}
		}

		after, err := readHeads()
		if err != nil {
			return false, err
		}
		return fabriccore.SidesProgressed(before, after), nil
	}

	_, err = coalesceFlagged(opts.callContext(), lockDir, owed, acquire, step)
	return fabriclayout.PushResult{}, err
}
