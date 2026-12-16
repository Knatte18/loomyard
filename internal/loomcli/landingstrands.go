// landingstrands.go holds the landing seams that act on the run's strands.
// They are the verify wait mark and the conflict session stop.

package loomcli

import (
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/reedengine"
)

// driverWaitMark returns the callback landingshed marks the verify wait through.
// It is built over two seams, so a test needs no tmux:
// status reads reed's strand table and setMark sets or clears a strand's pane wait mark.
// The table is read at call time,
// and the mark goes on the driver strand only while that strand is live and not retiring;
// a strand that is gone, dead or replaced makes the call a logged no-op returning nil.
// A failure of either seam is returned for the gate to log.
func driverWaitMark(
	status func() (reedengine.StatusResult, error),
	setMark func(guid, label string, start time.Time) error,
) func(label string, start time.Time) error {
	return func(label string, start time.Time) error {
		result, err := status()
		if err != nil {
			return err
		}
		strand, found := findDriverStrand(result.Strands)
		if !found || !strand.Live || strand.Retiring {
			logger.Info("loomcli: no live driver strand to carry the verify wait mark", "label", label)
			return nil
		}
		return setMark(strand.GUID, label, start)
	}
}

// conflictSessionStopper returns the seam landingshed stops the run's conflict sessions through.
// It is built over two seams, so a test needs no tmux:
// status reads reed's strand table and stop ends one strand by guid.
// The table is read at call time.
// A strand is stopped when it is not retiring and its role is the conflict role or a numbered form of it,
// and it is either live or an own-window strand whose pane is present, such as one whose engine exited to its shell.
// The first stop that fails ends the pass and is returned with that strand's guid;
// a failed table read is returned with an empty guid,
// and a pass that stops every match, or finds none, returns an empty guid and nil.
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
