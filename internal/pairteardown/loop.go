// loop.go ends a pair's detached step loop ahead of the session end.
// It kills the loop and its in-flight step tree.
// It holds the loop lock through the session end and waits for the run lock.

package pairteardown

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedverbs"
)

// runLockWait bounds the wait for the loop lock to be taken and for the run lock to be released.
const runLockWait = 2 * time.Minute

// errRunLockHeld is the sentinel returned once the wait for the run lock spends its bound with the lock still held.
var errRunLockHeld = errors.New("the run lock is still held")

// killLoop kills the loop the pid file at pidPath records and the step tree it recorded.
// It reports whether it killed anything.
// An absent pid file, and the teardown's own mark, kill nothing.
// On Linux the loop is killed by pid only while the loop lock at lockPath is held,
// and the pid still has the recorded start time;
// on Windows the loop's named job jobName is terminated, which ends the loop, its child and their descendants at once.
// The pid file is left in place.
func killLoop(pidPath, lockPath, jobName string) (bool, error) {
	rec, found, err := shedverbs.ReadLoopPIDRecord(pidPath)
	if err != nil || !found || rec.LoopID == shedverbs.TeardownLoopID {
		return false, err
	}
	loopKilled, loopErr := killLoopProcessPlatform(rec, lockPath, jobName)
	logger.Info("pairteardown: killed the loop", "loop_id", rec.LoopID, "pid", rec.Loop.PID, "job", jobName, "killed", loopKilled, "error", errorText(loopErr))
	treeKilled, treeErr := proc.KillTree(rec.Child)
	logger.Info("pairteardown: killed the loop's step tree", "loop_id", rec.LoopID, "group", rec.Child.PGID, "pid", rec.Child.PID, "killed", treeKilled, "error", errorText(treeErr))
	return loopKilled || treeKilled, errors.Join(loopErr, treeErr)
}

// seizeLoopLock takes the loop lock at lockPath, killing the loop through kill before each attempt.
// It returns the function that releases the lock.
// It retries at most attempts times, and sleep waits between attempts.
func seizeLoopLock(ctx context.Context, kill func() (bool, error), lockPath string, attempts int, sleep func(context.Context, time.Duration) error) (func() error, error) {
	for i := 0; ; i++ {
		// A loop spawned between a kill and the take holds the lock, so every attempt kills again.
		if _, err := kill(); err != nil {
			return nil, err
		}
		held, ok, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil {
			return nil, err
		}
		if ok {
			return held.Release, nil
		}
		if i >= attempts {
			return nil, fmt.Errorf("the loop lock %s is still held after the loop was killed (%s); retry the removal once its holder ends", lockPath, lock.HolderNote(lockPath))
		}
		if err := sleep(ctx, quietPollInterval); err != nil {
			return nil, err
		}
	}
}

// holdLoopLock kills the loop through kill and takes the loop lock at lockPath.
// It replaces the pid file at pidPath with the teardown's mark, a record naming no loop process and no child.
// The returned release function drops the lock.
// With sessionEnded true it leaves the mark, which bars every later loop up to the removal;
// with false it first puts back the pid file it replaced, or removes the mark when there was none.
func holdLoopLock(ctx context.Context, kill func() (bool, error), pidPath, lockPath string, attempts int, sleep func(context.Context, time.Duration) error) (func(sessionEnded bool) error, error) {
	releaseLock, err := seizeLoopLock(ctx, kill, lockPath, attempts, sleep)
	if err != nil {
		return nil, err
	}
	prior, hadPrior, err := shedverbs.ReadLoopPIDRecord(pidPath)
	if err == nil {
		err = shedverbs.WriteLoopPIDRecord(pidPath, shedverbs.LoopPIDRecord{LoopID: shedverbs.TeardownLoopID})
	}
	if err != nil {
		return nil, errors.Join(err, releaseLock())
	}
	return func(sessionEnded bool) error {
		var restoreErr error
		switch {
		case sessionEnded:
		case hadPrior:
			restoreErr = shedverbs.WriteLoopPIDRecord(pidPath, prior)
		default:
			if err := os.Remove(pidPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				restoreErr = err
			}
		}
		return errors.Join(restoreErr, releaseLock())
	}, nil
}

// awaitRunLockFree waits until the run lock at lockPath is released.
// It retries at most attempts times, and sleep waits between attempts.
// It returns errRunLockHeld once the bound is spent.
func awaitRunLockFree(ctx context.Context, lockPath string, attempts int, sleep func(context.Context, time.Duration) error) error {
	for i := 0; ; i++ {
		free, err := runLockFree(lockPath)
		if err != nil {
			return err
		}
		if free {
			return nil
		}
		if i >= attempts {
			return errRunLockHeld
		}
		if err := sleep(ctx, quietPollInterval); err != nil {
			return err
		}
	}
}

// awaitRunLockNamingHolder waits for the run lock at lockPath to be released.
// It retries at most attempts times, and sleep waits between attempts.
// Its error names the pair slug and the holder, and says to retry the removal once the holder ends.
// The holder is the pid of the newest unfinished step record in stepsDir,
// or an unknown process when there is none, as for a Go driver.
func awaitRunLockNamingHolder(ctx context.Context, lockPath, stepsDir, slug string, attempts int, sleep func(context.Context, time.Duration) error) error {
	err := awaitRunLockFree(ctx, lockPath, attempts, sleep)
	if !errors.Is(err, errRunLockHeld) {
		return err
	}
	// The loop's pid file never names the holder, since the loop and its child are dead by now.
	holder := "an unknown process"
	if pid, ok := shedverbs.RunningStepPID(stepsDir); ok {
		holder = fmt.Sprintf("pid %d", pid)
	}
	return fmt.Errorf("%w by %s in pair %q (%s); retry the removal once the holder ends", err, holder, slug, lock.HolderNote(lockPath))
}

// errorText returns err's text, or the empty string for nil.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
