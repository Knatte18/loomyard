// dobbynotice.go implements dobbyengine's run notice seams over a real hub.
// They read a run's child status, driver and agent activity, and pause coverage.
// They also provide the API-error revive and the path of the run's notice marker.

package battencli

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tendercli"
)

// DobbyRunNotices returns the seams of the run notices a dobby of prime's hub sends for the runs it drives.
// The seams read the pause record at pauseRecordPath, and quiet is the quiet window.
// Each run's task worktree is resolved once and kept.
func DobbyRunNotices(prime *lymcwd.Location, pauseRecordPath string, quiet time.Duration) dobbyengine.RunNoticeDeps {
	locators := map[string]func() (*lymcwd.Location, error){}
	locate := func(slug string) func() (*lymcwd.Location, error) {
		if locator, ok := locators[slug]; ok {
			return locator
		}
		locator := taskWorktreeLocator(prime, slug)
		locators[slug] = locator
		return locator
	}
	return dobbyengine.RunNoticeDeps{
		ReadChild: func(slug string) (dobbyengine.ChildReading, bool, error) {
			return readNoticeChild(prime, slug, locate(slug))
		},
		DriverAlive: func(_ context.Context, slug string) (bool, error) {
			return noticeDriverAlive(prime, slug, locate(slug))
		},
		Agents: func(_ context.Context, slug string) ([]dobbyengine.AgentRun, bool, error) {
			taskLocation, err := locate(slug)()
			if err != nil {
				return nil, false, err
			}
			return readAgentActivity(taskLocation)
		},
		NewestAgentEnd: func(_ context.Context, slug string) (time.Time, error) {
			taskLocation, err := locate(slug)()
			if err != nil {
				return time.Time{}, err
			}
			return readNewestAgentEnd(taskLocation)
		},
		Pause: func(slug string) (pauserecord.Coverage, error) {
			return pauserecord.ReadCoverage(pauseRecordPath, slug, time.Now())
		},
		ReviveAPIError: func(_ context.Context, slug string) error {
			return tendercli.ReviveStalled(prime, slug)
		},
		MarkerPath: func(slug string) string { return shedrun.NoticeEpisodeFile(prime, slug) },
		Quiet:      quiet,
	}
}

// readNoticeChild reads the child of slug for the run notices: its status and the status file's modification time.
// It also reports the task worktree's directory, whether batten's Run-Shed row has reached its respawn cap,
// and the halt facts of the child's current halt.
// An absent task worktree or child status reads as not found.
// A present worktree with no child status still reports its directory.
func readNoticeChild(prime *lymcwd.Location, slug string, locateTask func() (*lymcwd.Location, error)) (dobbyengine.ChildReading, bool, error) {
	present, err := taskWorktreePresent(prime, slug)
	if err != nil || !present {
		return dobbyengine.ChildReading{}, false, err
	}
	taskLocation, err := locateTask()
	if err != nil {
		return dobbyengine.ChildReading{}, false, err
	}
	noStatus := dobbyengine.ChildReading{PairDir: taskLocation.WorktreePath()}
	statusPath := shedrun.StatusFile(taskLocation, shedrun.SelfRunID)
	info, err := os.Stat(statusPath)
	if os.IsNotExist(err) {
		return noStatus, false, nil
	}
	if err != nil {
		return dobbyengine.ChildReading{}, false, err
	}
	statusLockPath := shedrun.StatusLock(taskLocation, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(statusLockPath), 0o755); err != nil {
		return dobbyengine.ChildReading{}, false, err
	}
	status, found, err := state.ReadJSON[shedengine.Status](statusPath, statusLockPath)
	if err != nil {
		return dobbyengine.ChildReading{}, false, err
	}
	if !found {
		return noStatus, false, nil
	}
	// An unreadable respawn memory or progress record reads as not capped.
	// The cap only words a driver-dead notice, so it must not hide the run's conditions.
	capped, err := noticeRespawnCapped(prime, slug, taskLocation, info.ModTime())
	if err != nil {
		logger.Debug("battencli: the run's respawn state is unreadable; the child reads as not capped", "slug", slug, "error", err)
		capped = false
	}
	child := dobbyengine.ChildReading{
		State:           string(status.State),
		CurrentProducer: status.CurrentProducer,
		Error:           status.Error,
		HistoryLen:      len(status.History),
		LastRepeats:     lastRepeats(status.History),
		Modified:        info.ModTime(),
		PairDir:         taskLocation.WorktreePath(),
	}
	if capped {
		child.RespawnCap = battenshed.RespawnCap
	}
	if n := len(status.History); n > 0 {
		if at, err := time.Parse(time.RFC3339, status.History[n-1].At); err == nil {
			child.NewestHistory = at
		}
	}
	child.Halt, child.HaltUnread = childHalt(slug, taskLocation, status)
	return child, true, nil
}

