// movedhub.go makes the dobby's records name the place its hub was moved to.

package dobbyengine

import (
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/state"
)

// MendMovedRecord makes the dobby record at path name the present place of its moved hub.
// The record is a state record or a friction reflection record.
// It reports whether the record changed; an absent record is no change.
func MendMovedRecord(path string, move movedpath.Move) (bool, error) {
	return state.RewriteFile(path, lockPath(path), move.InJSON)
}
