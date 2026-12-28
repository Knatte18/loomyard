// landingstrands.go holds the landing seam that acts on the run's strands: the conflict session stop.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/reedengine"
)

// conflictSessionStopper returns the seam that stops the run's conflict sessions.
// status reads the strand table and stop ends one strand by guid.
// The table is read at call time.
// A strand is stopped when it is not retiring and its role is the conflict role or a numbered form of it,
// and it is either live or an own-window strand whose pane is present, such as one whose engine exited to its shell.
// The first stop that fails ends the pass, and the seam returns that strand's guid with the error.
// A pass that stops every match, or finds none, returns an empty guid and nil.
func conflictSessionStopper(
	status func() (reedengine.StatusResult, error),
	stop func(guid string) error,
) func() (string, error) {
	return func() (string, error) {
		result, err := status()
		if err != nil {
			return "", err
		}
		for _, strand := range result.Strands {
			if !(strand.Live || strand.OwnWindow && strand.Present) || strand.Retiring {
				continue
			}
			name, err := agentname.Parse(strand.Name)
			if err != nil || !agentname.MatchesRole(name.Role, mergeresolve.ConflictRole) {
				continue
			}
			if err := stop(strand.GUID); err != nil {
				return strand.GUID, err
			}
		}
		return "", nil
	}
}
