// movedhub.go makes the intake record name the place its hub was moved to.

package intakeagent

import (
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/state"
)

// MendMovedRecord makes the intake record at path name the present place of its moved hub.
// It reports whether the record changed; an absent record is no change.
func MendMovedRecord(path string, move movedpath.Move) (bool, error) {
	return state.RewriteFile(path, lockPath(path), move.InJSON)
}
