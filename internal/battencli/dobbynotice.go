// dobbynotice.go serves a dobby's run notices and stall chase over a real hub:
// child status and driver lock, driver and agent activity, pause coverage, arbiter attempts and strands,
// a batten run's own halt facts, running verifies and declared waits, the API-error revive and the notice marker path.

package battencli

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tendercli"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// DobbyRunNotices returns the seams of the run notices a dobby of prime's hub sends for the runs it drives.
// The seams read the pause record at pauseRecordPath, and quiet is the quiet window.
// geom is the dobby's own, and its worktree is where the walk to the orch its notices go to starts.
func DobbyRunNotices(prime *lymcwd.Location, geom dobbyengine.Geometry, pauseRecordPath string, quiet time.Duration) dobbyengine.RunNoticeDeps {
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
			return readNoticeChild(prime, slug, locate(slug), noticeReceiver(prime, geom.WorktreeName))
		},
		DriverAlive: func(_ context.Context, slug string) (bool, error) {
			return noticeDriverAlive(slug, locate(slug))
		},
		Agents: func(_ context.Context, slug string) ([]dobbyengine.AgentRun, bool, bool, error) {
			taskLocation, err := locate(slug)()
			if err != nil {
				return nil, false, false, err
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
// receiver returns the strand name of the orch a notice goes to, by which the child's pause reads.
func readNoticeChild(prime *lymcwd.Location, slug string, locateTask func() (*lymcwd.Location, error), receiver func() string) (dobbyengine.ChildReading, bool, error) {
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
	// The cap only words the lines about a dead driver, so it must not hide the run's conditions.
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
		Pause:           pauseOrigin(status, receiver),
	}
	if capped {
		child.RespawnCap = battenshed.RespawnCap
	}
	// The recipe only picks the row-overrun bound, so an unreadable record reads as none and takes the fallback bound.
	if child.Recipe, err = shedrun.ReadChildRecipe(prime, slug); err != nil {
		logger.Debug("battencli: the run's child recipe is unreadable; the child reads with no recipe", "slug", slug, "error", err)
	}
	if n := len(status.History); n > 0 {
		if at, err := time.Parse(time.RFC3339, status.History[n-1].At); err == nil {
			child.NewestHistory = at
		}
	}
	child.Halt, child.HaltUnread = recordedHalt(slug, shedrun.StopRecordFile(taskLocation, shedrun.SelfRunID), shedrun.StopRecordLock(taskLocation, shedrun.SelfRunID), status)
	return child, true, nil
}

// BattenRunHalt reads the halt facts the hand-back of the batten run slug's own current stop recorded.
// They come from its status and stop record in prime.
// A run with no status, a running one and one whose record names another stop read none.
func BattenRunHalt(prime *lymcwd.Location, slug string) (dobbyengine.HaltReading, error) {
	statusLockPath := shedrun.StatusLock(prime, slug)
	if err := os.MkdirAll(filepath.Dir(statusLockPath), 0o755); err != nil {
		return dobbyengine.HaltReading{}, err
	}
	status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(prime, slug), statusLockPath)
	if err != nil || !found {
		return dobbyengine.HaltReading{}, err
	}
	halt, unread := recordedHalt(slug, shedrun.StopRecordFile(prime, slug), shedrun.StopRecordLock(prime, slug), status)
	if unread {
		return dobbyengine.HaltReading{}, fmt.Errorf("the stop record of the batten run %s does not read", slug)
	}
	return halt, nil
}

