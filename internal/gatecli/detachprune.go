// detachprune.go removes the run directories of detached gate calls that are past their keep time.
// It covers every key directory beside the one a call uses, so the output of a call made only once goes too.

package gatecli

import (
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
)

// detachRunMaxAge is how long a finished run directory is kept before it is pruned.
const detachRunMaxAge = 14 * 24 * time.Hour

// pruneOldRuns removes the run directories that are past their keep time and whose runner is not live.
// It covers the front's key directory and every other key directory beside it.
// The caller must hold the lock of the front's key directory.
// Another key directory whose lock is held is left as it is.
// It never removes keep, and a failure is only logged.
func (f *front) pruneOldRuns(keep detachRun) {
	removeOldRuns(f.keyDir, keep)

	root := filepath.Dir(f.keyDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		logger.Warn("gate test: could not list the key directories for old runs", "dir", root, "cause", err)
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != filepath.Base(f.keyDir) {
			pruneOtherKey(filepath.Join(root, entry.Name()))
		}
	}
}

// pruneOtherKey removes the old runs of a key directory whose lock the caller does not hold.
// It leaves a key directory whose lock is held as it is.
func pruneOtherKey(keyDir string) {
	// A call of that key that finds its lock taken waits a poll period, so the lock is taken only when there is work.
	if len(oldRuns(keyDir)) == 0 {
		return
	}
	held, acquired, err := lock.TryAcquireWriteLock(filepath.Join(keyDir, keyLockFile))
	if err != nil {
		logger.Warn("gate test: could not take another key directory's lock to remove its old runs", "dir", keyDir, "cause", err)
		return
	}
	if !acquired {
		return
	}
	defer func() {
		if err := held.Release(); err != nil {
			logger.Warn("gate test: could not release another key directory's lock", "dir", keyDir, "cause", err)
		}
	}()
	removeOldRuns(keyDir, detachRun{})
}

// removeOldRuns removes the old runs of keyDir except keep.
// The caller must hold the lock of keyDir.
func removeOldRuns(keyDir string, keep detachRun) {
	for _, old := range oldRuns(keyDir) {
		if old == keep {
			continue
		}
		if err := os.RemoveAll(old.dir); err != nil {
			logger.Warn("gate test: could not remove an old run directory", "dir", old.dir, "cause", err)
		}
	}
}

// oldRuns returns the runs of keyDir that are past their keep time and whose runner is not live.
func oldRuns(keyDir string) []detachRun {
	entries, err := os.ReadDir(keyDir)
	if err != nil {
		logger.Warn("gate test: could not list a key directory for old runs", "dir", keyDir, "cause", err)
		return nil
	}
	var old []detachRun
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || time.Since(info.ModTime()) < detachRunMaxAge {
			continue
		}
		run := detachRun{dir: filepath.Join(keyDir, entry.Name())}
		process, claimed := readRunFile[processRecord](run.path(processFile))
		if !runnerLive(process, claimed) {
			old = append(old, run)
		}
	}
	return old
}
