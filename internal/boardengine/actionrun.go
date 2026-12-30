// actionrun.go holds the board writes of an action's script run, made with no strand: its start, success and settling.
// It also holds which action starts next and how a settled run shows on the board.

package boardengine

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
)

// The board.json keys of the facts of an action's last run and of its count of runner deaths;
// an upsert payload carries none of them.
const (
	actionRunKey     = "action_run"
	actionMachineKey = "action_machine"
	actionCommitKey  = "action_commit"
	actionFailureKey = "action_failure"
	actionSettledKey = "action_settled"

	actionSucceededKey    = "action_succeeded"
	actionRunnerDeathsKey = "action_runner_deaths"
)

// shownCommitLength is how many digits of a commit a row shows.
const shownCommitLength = 10

// ActionOutcome is how the run of an action's script ended.
type ActionOutcome struct {
	// Status is StatusDone or StatusFailed, or empty for a run that ended before its script started.
	// An action whose run never started its script is released as it was before.
	Status string
	// Commit is the commit the script ran at, empty when the run recorded none.
	Commit string
	// Failure says which step of the run failed and how, empty when none did.
	// A done outcome carries one when a step after the script failed.
	Failure string
	// RunnerDeaths is the count the action carries to its next run:
	// how many of its runs in a row ended with the runner dead before the script.
	RunnerDeaths int
}

// NextAction returns the action of tasks to start now: the one released first among those nothing holds.
// A park, a dependency that is not met and any running action each hold an action.
func NextAction(tasks []Task, dependencies Dependencies) (Task, bool) {
	if _, running := RunningAction(tasks); running {
		return Task{}, false
	}
	parks := NewParks(tasks)
	var ready []Task
	for _, t := range tasks {
		if _, parkedBy := parks.Of(t.Slug); t.Kind == KindAction && IsEmptyStatus(t.Status) && parkedBy == "" && len(dependencies.Pending(t)) == 0 {
			ready = append(ready, t)
		}
	}
	if len(ready) == 0 {
		return Task{}, false
	}
	return slices.MinFunc(ready, compareQueued), true
}

// RunningAction returns the action of tasks whose script runs, or has succeeded in a run that is not settled.
func RunningAction(tasks []Task) (Task, bool) {
	if i := slices.IndexFunc(tasks, isRunningAction); i >= 0 {
		return tasks[i], true
	}
	return Task{}, false
}

// StartNextAction gives the action to start now the status running, with runID and machine as the run it starts.
// It returns the action as the write leaves it, and false when none was ready and nothing was written.
// An action whose script the hub's config no longer names comes back failed.
// One whose script leaves the release to the operator, with no such release for that script, comes back as a draft.
func (b *Board) StartNextAction(runID, machine string) (Task, bool, error) {
	written := false
	result, _, err := b.actionRunWriter().boardCriticalSection(func(store *Store) (any, error) {
		next, found := NextAction(store.tasks, newDependencies(store.tasks).withForeign(store.foreign))
		if !found {
			return noWrite{result: Task{}}, nil
		}
		config, err := actionWrite{scripts: b.actionScripts}.readScripts(next.Slug)
		if err != nil {
			return nil, err
		}
		written = true
		i, _ := store.index(next.Slug)
		started := &store.tasks[i]
		clearActionRun(started)
		script, configured := config.Scripts[started.Script]
		status := StatusRunning
		switch {
		case !configured:
			status = StatusFailed
			started.ActionFailure = ScriptGoneFailure(started.Script)
			started.ActionSettled = entryTime(b.now())
		case script.OperatorRelease && started.OperatorRelease != started.Script:
			status = StatusDraft
			started.OperatorRelease, started.OperatorReleaseCommit = "", ""
		default:
			started.ActionRun, started.ActionMachine = runID, machine
		}
		started.Status = &status
		return *started, nil
	}, nil)
	if err != nil {
		return Task{}, false, err
	}
	return result.(Task), written, nil
}

// ScriptGoneFailure returns the failure of an action whose script the hub's config no longer names.
func ScriptGoneFailure(script string) string {
	return fmt.Sprintf("%s no longer names the script %q", configengine.KeyName(actionconfig.ModuleName, actionconfig.ScriptsKey), script)
}

