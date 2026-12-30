// keeper.go implements the side that starts the hub's actions and settles the running one from its run record.

package actionengine

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

const (
	// claimBound is how long a started runner has to claim its run before it counts as gone.
	claimBound = time.Minute
	// reexecBound is how long the success of a script that replaces lym waits for this process to run the new binary.
	reexecBound = 30 * time.Minute
	// deathLimit is the number of runs in a row with the runner dead before the script that fails the action.
	deathLimit = 3
)

// The failures of a done action whose script replaced lym under a process that did not move to it.
const (
	// reexecMissed is the failure when the process tried to move and could not.
	reexecMissed = "the script succeeded, but the dobby did not start itself again on the new lym; " + restartWayForward
	// reexecLate is the failure when the process had not moved within reexecBound.
	reexecLate = "the script succeeded, but the dobby had not started itself again on the new lym 30 minutes later, " +
		"for example with a pass still in flight; " + restartWayForward
	// restartWayForward is how the operator moves the process to the new binary.
	restartWayForward = "way forward: run `lym beam stop`, then `lym beam start` in the prime"
)

// boardReasonLength caps how many characters of a failure the board keeps.
const boardReasonLength = 400

// Reading is what one step reads of the hub's board.
type Reading struct {
	Tasks        []boardengine.Task
	Dependencies boardengine.Dependencies
	// FrontOpen reports a front task open in the prime, which holds every start.
	FrontOpen bool
	// AdoptHolds reports a standing adopt hold, which holds every start.
	AdoptHolds bool
	// Machine is this machine's name.
	Machine string
	// IsHere reports whether a recorded machine name means this machine.
	IsHere func(machine string) bool
}

// Keeper starts and settles the actions of one hub.
// It is not safe for concurrent use, and every exported field must be set.
type Keeper struct {
	// HubDir is the hub's directory, which a reason kept on the board leaves out of its paths.
	HubDir string
	// RunsDir is the directory of all the hub's runs.
	RunsDir string
	Read    func() (Reading, error)
	// OpenBoard opens the board the start and the settling are written to.
	OpenBoard func() (*boardengine.Board, error)
	// Launch starts the detached runner of a run.
	Launch func(slug, runID string) error
	// Settings returns the settings of a script, the zero ones for a script the hub's config does not name.
	Settings func(script string) (actionconfig.Script, error)
	// RunsInstalled reports whether this process started from the lym binary that is installed now.
	RunsInstalled func() bool
	// CanReexec reports whether this process can move to a newly installed binary by itself.
	CanReexec func() bool

	// unclaimedRun is the running action's run while no runner has claimed it, and unclaimedSince when that was first seen.
	unclaimedRun   string
	unclaimedSince time.Time
}

// Step is what one step did with an action; the zero Step did nothing.
type Step struct {
	// Slug is the action's slug, and Line says what was done with it.
	Slug, Line string
	// Event is the kind of hub event the step makes, empty for none.
	Event string
}

// SettleRunning settles the running action once its run has ended.
// A success that waits for this process to run the new binary is put on the board at once, with the action unsettled.
// reexecFailed reports that this process tried to move to a new binary and could not.
func (k *Keeper) SettleRunning(now time.Time, reexecFailed bool) (Step, error) {
	reading, err := k.Read()
	if err != nil {
		return Step{}, err
	}
	action, running := boardengine.RunningAction(reading.Tasks)
	if !running {
		return Step{}, nil
	}
	outcome, ended, err := k.outcomeOf(action, reading, now, reexecFailed)
	switch {
	case err != nil:
		return Step{}, err
	case ended:
		return k.settle(action.Slug, action.ActionRun, outcome)
	case outcome.Status == boardengine.StatusDone && action.ActionSucceeded.IsZero():
		return k.recordSuccess(action.Slug, action.ActionRun, outcome.Commit)
	}
	return Step{}, nil
}

// recordSuccess puts the success of the script of the action slug on the board, with the action unsettled.
// It returns the step that says so.
func (k *Keeper) recordSuccess(slug, runID, commit string) (Step, error) {
	board, err := k.OpenBoard()
	if err != nil {
		return Step{}, err
	}
	recorded, err := board.RecordActionSuccess(slug, runID, commit)
	if err != nil || !recorded {
		return Step{}, err
	}
	return Step{Slug: slug, Line: fmt.Sprintf("the script of the action %s succeeded at %s; what waits on it is held until the dobby runs the new lym", slug, commit)}, nil
}

