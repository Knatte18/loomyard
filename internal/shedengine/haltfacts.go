// haltfacts.go declares the status-file write that records a hand-back's halt facts on the halt's history entry.
// It lives here, beside the other status-file writes, so History stays written by this package alone.

package shedengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/state"
)

// RecordHaltFacts writes facts on the history entry at index of the status file at statusPath, under its lock.
// It serves the Go driver's hand-back of a halt that left that entry.
// It reports false and changes nothing when the history no longer holds index, or the entry there is not at producer.
// Every other field of the file is left as it is.
// A missing or unreadable status file is an error.
func RecordHaltFacts(statusPath, statusLockPath string, index int, producer string, facts HaltFacts) (bool, error) {
	recorded := false
	err := state.UpdateJSON(statusPath, statusLockPath, func(cur Status, found bool) (Status, error) {
		if !found {
			return Status{}, fmt.Errorf("shedengine: status file %q does not exist; Shed never seeds one", statusPath)
		}
		if index < 0 || index >= len(cur.History) || cur.History[index].Producer != producer {
			return cur, nil
		}
		cur.History[index].HaltFacts = facts
		recorded = true
		return cur, nil
	})
	if err != nil {
		return false, err
	}
	return recorded, nil
}
