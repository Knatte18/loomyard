// record.go defines the directory and the record of one run of an action's script.
// It holds the claim of a run and the read that tells a live runner from a dead one.

package actionengine

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/state"
)

// The files of a run's directory.
const (
	recordFileName = "run.json"
	scriptLogName  = "script.log"
	runnerLogName  = "runner.log"
)

// Result is how a run ended; the empty one stands for a run with no recorded outcome.
type Result string

// The results a run's record can hold.
const (
	// ResultDone is a script that succeeded.
	ResultDone Result = "done"
	// ResultFailed is a run that failed at a step its reason names.
	ResultFailed Result = "failed"
	// ResultNotStarted is a run that gave way, or whose runner died, before its script started.
	ResultNotStarted Result = "not_started"
)

// RunRecord is what is on record of one run of an action's script.
type RunRecord struct {
	// Runner is the process that claimed the run, zero while none has.
	Runner proc.TreeRecord `json:"runner,omitzero"`
	// Script is the process tree of the script, zero until it started.
	Script proc.TreeRecord `json:"script,omitzero"`
	// Commit is the prime's HEAD the script ran at.
	// It is on disk before the script starts, so an empty one proves that the script never started.
	Commit string `json:"commit,omitempty"`
	Result Result `json:"result,omitempty"`
	// RunnerDied tells a run whose runner died before its script started from one that gave way.
	RunnerDied bool `json:"runner_died,omitempty"`
	// Reason says why the run did not succeed.
	Reason string `json:"reason,omitempty"`
	// Ended is when the result was recorded.
	Ended time.Time `json:"ended,omitzero"`
	// HoldsLandLock is true once the run took the land lock, which it keeps until its result is recorded.
	HoldsLandLock bool `json:"holds_land_lock,omitempty"`
	// StoppedBy is the stop mark: the caller that stopped the run, empty while none has.
	StoppedBy string `json:"stopped_by,omitempty"`
}

// stoppedFailure is the failure of a run that caller stopped.
func stoppedFailure(caller string) string {
	return "stopped by " + caller
}

// Run is the directory of one run.
type Run struct {
	Dir string
}

// RunOf returns the run runID of the action slug under runsDir, the directory of all the hub's runs.
func RunOf(runsDir, slug, runID string) Run {
	return Run{Dir: filepath.Join(runsDir, slug, runID)}
}

// path returns the path of the run's file name.
func (r Run) path(name string) string {
	return filepath.Join(r.Dir, name)
}

// RunnerLog returns the path of the file that holds the runner's own output.
func (r Run) RunnerLog() string {
	return r.path(runnerLogName)
}

// read returns the run's record, the zero record when there is none.
func (r Run) read() (RunRecord, error) {
	path := r.path(recordFileName)
	record, _, err := state.ReadJSON[RunRecord](path, path+".lock")
	return record, err
}

// update changes the run's record under its lock, creating both.
func (r Run) update(change func(*RunRecord) error) error {
	path := r.path(recordFileName)
	return state.UpdateJSON(path, path+".lock", func(record RunRecord, _ bool) (RunRecord, error) {
		err := change(&record)
		return record, err
	})
}

// recordCommit records commit as the one the script runs at, and flushes the record to disk before it returns.
func (r Run) recordCommit(commit string) error {
	if err := r.update(func(record *RunRecord) error { record.Commit = commit; return nil }); err != nil {
		return err
	}
	return r.flushRecord()
}

// flushRecord flushes to disk the run's record as it stands, and its entry in the run's directory.
// The record must exist.
func (r Run) flushRecord() error {
	// Windows cannot replace a file that is open, so no writer may run while this one holds it.
	held, err := lock.AcquireWriteLock(r.path(recordFileName) + ".lock")
	if err != nil {
		return err
	}
	defer held.Release()
	// Windows flushes a file only through a handle that may write.
	file, err := os.OpenFile(r.path(recordFileName), os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := file.Sync(); err != nil {
		return err
	}
	// Windows cannot flush a directory opened for reading.
	if runtime.GOOS == "windows" {
		return nil
	}
	// A write renames a new file into place, and only a flush of the directory keeps that entry.
	directory, err := os.Open(r.Dir)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

// recordDeathBeforeScript records at now that the run ended with its script never started, and returns the record.
// A run that has been stopped keeps its stop mark as its only end.
// The run's runner must be dead, with no commit and no result on record.
func (r Run) recordDeathBeforeScript(now time.Time) (RunRecord, error) {
	var written RunRecord
	err := r.update(func(record *RunRecord) error {
		if record.StoppedBy == "" {
			record.Result, record.RunnerDied = ResultNotStarted, true
			record.Reason, record.Ended = "the runner ended before the script started", now.UTC()
		}
		written = *record
		return nil
	})
	return written, err
}

// claim records the calling process as the run's one runner.
func (r Run) claim() error {
	self := proc.SelfRecord()
	self.StartTime, _ = proc.StartReading(self.PID)
	return r.update(func(record *RunRecord) error {
		if record.Runner.PID != 0 {
			return fmt.Errorf("the run is already claimed by the process %d; way forward: leave the run to that process, and release the action again once it has settled", record.Runner.PID)
		}
		record.Runner = self
		return nil
	})
}

// observation is one look at a run: its record and whether its runner counted as live when the record was read.
type observation struct {
	RunRecord
	runnerLives bool
}

// diedBeforeScript reports whether a runner claimed the run and is gone, with no outcome and its script never started.
func (o observation) diedBeforeScript() bool {
	return o.Runner.PID != 0 && !o.runnerLives && o.Result == "" && o.Commit == "" && o.Script.PID == 0
}

// observe looks at the run.
func (r Run) observe() (observation, error) {
	record, err := r.read()
	if err != nil {
		return observation{}, err
	}
	// The liveness comes before the read of the outcome:
	// the other way round, a runner that records its outcome and exits in between would read as dead with none.
	// A runner that only the second read names claimed the run just now, so it counts as live until the next look.
	first := record.Runner
	lives := proc.RecordedProcessRuns(first.PID, first.StartTime)
	record, err = r.read()
	return observation{RunRecord: record, runnerLives: lives || record.Runner.PID != first.PID}, err
}

// LandLockHolder returns the slug of the action of tasks whose live runner holds the land lock, empty when none does.
// runsDir is the directory of all the hub's runs.
func LandLockHolder(runsDir string, tasks []boardengine.Task) (string, error) {
	action, running := boardengine.RunningAction(tasks)
	if !running {
		return "", nil
	}
	seen, err := RunOf(runsDir, action.Slug, action.ActionRun).observe()
	if err != nil || !seen.HoldsLandLock || seen.Result != "" || !seen.runnerLives {
		return "", err
	}
	return action.Slug, nil
}