// outcomeOf returns how the run of the running action ended, and false while it goes on.
// A done outcome beside false is a script that succeeded and waits for this process to run the new binary.
// It ends what is left of the script of a dead runner.
// For a runner that died before its script started, it records that outcome.
func (k *Keeper) outcomeOf(action boardengine.Task, reading Reading, now time.Time, reexecFailed bool) (boardengine.ActionOutcome, bool, error) {
	if !reading.IsHere(action.ActionMachine) {
		return boardengine.ActionOutcome{
			Status:  boardengine.StatusFailed,
			Failure: fmt.Sprintf("the outcome is unknown here: the run started on the machine %q", action.ActionMachine),
		}, true, nil
	}
	run := RunOf(k.RunsDir, action.Slug, action.ActionRun)
	seen, err := run.observe()
	if err != nil {
		return boardengine.ActionOutcome{}, false, fmt.Errorf("read the run record of the action %s: %w", action.Slug, err)
	}
	if seen.diedBeforeScript() {
		if seen.RunRecord, err = run.recordDeathBeforeScript(now); err != nil {
			return boardengine.ActionOutcome{}, false, fmt.Errorf("record that the script of the action %s never started: %w", action.Slug, err)
		}
	}
	facts := runFacts{
		observation: seen, unclaimed: k.unclaimedFor(action.ActionRun, seen, now),
		earlierDeaths: action.ActionRunnerDeaths, runnerLog: run.RunnerLog(),
	}
	if seen.Result == ResultDone && k.CanReexec() && !k.RunsInstalled() {
		missed := reexecFailed || now.Sub(seen.Ended) >= reexecBound
		// Only the success of a script that replaces lym is put on record, so a recorded one needs no settings.
		replaces := !action.ActionSucceeded.IsZero()
		if !replaces {
			script, err := k.Settings(action.Script)
			switch {
			case err != nil && !missed:
				return boardengine.ActionOutcome{}, false, fmt.Errorf("read whether the script of the action %s replaces lym: %w", action.Slug, err)
			case err != nil:
				// Settings that do not read must not hold the action past the bound.
				logger.Warn("actionengine: whether the script replaces lym does not read, so the action settles with no word of a missed re-exec", "action", action.Slug, "script", action.Script, "error", err)
			}
			replaces = script.ReplacesLym
		}
		facts.awaitsReexec = replaces && !missed
		switch {
		case replaces && reexecFailed:
			facts.reexecFailure = reexecMissed
		case replaces && missed:
			facts.reexecFailure = reexecLate
		}
	}
	outcome, ended := judge(facts)
	if ended && seen.Result == "" && seen.Script.PID != 0 {
		killed, err := proc.KillTree(seen.Script)
		if err != nil {
			return boardengine.ActionOutcome{}, false, fmt.Errorf("end the script the dead runner of the action %s left: %w", action.Slug, err)
		}
		if killed {
			logger.Info("actionengine: ended the script a dead runner left", "action", action.Slug, "pgid", seen.Script.PGID)
		}
	}
	return outcome, ended, nil
}

// unclaimedFor returns how long the run runID has been seen with no runner, zero once one claimed it.
func (k *Keeper) unclaimedFor(runID string, seen observation, now time.Time) time.Duration {
	if seen.Runner.PID != 0 {
		return 0
	}
	if k.unclaimedRun != runID {
		k.unclaimedRun, k.unclaimedSince = runID, now
	}
	return now.Sub(k.unclaimedSince)
}

// runFacts are what the end of a run on this machine is judged by.
type runFacts struct {
	observation
	// unclaimed is how long the run has been seen with no runner.
	unclaimed time.Duration
	// awaitsReexec reports that the script replaced lym and this process can still move to the new binary.
	awaitsReexec bool
	// reexecFailure is what failed when a script replaced lym and this process did not move to it in time.
	// It is empty for every other run.
	reexecFailure string
	// earlierDeaths is how many runs in a row before this one ended with the runner dead before the script.
	earlierDeaths int
	// runnerLog is the path of the file that holds the runner's own output.
	runnerLog string
}