// ArbiterAttempts reads the arbiter attempts of the run slug, lowest number first.
// Each comes with whether its envelope is written.
// With battenRun set it reads the batten run's own arbiter directory in prime;
// otherwise it reads the task pair's, none while the task worktree is absent.
func ArbiterAttempts(prime *lymcwd.Location, slug string, battenRun bool) ([]dobbyengine.ArbiterAttemptReading, error) {
	location, runID, found, err := stopLocation(prime, slug, battenRun)
	if err != nil || !found {
		return nil, err
	}
	attempts, err := sheddriver.ListAttempts(shedrun.ArbiterDir(location, runID))
	if err != nil {
		return nil, err
	}
	readings := make([]dobbyengine.ArbiterAttemptReading, 0, len(attempts))
	for _, attempt := range attempts {
		_, settled, err := sheddriver.ReadAttemptEnvelope[loomengine.ArbiterEnvelope](attempt.Dir)
		if err != nil {
			return nil, err
		}
		readings = append(readings, dobbyengine.ArbiterAttemptReading{
			Number: attempt.Number, Row: attempt.StopKey.CurrentProducer, HistoryLen: attempt.StopKey.HistoryLength, State: attempt.StopKey.State,
			Settled: settled, StrandGUID: attempt.StrandGUID, Deadline: attempt.Deadline,
		})
	}
	return readings, nil
}

// ArbiterStrandLive reports whether a strand of the arbiter role of the run slug is live.
// With battenRun set it reads the prime's session, where the batten run's own arbiter runs.
// It then counts any live arbiter of the prime, since the strand names there carry no run.
// Otherwise it reads the task worktree's session, and finds none while that worktree is absent.
func ArbiterStrandLive(prime *lymcwd.Location, slug string, battenRun bool) (bool, error) {
	location, _, found, err := stopLocation(prime, slug, battenRun)
	if err != nil || !found {
		return false, err
	}
	access, err := hubgeom.NewReedAccess(location, hubgeom.EngineWorktree(location))
	if err != nil {
		return false, err
	}
	strandSlug := slug
	if battenRun {
		strandSlug = ""
	}
	live, err := shuttleengine.LiveStrandsOf(access.Reed, strandSlug, loomengine.ArbiterRole)
	return len(live) > 0, err
}

// ChildDriverLocked reports whether the driver, run or loom bootstrap lock of the child of slug is held.
// An absent task worktree holds none.
func ChildDriverLocked(prime *lymcwd.Location, slug string) (bool, error) {
	taskLocation, _, found, err := stopLocation(prime, slug, false)
	if err != nil || !found {
		return false, err
	}
	return childDriverLockHeld(slug, taskLocation, 0), nil
}

// DeclaredWait reports whether the records of the task worktree of slug declare a wait of its child running at row.
// The plan-ahead record's park mark declares one at any row.
// At Finalize, a live wait record that names what holds the landing declares one.
// An absent task worktree declares none.
func DeclaredWait(prime *lymcwd.Location, slug, row string) (bool, error) {
	taskLocation, _, found, err := stopLocation(prime, slug, false)
	if err != nil || !found {
		return false, err
	}
	planAheadLock := loomengine.PlanAheadRecordLockPath(taskLocation)
	if err := os.MkdirAll(filepath.Dir(planAheadLock), 0o755); err != nil {
		return false, err
	}
	planAhead, found, err := loomshed.ReadPlanAhead(loomengine.PlanAheadRecordPath(taskLocation), planAheadLock)
	if err != nil {
		return false, err
	}
	if found && planAhead.Parked != "" {
		return true, nil
	}
	if row != loomshed.NameFinalize {
		return false, nil
	}
	wait, found, err := parentlock.ReadWait(parentlock.WaitRecordPath(loomengine.LoomScratchDir(taskLocation)), parentlock.ProcessAlive)
	return found && wait.Hold != "", err
}

