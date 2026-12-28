// finishedsession.go decides whether a run that stopped for good gives up its terminal session.

package loomcore

// StoppedRun is what is known of a run whose driver is about to exit.
type StoppedRun struct {
	// Done reports whether the run has ended, and ConditionPaused whether it paused at its own pause condition.
	Done, ConditionPaused bool
	// Held reports whether a pause laid on the run from outside covers it, or whether that could not be read.
	Held bool
}

// SessionStrand is one strand of a run's terminal session.
type SessionStrand struct {
	// Status reports whether the strand only draws the run's status.
	Status bool
	// Live reports whether the strand's process runs, and Held whether it was ended to be launched again.
	Live, Held bool
	// Unplaced reports whether the strand's pane is outside the session or could not be looked up, so it may still run.
	Unplaced bool
}

// GivesUpSession reports whether nobody needs the terminal session of run any more, strands being the session's own.
// A status strand alone never keeps a session.
func GivesUpSession(run StoppedRun, strands []SessionStrand) bool {
	if run.Held || (!run.Done && !run.ConditionPaused) {
		return false
	}
	for _, strand := range strands {
		if !strand.Status && (strand.Live || strand.Held || strand.Unplaced) {
			return false
		}
	}
	return true
}