// judge returns how a run ended, and false while it goes on.
// A done outcome beside false is a script that succeeded and waits for this process to run the new binary.
func judge(run runFacts) (boardengine.ActionOutcome, bool) {
	failure := run.Reason
	switch {
	case run.Result == ResultDone:
		outcome := boardengine.ActionOutcome{Status: boardengine.StatusDone, Commit: run.Commit, Failure: run.reexecFailure}
		return outcome, !run.awaitsReexec
	case run.Result != "" && run.Result != ResultNotStarted:
	case run.Result == "" && (run.runnerLives || (run.Runner.PID == 0 && run.unclaimed < claimBound)):
		return boardengine.ActionOutcome{}, false
	case run.StoppedBy != "":
		failure = stoppedFailure(run.StoppedBy)
	case run.Result == ResultNotStarted && !run.RunnerDied:
		return boardengine.ActionOutcome{RunnerDeaths: run.earlierDeaths}, true
	case run.Result == ResultNotStarted:
		deaths := run.earlierDeaths + 1
		if deaths < deathLimit {
			return boardengine.ActionOutcome{RunnerDeaths: deaths}, true
		}
		failure = fmt.Sprintf("the runner died before the script started in %d runs in a row; what the last one printed is in %s", deaths, run.runnerLog)
	default:
		failure = "the runner ended without an outcome"
	}
	return boardengine.ActionOutcome{Status: boardengine.StatusFailed, Commit: run.Commit, Failure: failure}, true
}

// settle writes outcome on the action slug while it still runs runID, and returns the step that says so.
func (k *Keeper) settle(slug, runID string, outcome boardengine.ActionOutcome) (Step, error) {
	outcome.Failure = k.boardReason(outcome.Failure)
	board, err := k.OpenBoard()
	if err != nil {
		return Step{}, err
	}
	settled, err := board.SettleAction(slug, runID, outcome)
	if err != nil || !settled {
		return Step{}, err
	}
	step := Step{Slug: slug, Event: hubevents.KindActionSettle}
	switch outcome.Status {
	case boardengine.StatusDone:
		step.Line = fmt.Sprintf("action %s done at %s", slug, outcome.Commit)
		if outcome.Failure != "" {
			step.Line += ": " + outcome.Failure
		}
	case boardengine.StatusFailed:
		step.Line = fmt.Sprintf("action %s failed: %s", slug, outcome.Failure)
	default:
		step.Line = fmt.Sprintf("action %s did not start its script and is released again", slug)
	}
	return step, nil
}

// boardReason returns reason as the board keeps it: on one line, with no path of this machine, and of bounded length.
func (k *Keeper) boardReason(reason string) string {
	reason = strings.ReplaceAll(reason, k.HubDir+"/", "")
	reason = strings.ReplaceAll(reason, k.HubDir+`\`, "")
	reason = strings.Join(strings.Fields(reason), " ")
	if characters := []rune(reason); len(characters) > boardReasonLength {
		reason = string(characters[:boardReasonLength]) + " …"
	}
	return reason
}

// StartNext starts the action to run next, unless none is ready or one runs.
func (k *Keeper) StartNext(now time.Time) (Step, error) {
	reading, err := k.Read()
	if err != nil {
		return Step{}, err
	}
	// The write picks the action again under the board's lock; this read spares a step with nothing to start that lock.
	if _, ready := boardengine.NextAction(reading.Tasks, reading.Dependencies); !ready || reading.FrontOpen || reading.AdoptHolds {
		return Step{}, nil
	}
	board, err := k.OpenBoard()
	if err != nil {
		return Step{}, err
	}
	runID := now.UTC().Format("20060102-150405.000000000")
	action, written, err := board.StartNextAction(runID, reading.Machine)
	if err != nil || !written {
		return Step{}, err
	}
	switch *action.Status {
	case boardengine.StatusFailed:
		return Step{Slug: action.Slug, Event: hubevents.KindActionSettle, Line: fmt.Sprintf("action %s failed: %s", action.Slug, action.ActionFailure)}, nil
	case boardengine.StatusDraft:
		return Step{Slug: action.Slug, Line: fmt.Sprintf("action %s is a draft again, since only the operator releases its script %s", action.Slug, action.Script)}, nil
	}
	if launchErr := k.Launch(action.Slug, runID); launchErr != nil {
		step, err := k.settle(action.Slug, runID, boardengine.ActionOutcome{
			Status: boardengine.StatusFailed, Failure: "the runner did not start; the lym log of the machine names the cause",
		})
		return step, errors.Join(fmt.Errorf("start the runner of the action %s: %w", action.Slug, launchErr), err)
	}
	return Step{Slug: action.Slug, Event: hubevents.KindActionStart, Line: fmt.Sprintf("action %s started the run %s of its script %s", action.Slug, runID, action.Script)}, nil
}
