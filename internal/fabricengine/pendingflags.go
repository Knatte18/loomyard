// pendingflags.go holds the pending-flag protocol of fabric's records push lock, fabric.push.lock.
// A pusher that finds the lock held may leave its commits to the holder, which re-reads the flags after releasing.

package fabricengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

const (
	// pushSideCode and pushSideRecords are the keys of the owed map.
	pushSideCode    = "code"
	pushSideRecords = "records"
)

// errPendingFlagCorrupt marks a pending flag whose content does not decode.
var errPendingFlagCorrupt = errors.New("fabricengine: pending flag does not decode")

var takenFlagCounter atomic.Uint64

// pendingFlagPath returns the path of side's pending flag in lockDir.
func pendingFlagPath(lockDir, side string) string {
	return filepath.Join(lockDir, "pending."+side)
}

// exitDeferred ends a detached push child that a pause covers.
var exitDeferred = func() { os.Exit(0) }

// pushDeferral returns the function to call when a pause covers a detached push child:
// it marks every owed side pending again and calls exit, so the push is deferred and not failed.
// After earlier steps pushed, the flags put back may name sides with nothing left to push.
func pushDeferral(lockDir string, owed map[string]fabriclayout.PushSpawn, exit func()) func() {
	return func() {
		var sides []string
		for side := range owed {
			sides = append(sides, side)
		}
		sort.Strings(sides)
		if err := markPending(lockDir, owed); err != nil {
			logger.Warn("fabricengine: pending flags of a deferred push not written; the commits stay local for the next push", "lock_dir", lockDir, "error", err)
		}
		logger.Info("fabricengine: a pause covers the push; exiting with its pending flags put back", "sides", sides)
		exit()
	}
}

// markPending writes one flag per owed side into lockDir, atomically, so a reader sees no flag or a whole one.
func markPending(lockDir string, owed map[string]fabriclayout.PushSpawn) error {
	for side, req := range owed {
		narrowed := fabriclayout.PushSpawn{PauseSlug: req.PauseSlug, TeardownSlug: req.TeardownSlug, ParentLocked: req.ParentLocked}
		switch side {
		case pushSideCode:
			narrowed.WarpPath = req.WarpPath
		case pushSideRecords:
			narrowed.WeftPath = req.WeftPath
		default:
			return fmt.Errorf("fabricengine: unknown push side %q", side)
		}
		content, err := json.Marshal(narrowed)
		if err != nil {
			return fmt.Errorf("fabricengine: encode pending flag %s: %w", pendingFlagPath(lockDir, side), err)
		}
		if err := fsx.AtomicWriteBytes(pendingFlagPath(lockDir, side), content); err != nil {
			return fmt.Errorf("fabricengine: write pending flag: %w", err)
		}
	}
	return nil
}

// takePending takes side's pending flag out of lockDir and reports whether one was there.
// A flag that does not decode is still removed and reported found, with an error wrapping errPendingFlagCorrupt.
func takePending(lockDir, side string) (req fabriclayout.PushSpawn, found bool, err error) {
	flag := pendingFlagPath(lockDir, side)
	// The flag is renamed to a name private to this call before it is read and removed,
	// so a writer's rename onto the flag path never meets a sharing violation.
	taken := fmt.Sprintf("%s.taken.%d.%d", flag, os.Getpid(), takenFlagCounter.Add(1))
	if err := os.Rename(flag, taken); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fabriclayout.PushSpawn{}, false, nil
		}
		return fabriclayout.PushSpawn{}, false, fmt.Errorf("fabricengine: take pending flag %s: %w", flag, err)
	}
	content, readErr := os.ReadFile(taken)
	removeErr := os.Remove(taken)
	if readErr != nil {
		return fabriclayout.PushSpawn{}, true, fmt.Errorf("fabricengine: read pending flag %s: %w", flag, readErr)
	}
	if removeErr != nil {
		return fabriclayout.PushSpawn{}, true, fmt.Errorf("fabricengine: remove pending flag %s: %w", flag, removeErr)
	}
	if err := json.Unmarshal(content, &req); err != nil {
		return fabriclayout.PushSpawn{}, true, fmt.Errorf("%w: %s: %w", errPendingFlagCorrupt, flag, err)
	}
	return req, true, nil
}

// coalesceFlagged marks the owed sides pending in lockDir and runs step under fabric.push.lock there.
// It takes the lock through acquire, and runs step while step reports progress, taking the owed flags before each run.
// Each acquire passes the pause gate ctx carries, else the process's,
// and stays admitted until the release, so a pause never holds it while other pushers wait on it.
// A flag of an owed side found set again after the release has it take the lock and run step again.
// acquired is false only when the first acquire missed, which leaves the commits and flags to the current holder;
// a missed re-acquire after a step ran reports true, since the caller's own push landed.
func coalesceFlagged(ctx context.Context, lockDir string, owed map[string]fabriclayout.PushSpawn, acquire func(lockPath string) (*lock.FileLock, bool, error), step func() (progressed bool, err error)) (acquired bool, err error) {
	if err := markPending(lockDir, owed); err != nil {
		return false, err
	}
	lockPath := filepath.Join(lockDir, weftPushLockFile)

	for {
		leaveGate, err := pauserecord.AdmitContext(ctx, pushLockGateOp)
		if err != nil {
			return acquired, fmt.Errorf("fabricengine: take the push lock %s: %w", lockPath, err)
		}
		held, ok, err := acquire(lockPath)
		if err != nil || !ok {
			leaveGate()
			_, reportAcquired := fabriccore.FlaggedLoopNext(acquired, false, false)
			return reportAcquired, err
		}
		err = runHeld(holdPushLock(held, lockDir, time.Now()), lockDir, owed, step)
		leaveGate()
		if err != nil {
			return true, err
		}

		var again bool
		again, acquired = fabriccore.FlaggedLoopNext(acquired, true, ownedFlagSet(lockDir, owed))
		if !again {
			return acquired, nil
		}
	}
}

// runHeld runs step under the held push lock, taking the owed flags before each run, and calls release before returning.
func runHeld(release func() error, lockDir string, owed map[string]fabriclayout.PushSpawn, step func() (bool, error)) (err error) {
	defer func() {
		if releaseErr := release(); err == nil {
			err = releaseErr
		}
	}()
	for {
		for side := range owed {
			// A corrupt flag of an owed side is taken like a whole one, since the holder pushes that side from its own request.
			if _, _, err := takePending(lockDir, side); err != nil && !errors.Is(err, errPendingFlagCorrupt) {
				return err
			}
		}
		progressed, err := step()
		if err != nil {
			return err
		}
		if !progressed {
			return nil
		}
	}
}

// ownedFlagSet reports whether lockDir holds the pending flag of any owed side.
func ownedFlagSet(lockDir string, owed map[string]fabriclayout.PushSpawn) bool {
	for side := range owed {
		if _, err := os.Stat(pendingFlagPath(lockDir, side)); err == nil {
			return true
		}
	}
	return false
}