// noticeRespawnCapped reports whether the child of slug is at the respawn limit.
// statusModified is the modification time of its status file.
// A later write to its progress record is progress, as a status write is.
func noticeRespawnCapped(prime *lymcwd.Location, slug string, taskLocation *lymcwd.Location, statusModified time.Time) (bool, error) {
	progressModified, err := planAheadModTime(taskLocation)
	if err != nil {
		return false, err
	}
	if statusModified.After(progressModified) {
		progressModified = statusModified
	}
	return battenshed.RespawnCapReached(shedrun.ScratchDir(prime, slug), battenrecipe.NameRunShed, progressModified)
}

// planAheadModTime returns the modification time of the plan-ahead record in the task worktree at taskLocation.
// An absent record reads as the zero time.
func planAheadModTime(taskLocation *lymcwd.Location) (time.Time, error) {
	info, err := os.Stat(loomengine.PlanAheadRecordPath(taskLocation))
	if os.IsNotExist(err) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}

// childHalt reads the halt facts the hand-back of the child's current stop recorded.
// The driver's stop record names the stop.
// The facts are read from the halt entry the record names, or from the record when it names none.
// A running child and a record whose open stop is not the status's current stop read none,
// so the next transition's entry and the run's next stop supersede the facts.
// A fold that clears the entry's facts reads none either.
// unread is true when the stop record does not read.
func childHalt(slug string, taskLocation *lymcwd.Location, status shedengine.Status) (halt dobbyengine.HaltReading, unread bool) {
	if status.State == shedengine.StateRunning {
		return dobbyengine.HaltReading{}, false
	}
	record, found, err := state.ReadJSON[shedrun.StopRecord](shedrun.StopRecordFile(taskLocation, shedrun.SelfRunID), shedrun.StopRecordLock(taskLocation, shedrun.SelfRunID))
	if err != nil {
		logger.Debug("battencli: the child's stop record is unreadable; the child reads no halt facts", "slug", slug, "error", err)
		return dobbyengine.HaltReading{}, true
	}
	if !found || !record.Open || record.Stop.StopKey != sheddriver.StopKeyOf(status) {
		return dobbyengine.HaltReading{}, false
	}
	facts := record.Stop.Facts
	if index := record.Stop.HistoryIndex; index != nil {
		if *index < 0 || *index >= len(status.History) {
			return dobbyengine.HaltReading{}, false
		}
		facts = status.History[*index].HaltFacts
	}
	return dobbyengine.HaltReading{Class: facts.Class, Settle: facts.Settle, HaltsAtRow: facts.HaltsAtRow, Key: facts.Halt}, false
}

// noticeDriverAlive reports whether the child of slug has a live driver:
// a live driver strand, or a held driver, run or bootstrap lock.
// A lock that cannot be read reads as held, since a lock read must not make a working driver look dead.
func noticeDriverAlive(prime *lymcwd.Location, slug string, locateTask func() (*lymcwd.Location, error)) (bool, error) {
	alive, err := childDriverAlive(prime, slug, locateTask)
	if err != nil || alive {
		return alive, err
	}
	taskLocation, err := locateTask()
	if err != nil {
		return false, err
	}
	return childDriverLockHeld(slug, taskLocation), nil
}

// childDriverLockHeld reports whether the driver, run or loom bootstrap lock of the child in taskLocation is held.
// The bootstrap lock counts.
// A loom bootstrap holds it from before it spawns the driver until the driver holds its own lock.
// A lock that cannot be read reads as held, since a lock read must not make a working driver look dead.
func childDriverLockHeld(slug string, taskLocation *lymcwd.Location) bool {
	for _, lockPath := range []string{shedrun.DriverLock(taskLocation, shedrun.SelfRunID), shedrun.RunLock(taskLocation, shedrun.SelfRunID), loomengine.LoomBootstrapLock(taskLocation)} {
		held, err := runLockHeld(lockPath)
		if err != nil {
			logger.Debug("battencli: a child lock is unreadable; the driver reads as alive", "slug", slug, "lock", lockPath, "error", err)
			return true
		}
		if held {
			return true
		}
	}
	return false
}
