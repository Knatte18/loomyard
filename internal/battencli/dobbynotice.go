// dobbynotice.go implements dobbyengine's run notice seams over a real hub.
// They read a run's child status, driver and agent activity, and pause coverage.
// They also provide the API-error revive and the path of the run's notice marker.
// The stall chase's readers here read a run's arbiter attempts and strands and its child's driver lock.
// They also read the halt facts of a batten run's own stop and its running verify.
// A further reader gives the wait its task worktree's records declare.

package battencli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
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
// They come from its status and stop record in prime, where its driver stamps a halt at one of its batten rows.
// A run with no status, a running one and one whose record names another stop read none.
// A stop record that does not read is an error.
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
// battenRun reads the batten run's own arbiter directory in prime;
// otherwise it reads the task pair's, none while the task worktree is absent.
func ArbiterAttempts(prime *lymcwd.Location, slug string, battenRun bool) ([]dobbyengine.ArbiterAttemptReading, error) {
	location, runID, found, err := stopLocation(prime, slug, battenRun)
	if err != nil || !found {
		return nil, err
	}
	attempts, err := loomengine.ListArbiterAttempts(shedrun.ArbiterDir(location, runID))
	if err != nil {
		return nil, err
	}
	readings := make([]dobbyengine.ArbiterAttemptReading, 0, len(attempts))
	for _, attempt := range attempts {
		_, settled, err := loomengine.ReadArbiterEnvelope(loomengine.ArbiterEnvelopePath(attempt.Dir))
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

// ArbiterStrandLive reports whether a strand of the arbiter role of the run slug is live, looked up by run and role.
// With battenRun set it reads the prime's reed session, where the batten run's own arbiter runs.
// It then counts any live arbiter of the prime, since the strand names there carry no run.
// Otherwise it reads the task worktree's session, and finds none while that worktree is absent.
func ArbiterStrandLive(prime *lymcwd.Location, slug string, battenRun bool) (bool, error) {
	location, _, found, err := stopLocation(prime, slug, battenRun)
	if err != nil || !found {
		return false, err
	}
	access, err := primeAccess(location, fabricengine.ConfigDirs(location))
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
	return childDriverLockHeld(slug, taskLocation), nil
}

// DeclaredWait reports whether the records of the task worktree of slug declare a wait of its child running at row.
// The plan-ahead record's park mark declares one at any row.
// At Raddle-Write in interactive mode, a passing proposal of the current session with no approval recorded declares one:
// the run waits on the operator's approval in the agent's pane.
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
	if row == loomshed.NameFinalize {
		wait, found, err := parentlock.ReadWait(parentlock.WaitRecordPath(loomengine.LoomScratchDir(taskLocation)), parentlock.ProcessAlive)
		return found && wait.Hold != "", err
	}
	if row != loomshed.NameRaddleWrite {
		return false, nil
	}
	raddleLock := loomengine.RaddleStateLockPath(taskLocation)
	if err := os.MkdirAll(filepath.Dir(raddleLock), 0o755); err != nil {
		return false, err
	}
	raddle, err := loomshed.ReadRaddleState(loomengine.RaddleStatePath(taskLocation), raddleLock)
	if err != nil {
		return false, err
	}
	if raddle.Mode != loomengine.RaddleModeInteractive || raddle.Session == 0 || raddle.ProposedSession != raddle.Session || raddle.Approval != nil {
		return false, nil
	}
	_, err = os.Stat(loomengine.RaddleApproval(taskLocation))
	if os.IsNotExist(err) {
		return true, nil
	}
	return false, err
}

// VerifyRunning reads the verify the task worktree of slug runs, from its verify marker, and whether its command runs.
// A marker that waits for a gate slot or is held by a pause reads as none running.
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
// A fold that clears the entry's facts reads none either.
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
