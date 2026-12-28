// pauseorigin.go tells a pause the receiving orch is not told of, one a trial or that orch asked for, from any other.

package dobbyengine

import "github.com/Knatte18/loomyard/internal/runfsm"

// PauseOrigin is who asked for a pause that a batten or child status records, as the receiving orch sees it.
type PauseOrigin string

// The origins of a pause.
const (
	// PauseNone means the status records no pause.
	PauseNone PauseOrigin = ""
	// PauseAsked is a pause a trial or the receiving orch asked for.
	PauseAsked PauseOrigin = "asked"
	// PauseOther is any other pause, one with no caller label included.
	PauseOther PauseOrigin = "other"
)

// pausedAsAsked reports whether reading shows run held by nothing but pauses a trial or the receiving orch asked for.
// A halted part, a driver that died while it waited and any other pause each make it false.
func pausedAsAsked(run RunView, reading WatchReading) bool {
	if runfsm.State(reading.Run) != runfsm.Paused || reading.WaitDied {
		return false
	}
	if haltedState(reading.BattenState) || haltedState(reading.ChildState) {
		return false
	}
	if run.Pause == PauseOther || reading.ChildPause == PauseOther {
		return false
	}
	return run.Pause == PauseAsked || reading.ChildPause == PauseAsked
}
