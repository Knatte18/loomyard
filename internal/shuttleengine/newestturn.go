// newestturn.go reads what started the newest turn of a strand's running run.
// It lets a command that a session runs tell the operator's typed word from the session's own.

package shuttleengine

import (
	"os"
	"path/filepath"
)

// Turn is one turn of a run.
type Turn struct {
	// Position is above zero and grows from each turn of the run to the next.
	Position int64
	// OperatorText is what an operator typed to start the turn, empty when anything else started it.
	OperatorText string
}

// ReadNewestTurn returns the newest turn of the running run on the strand strandName, and whether there is one.
// It reads the runs under the run-directory root of anchorPath, each through the engine of engines its record names.
// The newest run counts when several records of the strand read as running.
func ReadNewestTurn(cfg Config, anchorPath string, engines EngineSet, strandName string) (Turn, bool, error) {
	root := runDirRoot(cfg, anchorPath)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return Turn{}, false, nil
	}
	if err != nil {
		return Turn{}, false, err
	}
	var newestDir string
	var newest RunState
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		runDir := filepath.Join(root, entry.Name())
		rs, found, err := loadRunState(runDir)
		if err != nil || !found || rs.StrandName != strandName || rs.Outcome != runOutcomeRunning {
			continue
		}
		if newestDir == "" || rs.CreatedAt > newest.CreatedAt {
			newestDir, newest = runDir, rs
		}
	}
	if newestDir == "" {
		return Turn{}, false, nil
	}
	engine, err := engines.Lookup(newest.Engine)
	if err != nil {
		return Turn{}, false, err
	}
	// The turn reading takes an unreadable events file for one with no turns, so the failure is found here.
	events, err := os.Open(newest.EventsPath)
	if err != nil {
		return Turn{}, false, err
	}
	if err := events.Close(); err != nil {
		return Turn{}, false, err
	}
	starts := runTurnStarts(newestDir, newest, engine)
	if len(starts) == 0 {
		return Turn{}, false, nil
	}
	last := starts[len(starts)-1]
	return Turn{Position: last.end, OperatorText: last.operatorInstruction}, true, nil
}
