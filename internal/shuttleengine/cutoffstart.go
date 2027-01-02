// cutoffstart.go tells a run whose start was cut off from one that is still starting or has started.
// A start marks its run record pending and holds a lock in the run directory until it has finished,
// so a pending record whose lock is free belongs to a start that ended without finishing.

package shuttleengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/reedengine"
)

// startLockFileName is the file in a run directory that the run's start holds locked while it goes on.
const startLockFileName = "start.lock"

// holdStart takes the start lock of runDir, which the caller releases once the start has ended.
func holdStart(runDir string) (*lock.FileLock, error) {
	held, err := lock.AcquireWriteLock(filepath.Join(runDir, startLockFileName))
	if err != nil {
		return nil, fmt.Errorf("shuttle: hold the start lock: %w", err)
	}
	// A start may wait out a usage limit before its session is ready.
	held.MarkLasting()
	return held, nil
}

// recordStartFinished clears the record's start-pending mark.
// A mark that cannot be cleared tears the run down, since the agent would later read as cut off and be ended at work.
// Such a start is not launched again, since its session may already have the prompt.
// Its error does not read as a provider that never became ready.
func (run *Run) recordStartFinished() (Result, error) {
	run.recordMu.Lock()
	err := run.updateState(func(rs *RunState) { rs.StartPending = false })
	run.recordMu.Unlock()
	if err != nil {
		result, abandoned := run.abandonStartup(OutcomeDied, fmt.Errorf("shuttle: record the finished start: %w", err))
		run.startupStrandRemoved = false
		// The teardown's error is flattened, so that no caller takes it for one worth starting again.
		return result, fmt.Errorf("shuttle: the run record kept its pending mark, so the run was torn down: %v", abandoned)
	}
	return Result{}, nil
}

// CutOffStart is one run whose start ended before it finished, with its session still open.
type CutOffStart struct {
	StrandGUID string
	// StrandName is the strand's full agent name, empty when the record has none.
	StrandName string
	// Role is the role the run was started in.
	Role string
}

// CutOffStarts returns the runs of roles whose start was cut off and whose strand still stands.
// Whoever started such a session never got it back, and the session may already have begun its task.
// A run already recorded as ended is listed while its strand still stands.
// A start still going on is none of them, and neither is a run another process has attached to since.
// A run that cannot be judged adds to the error and hides no other, so the runs returned beside an error are cut off too.
func (r *Runner) CutOffStarts(roles []string) ([]CutOffStart, error) {
	if r.toldErr != nil {
		return nil, r.toldErr
	}
	runDirs, err := RunDirs(runDirRoot(r.cfg, r.anchorPath))
	if err != nil {
		return nil, fmt.Errorf("shuttle: read run dir root: %w", err)
	}
	var cut []CutOffStart
	var failures []error
	for _, runDir := range runDirs {
		rs, isCut, err := readCutOffStart(runDir)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if isCut && slices.Contains(roles, rs.Role) {
			cut = append(cut, CutOffStart{StrandGUID: rs.StrandGUID, StrandName: rs.StrandName, Role: rs.Role})
		}
	}
	if len(cut) == 0 {
		return nil, errors.Join(failures...)
	}
	status, err := r.reed.Status()
	if errors.Is(err, reedengine.ErrNoSession) {
		return nil, errors.Join(failures...)
	}
	if err != nil {
		return nil, errors.Join(append(failures, fmt.Errorf("shuttle: probe reed for the cut-off starts: %w", err))...)
	}
	cut = slices.DeleteFunc(cut, func(start CutOffStart) bool {
		strand, tracked := strandStatusByGUID(status.Strands, start.StrandGUID)
		return !tracked || !strandRemovable(strand)
	})
	return cut, errors.Join(failures...)
}

// StartCutOff reports whether the start of the run in runDir was cut off.
// A run whose record does not read counts as not cut off.
func StartCutOff(runDir string) (bool, error) {
	_, cut, err := readCutOffStart(runDir)
	return cut, err
}

// readCutOffStart reads the run record at runDir and reports whether the run's start was cut off.
// A record that does not read counts as not cut off.
func readCutOffStart(runDir string) (RunState, bool, error) {
	pending := func() (RunState, bool) {
		rs, found, err := loadRunState(runDir)
		return rs, err == nil && found && rs.StartPending
	}
	if _, isPending := pending(); !isPending {
		return RunState{}, false, nil
	}
	held, free, err := lock.TryAcquireWriteLock(filepath.Join(runDir, startLockFileName))
	if err != nil {
		return RunState{}, false, fmt.Errorf("shuttle: probe the start lock in %s: %w", runDir, err)
	}
	if !free {
		return RunState{}, false, nil
	}
	defer held.Release()
	// The start may have finished between the first read and the probe, so only a read under the lock counts.
	rs, isPending := pending()
	return rs, isPending, nil
}
