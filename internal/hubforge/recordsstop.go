// recordsstop.go builds a pull stop error for tests.

package hubforge

import "github.com/Knatte18/loomyard/internal/fabricengine"

// NewRecordsStopError returns the *fabricengine.WeftStopError a Fabric.Pull returns for branch.
// The error carries cause as the stop and wayForward as the step that settles it.
func NewRecordsStopError(branch string, cause error, wayForward string) error {
	return &fabricengine.WeftStopError{Branch: branch, Err: cause, WayForward: wayForward}
}
