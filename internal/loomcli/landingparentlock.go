// landingparentlock.go builds the landing's parent lock seams:
// the lock store, the owner of a lock, the wait that ends on a pause, and the verify hold's reader of who holds a lock.

package loomcli

import (
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
)

// pauseCovered returns the parent lock store's Covered seam: whether the hub's pause record covers a slug at call time.
// A geometry or record that cannot be read covers nothing, so a corrupt file never freezes the lock queue.
func pauseCovered(l *lymcwd.Location) func(slug string) bool {
	return func(slug string) bool {
		geometry, err := hubgeom.PauseGeometry(l)
		if err != nil {
			logger.Warn("loomcli: pause geometry unreadable, treating the run as uncovered", "slug", slug, "cause", err)
			return false
		}
		coverage, err := pauserecord.ReadCoverage(geometry.RecordPath, slug, time.Now())
		if err != nil {
			logger.Warn("loomcli: pause record unreadable, treating the run as uncovered", "slug", slug, "cause", err)
			return false
		}
		return coverage.Covered
	}
}

// parentLockDeps builds the parent lock seams for the run runID of the worktree l.
// The store sits in the hub-level ephemeral tree, reached by path and never junctioned into a pair;
// The wait record lives in the run's scratch directory.
// The wait ends when the run status file's pause_after, read under its status lock, names the run's current producer:
// the lock-taking row waiting in the queue.
// The store reads the pause record to tell which slug a pause covers;
// an unreadable record covers nothing and logs one Warn.
func parentLockDeps(l *lymcwd.Location, runID, statusPath, statusLockPath string) landingshed.ParentLockDeps {
	return landingshed.ParentLockDeps{
		Store: &parentlock.Store{
			Dir:     parentlock.Dir(fabriclayout.BoltDir(l.HubPath)),
			Covered: pauseCovered(l),
		},
		Owner:    loopLockOwner(l, runID),
		WaitPath: parentlock.WaitRecordPath(loomengine.LoomScratchDir(l)),
		PauseRequested: func() (bool, error) {
			status, found, err := state.ReadJSON[shedengine.Status](statusPath, statusLockPath)
			if err != nil {
				return false, err
			}
			return loomcore.PauseRequested(found, status.PauseAfter, status.CurrentProducer), nil
		},
	}
}

// holdsParentLock returns the function that reports whether a live parent lock of store is owned by slug.
// A verify hold reads it on every poll.
// A nil store reads not held, and an error of the store reads not held, logged once per distinct error.
func holdsParentLock(store *parentlock.Store, slug string) func() bool {
	var (
		mutex     sync.Mutex
		lastError string
	)
	return func() bool {
		if store == nil {
			return false
		}
		held, err := store.HeldBy(slug)
		mutex.Lock()
		defer mutex.Unlock()
		failure := ""
		if err != nil {
			failure = err.Error()
		}
		report, next := loomcore.NextErrorReport(lastError, failure, err != nil)
		lastError = next
		if report {
			logger.Warn("loomcli: the parent locks cannot be listed, so the verify hold reads none held", "cause", err)
		}
		return err == nil && held
	}
}

// loopLockOwner returns the seam that names the parent lock's owner for the run runID of the worktree l.
// When the run's pid record names a live loop, the process is the one that record names.
// That is the waiter's own process for a loop run in its waiter.
// The lock so follows the loop across its step children.
// With no live loop recorded it is the calling step process.
// A step run outside a loop therefore holds the lock only while it lives.
// The teardown's mark in the pid file names no loop.
func loopLockOwner(l *lymcwd.Location, runID string) func() (parentlock.Owner, error) {
	return func() (parentlock.Owner, error) {
		process := proc.SelfRecord()
		rec, found, err := shedverbs.ReadLoopPIDRecord(shedrun.LoopPIDFile(l, runID))
		if err != nil {
			logger.Warn("loomcli: loop pid record unreadable, taking the parent lock as the calling process", "cause", err)
		}
		loopAlive := func() bool { return parentlock.ProcessAlive(rec.Loop.PID, rec.Loop.StartTime) }
		if loomcore.HoldsLockAsLoop(err != nil, found, rec.LoopID == shedverbs.TeardownLoopID, loopAlive) {
			process = rec.Loop
		}
		owner := runLockIdentity(l, runID)
		owner.PID = process.PID
		owner.StartTime = process.StartTime
		return owner, nil
	}
}
