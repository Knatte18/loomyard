// keeper.go implements the side that starts the hub's actions and settles the running one from its run record.

package actionengine

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// claimBound is how long a started runner has to claim its run before it counts as gone.
const claimBound = time.Minute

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

	// unclaimedRun is the running action's run while no runner has claimed it, and unclaimedSince when that was first seen.
	unclaimedRun   string
	unclaimedSince time.Time
}

// SettleRunning settles the running action once its run has ended.
// It returns a line that says what it settled, empty when nothing was.
func (k *Keeper) SettleRunning(now time.Time) (string, error) {
	reading, err := k.Read()
	if err != nil {
		return "", err
	}
	action, running := boardengine.RunningAction(reading.Tasks)
	if !running {
		return "", nil
	}
	outcome, ended, err := k.outcomeOf(action, reading, now)
	if err != nil || !ended {
		return "", err
	}
	return k.settle(action.Slug, action.ActionRun, outcome)
}

// outcomeOf returns how the run of the running action ended, and false while it goes on.
// It ends what is left of the script of a dead runner.
func (k *Keeper) outcomeOf(action boardengine.Task, reading Reading, now time.Time) (boardengine.ActionOutcome, bool, error) {
	if !reading.IsHere(action.ActionMachine) {
		return boardengine.ActionOutcome{
			Status:  boardengine.StatusFailed,
			Failure: fmt.Sprintf("the outcome is unknown here: the run started on the machine %q", action.ActionMachine),
		}, true, nil
	}
	seen, err := RunOf(k.RunsDir, action.Slug, action.ActionRun).observe()
	if err != nil {
		return boardengine.ActionOutcome{}, false, fmt.Errorf("read the run record of the action %s: %w", action.Slug, err)
	}
	outcome, ended := judge(seen, k.unclaimedFor(action.ActionRun, seen, now))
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

// judge returns how a run ended, and false while it goes on.
// unclaimed is how long the run has been seen with no runner.
func judge(seen observation, unclaimed time.Duration) (boardengine.ActionOutcome, bool) {
	switch seen.Result {
	case ResultDone:
		return boardengine.ActionOutcome{Status: boardengine.StatusDone, Commit: seen.Commit}, true
	case ResultNotStarted:
		return boardengine.ActionOutcome{}, true
	case "":
		if seen.runnerLives || (seen.Runner.PID == 0 && unclaimed < claimBound) {
			return boardengine.ActionOutcome{}, false
		}
		return boardengine.ActionOutcome{Status: boardengine.StatusFailed, Commit: seen.Commit, Failure: "the runner ended without an outcome"}, true
	default:
		return boardengine.ActionOutcome{Status: boardengine.StatusFailed, Commit: seen.Commit, Failure: seen.Reason}, true
	}
}

// settle writes outcome on the action slug while it still runs runID, and returns the line that says so.
func (k *Keeper) settle(slug, runID string, outcome boardengine.ActionOutcome) (string, error) {
	outcome.Failure = k.boardReason(outcome.Failure)
	board, err := k.OpenBoard()
	if err != nil {
		return "", err
	}
	settled, err := board.SettleAction(slug, runID, outcome)
	if err != nil || !settled {
		return "", err
	}
	switch outcome.Status {
	case boardengine.StatusDone:
		return fmt.Sprintf("action %s done at %s", slug, outcome.Commit), nil
	case boardengine.StatusFailed:
		return fmt.Sprintf("action %s failed: %s", slug, outcome.Failure), nil
	}
	return fmt.Sprintf("action %s did not start its script and is released again", slug), nil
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
// It returns a line that says what it did with that action, empty when there was none.
func (k *Keeper) StartNext(now time.Time) (string, error) {
	reading, err := k.Read()
	if err != nil {
		return "", err
	}
	// The write picks the action again under the board's lock; this read spares a step with nothing to start that lock.
	if _, ready := boardengine.NextAction(reading.Tasks, reading.Dependencies); !ready || reading.FrontOpen || reading.AdoptHolds {
		return "", nil
	}
	board, err := k.OpenBoard()
	if err != nil {
		return "", err
	}
	runID := now.UTC().Format("20060102-150405.000000000")
	action, written, err := board.StartNextAction(runID, reading.Machine)
	if err != nil || !written {
		return "", err
	}
	switch *action.Status {
	case boardengine.StatusFailed:
		return fmt.Sprintf("action %s failed: %s", action.Slug, action.ActionFailure), nil
	case boardengine.StatusDraft:
		return fmt.Sprintf("action %s is a draft again, since only the operator releases its script %s", action.Slug, action.Script), nil
	}
	if launchErr := k.Launch(action.Slug, runID); launchErr != nil {
		line, err := k.settle(action.Slug, runID, boardengine.ActionOutcome{
			Status: boardengine.StatusFailed, Failure: "the runner did not start; the lym log of the machine names the cause",
		})
		return line, errors.Join(fmt.Errorf("start the runner of the action %s: %w", action.Slug, launchErr), err)
	}
	return fmt.Sprintf("action %s started as the run %s", action.Slug, runID), nil
}