// VerifyRunning reads the verify the task worktree of slug runs, from its verify marker, and whether its command runs.
// A marker that waits for a gate slot or for the farm, or is held by a pause, reads as none running.
// So do a marker whose process is gone, no marker and an absent task worktree.
func VerifyRunning(prime *lymcwd.Location, slug string) (dobbyengine.VerifyReading, bool, error) {
	taskLocation, _, found, err := stopLocation(prime, slug, false)
	if err != nil || !found {
		return dobbyengine.VerifyReading{}, false, err
	}
	marker, live, err := verifytree.ReadMarker(verifytree.NewPaths(taskLocation.WorktreePath(), verifytree.Dir(taskLocation.AnchorPath())).Marker)
	if err != nil || !live || marker.State != verifytree.MarkerStateRunning {
		return dobbyengine.VerifyReading{}, false, err
	}
	return dobbyengine.VerifyReading{Started: marker.Started, PID: marker.PID}, true, nil
}

// stopLocation returns the location and run id whose records hold the run slug's stop:
// prime and slug for the batten run's own when battenRun is set, else the task worktree and its own run.
// found is false while the task worktree is absent.
func stopLocation(prime *lymcwd.Location, slug string, battenRun bool) (location *lymcwd.Location, runID string, found bool, err error) {
	if battenRun {
		return prime, slug, true, nil
	}
	present, err := taskWorktreePresent(prime, slug)
	if err != nil || !present {
		return nil, "", false, err
	}
	taskLocation, err := taskWorktreeLocation(prime, slug)
	if err != nil {
		return nil, "", false, err
	}
	return taskLocation, shedrun.SelfRunID, true, nil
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

// recordedHalt reads the halt facts the hand-back of a run's current stop recorded.
// status is the run's status, and the driver's stop record at recordPath, guarded by lockPath, names the stop.
// The facts are read from the halt entry the record names, or from the record when it names none.
// A running run and a record whose open stop is not the status's current stop read none,
// so the next transition's entry and the run's next stop supersede the facts.
// An entry whose facts are cleared reads none either.
// unread is true when the stop record does not read.
func recordedHalt(slug, recordPath, lockPath string, status shedengine.Status) (halt dobbyengine.HaltReading, unread bool) {
	if status.State == shedengine.StateRunning {
		return dobbyengine.HaltReading{}, false
	}
	record, found, err := state.ReadJSON[shedrun.StopRecord](recordPath, lockPath)
	if err != nil {
		logger.Debug("battencli: the run's stop record is unreadable; the run reads no halt facts", "slug", slug, "error", err)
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

// runLockHeld reports whether the run lock at lockPath is held, without keeping it.
// The lock's directory is created first, since a child that never started has none.
// Another caller's passing probe of the lock reads as not held.
// A held lock is waited on for grace, and zero means lock.ProbeGrace.
func runLockHeld(lockPath string, grace time.Duration) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return false, err
	}
	probe, free, err := lock.AcquireWriteLockWithin(lockPath, cmp.Or(grace, lock.ProbeGrace))
	if err != nil {
		return false, err
	}
	if free {
		_ = probe.Release()
	}
	return !free, nil
}

// noticeDriverAlive reports whether the child of slug has a live driver: a held driver, run or bootstrap lock.
// A lock that cannot be read reads as held, since a lock read must not make a working driver look dead.
func noticeDriverAlive(slug string, locateTask func() (*lymcwd.Location, error)) (bool, error) {
	taskLocation, err := locateTask()
	if err != nil {
		return false, err
	}
	return childDriverLockHeld(slug, taskLocation, 0), nil
}

// childDriverLockHeld reports whether the driver, run or loom bootstrap lock of the child in taskLocation is held.
// A held lock is waited on for grace, and zero means lock.ProbeGrace.
// The bootstrap lock counts, since it is held from before the driver is spawned until the driver holds its own lock.
// A lock that cannot be read reads as held, since a lock read must not make a working driver look dead.
func childDriverLockHeld(slug string, taskLocation *lymcwd.Location, grace time.Duration) bool {
	for _, lockPath := range []string{shedrun.DriverLock(taskLocation, shedrun.SelfRunID), shedrun.RunLock(taskLocation, shedrun.SelfRunID), loomengine.LoomBootstrapLock(taskLocation)} {
		held, err := runLockHeld(lockPath, grace)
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
