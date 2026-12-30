// movedhub.go makes the relay record name the place its hub was moved to.

package relayengine

import (
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/state"
)

// MendMovedRecord makes the relay record of paths name the present place of its moved hub.
// It reports whether the record changed; an absent record is no change.
func MendMovedRecord(paths Paths, move movedpath.Move) (bool, error) {
	return state.RewriteFile(paths.RelayPath, paths.RelayLockPath, move.InJSON)
}
