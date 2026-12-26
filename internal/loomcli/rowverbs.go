// rowverbs.go holds what the verbs share that a row's own agent runs, or that a row's agent keeps others from running:
// where the run stands, the refusal away from the verb's row, and the read of the worktree's sessions.

package loomcli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/state"
)

// rowVerbFailure reports a seam that could not be read or written as an error envelope that names a re-run.
func rowVerbFailure(out io.Writer, verb, what string, err error) int {
	return output.Err(out, fmt.Sprintf("loom: %s: %s: %s; way forward: run lym loom %s again, and tell the operator when it keeps failing", verb, what, err, verb))
}

// verbRow is the recipe row a verb belongs to.
type verbRow struct {
	// name is the row's name in every recipe that holds it.
	name string
	// without says what a run whose recipe lacks the row goes without, and the way forward.
	without string
	// inRecipe answers the row's name in the run's recipe, and false when the recipe has none.
	inRecipe func() (string, bool, error)
	// current answers the status file's current producer, empty when the run has no status file.
	current func() (string, error)
}

// refuseAwayFrom refuses verb, with the way forward, for a run that does not stand at row.
// It returns the exit code and true when it refused or could not read the rows;
// it returns false when the run stands at the row.
func refuseAwayFrom(out io.Writer, verb string, row verbRow) (int, bool) {
	name, hasRow, err := row.inRecipe()
	if err != nil {
		return rowVerbFailure(out, verb, "read the run's recipe rows", err), true
	}
	if !hasRow {
		return output.Err(out, fmt.Sprintf("loom: %s: this run's recipe has no %s row, so %s; `lym loom status` shows where the run stands", verb, row.name, row.without)), true
	}

	current, err := row.current()
	if err != nil {
		return rowVerbFailure(out, verb, "read the run's current row", err), true
	}
	if current != name {
		if current == "" {
			current = "none"
		}
		return output.Err(out, fmt.Sprintf("loom: %s: the run's current row is %s, not %s; way forward: run lym loom %s while the run stands at %s; lym loom status shows the current row", verb, current, name, verb, name)), true
	}
	return 0, false
}

// currentRunRow returns the current producer of the run at location, empty when the run has no status file.
func currentRunRow(location *lymcwd.Location) (string, error) {
	status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(location, shedrun.SelfRunID), shedrun.StatusLock(location, shedrun.SelfRunID))
	// A run directory not yet created fails the lock open with not-exist; that is an absent status file too.
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !found) {
		return "", nil
	}
	return status.CurrentProducer, err
}

// runningRecordOwner returns the row that owns the decision record of the run at status while it runs, empty for none.
func runningRecordOwner(status shedengine.Status, found bool) string {
	if found && status.State == shedengine.StateRunning && loomshed.OwnsDecisionRecord(status.CurrentProducer) {
		return status.CurrentProducer
	}
	return ""
}

// sessionReaderOf returns the shuttle configuration and the engines the sessions of target's worktree are read through.
func sessionReaderOf(target *lymcwd.Location) (shuttleengine.Config, shuttleengine.EngineSet, error) {
	configDirs := fabricengine.ConfigDirs(target)
	cfg, err := shuttleengine.LoadConfig(configDirs, "shuttle")
	if err != nil {
		return shuttleengine.Config{}, shuttleengine.EngineSet{}, err
	}
	engines, err := shuttleengines.New(cfg, configDirs)
	return cfg, engines, err
}
