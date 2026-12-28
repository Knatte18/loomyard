// followupgate.go implements the follow-up gate:
// it holds a session at its turn end until the run has written the task's follow-up note.

package loomshed

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// NewFollowupGate returns a must-pass shuttleengine.Gate.
// unfilled answers the slug of the task's open follow-up note while the run has not written it, "" when none waits.
// The gate fails while unfilled names a note, and it never judges the text a run wrote.
// The findings name the note and say how to write it.
func NewFollowupGate(unfilled func() (string, error)) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		note, err := unfilled()
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("loomshed: follow-up gate: %w", err)
		}
		if note == "" {
			return shuttleengine.GateResult{Passed: true}, nil
		}
		return shuttleengine.GateResult{Findings: fmt.Sprintf("This run has not written %q, the follow-up note its task's result reaches the operator through.\n"+
			"way forward: write the note's body to a file under `.scratch/`, set it with `lym board upsert '{\"slug\":\"%s\"}' --body-file <path>`, and end your turn again. "+
			"Fill the note as `lym board policy notes` says for a study's run. "+
			"Leave the note open: the operator settles it, and a note they have closed passes this gate.", note, note)}, nil
	}
}
