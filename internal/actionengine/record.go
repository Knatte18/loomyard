// record.go defines the directory and the record of one run of an action's script.
// It holds the claim of a run and the read that tells a live runner from a dead one.

package actionengine

import (
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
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

// The results a runner records.
const (
	// ResultDone is a script that succeeded.
	ResultDone Result = "done"
	// ResultFailed is a run that failed at a step its reason names.
	ResultFailed Result = "failed"
	// ResultNotStarted is a run that gave way before its script started.
	ResultNotStarted Result = "not_started"
)

// RunRecord is what a runner tells of its run.
type RunRecord struct {
	// Runner is the process that claimed the run, zero while none has.
	Runner proc.TreeRecord `json:"runner,omitzero"`
	// Script is the process tree of the script, zero until it started.
	Script proc.TreeRecord `json:"script,omitzero"`
	// Commit is the prime's HEAD the script ran at, empty until it was read.
	Commit string `json:"commit,omitempty"`
	Result Result `json:"result,omitempty"`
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

// claim records the calling process as the run's one runner.
func (r Run) claim() error {
	self := proc.SelfRecord()
	self.StartTime, _ = startReading(self.PID)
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
	lives := runnerLives(first)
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

// runnerLives reports whether the process runner still runs, and not a later one under the same id.
func runnerLives(runner proc.TreeRecord) bool {
	if runner.PID == 0 || !proc.IsRunning(runner.PID) {
		return false
	}
	started, _ := startReading(runner.PID)
	return started == runner.StartTime
}

// startReading returns a reading of when the process pid started that no later process under that id shares.
func startReading(pid int) (string, bool) {
	if started, ok := proc.StartTime(pid); ok {
		return started, true
	}
	// Windows has no start time in ticks, only the creation time.
	created, ok := proc.CreationTime(pid)
	if !ok {
		return "", false
	}
	return strconv.FormatInt(created.UnixNano(), 10), true
}