// RecordActionSuccess records that the script of the running action slug succeeded at commit, and reports whether it did.
// The action then shows as done, while its status and all it holds stay as they are until it is settled.
// It writes nothing unless the action still runs the run runID with no success on record.
func (b *Board) RecordActionSuccess(slug, runID, commit string) (bool, error) {
	recorded := false
	_, _, err := b.actionRunWriter().boardCriticalSection(func(store *Store) (any, error) {
		i, found := store.index(slug)
		if !found || !isRunningAction(store.tasks[i]) || store.tasks[i].ActionRun != runID || !store.tasks[i].ActionSucceeded.IsZero() {
			return noWrite{}, nil
		}
		recorded = true
		store.tasks[i].ActionCommit, store.tasks[i].ActionSucceeded = commit, entryTime(b.now())
		return nil, nil
	}, nil)
	return recorded && err == nil, err
}

// SettleAction writes outcome on the running action slug, and reports whether it did.
// It writes nothing unless the action still runs the run runID.
// The release and its stamps stay, so an action whose script never started keeps its place among the released ones.
func (b *Board) SettleAction(slug, runID string, outcome ActionOutcome) (bool, error) {
	settled := false
	_, _, err := b.actionRunWriter().boardCriticalSection(func(store *Store) (any, error) {
		i, found := store.index(slug)
		if !found || !isRunningAction(store.tasks[i]) || store.tasks[i].ActionRun != runID {
			return noWrite{}, nil
		}
		settled = true
		action := &store.tasks[i]
		action.ActionRunnerDeaths = outcome.RunnerDeaths
		if outcome.Status == "" {
			clearActionRun(action)
			action.Status = nil
			return nil, nil
		}
		action.Status = &outcome.Status
		action.ActionCommit, action.ActionFailure = outcome.Commit, outcome.Failure
		action.ActionSettled, action.ActionSucceeded = entryTime(b.now()), time.Time{}
		return nil, nil
	}, nil)
	return settled && err == nil, err
}

// actionRunWriter returns a copy of b that writes with no strand, whatever session b writes for.
// Its writes give an action the statuses of a run, and they count as no release.
func (b *Board) actionRunWriter() *Board {
	own := *b
	own.actionRunWrite = true
	own.strandName, own.intakeListing, own.triageListing = "", nil, nil
	return &own
}

// clearActionRun clears the facts of the last run from the action t.
// The count of runner deaths spans several runs, and stays.
func clearActionRun(t *Task) {
	t.ActionRun, t.ActionMachine, t.ActionCommit, t.ActionFailure = "", "", "", ""
	t.ActionSettled, t.ActionSucceeded = time.Time{}, time.Time{}
}

// shownStatus returns the status the board's listings and pages show for t.
// It is done for a running action whose script has succeeded, and t's own status for every other entry.
func shownStatus(t Task) *string {
	if isRunningAction(t) && !t.ActionSucceeded.IsZero() {
		done := StatusDone
		return &done
	}
	return t.Status
}

// actionSettledText returns what a row shows of how the last run of t ended: its commit, its time and its failure.
// For a script that succeeded in a run not settled yet, it says that what waits on the action is still held.
// It is empty for an action whose last run has not ended since its last release, and for every other entry.
func actionSettledText(t Task) string {
	const timeFormat = "2006-01-02 15:04 UTC"
	if t.ActionSettled.IsZero() && t.ActionSucceeded.IsZero() {
		return ""
	}
	var parts []string
	if t.ActionCommit != "" {
		parts = append(parts, "commit "+t.ActionCommit[:min(len(t.ActionCommit), shownCommitLength)])
	}
	if t.ActionSettled.IsZero() {
		return strings.Join(append(parts, "succeeded "+t.ActionSucceeded.UTC().Format(timeFormat),
			"what waits on it is held until the dobby runs the new lym"), " · ")
	}
	parts = append(parts, "settled "+t.ActionSettled.UTC().Format(timeFormat))
	if t.ActionFailure != "" {
		parts = append(parts, t.ActionFailure)
	}
	return strings.Join(parts, " · ")
}
