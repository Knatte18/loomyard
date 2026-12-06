// startupsetup.go decides how a start that never became ready ends:
// the error it fails with, which names the provider's setup screen when one showed, and whether it may launch again.

package shuttleengine

import (
	"errors"
	"fmt"
)

// ErrSetupScreen reports that a start ended because its provider showed its first-run setup or login screen.
// Only the operator answers that screen, so a caller that relaunches a not-ready start never relaunches this one.
// Every error that matches it also matches ErrNotStarted.
var ErrSetupScreen = errors.New("shuttle: the provider shows its first-run setup or login screen")

// setupScreenError is the not-ready error of a start whose provider showed its first-run setup or login screen.
// It matches ErrNotStarted and ErrSetupScreen, and its text names the screen in place of ErrNotStarted's.
type setupScreenError struct {
	// wayForward is the engine's step that clears the screen, empty when the engine names none.
	wayForward string
}

// Error implements error.
func (e setupScreenError) Error() string {
	text := "shuttle: the provider shows its first-run setup or login screen, which no run answers"
	if e.wayForward == "" {
		return text
	}
	return text + "; way forward: " + e.wayForward
}

// Unwrap returns ErrNotStarted, so a caller that classifies a not-ready start still matches it.
func (setupScreenError) Unwrap() error { return ErrNotStarted }

// Is reports whether target is ErrSetupScreen.
// Every setupScreenError matches it beside the ErrNotStarted it unwraps to.
func (setupScreenError) Is(target error) bool { return target == ErrSetupScreen }

// NotStartedCause returns the error a not-started result stands for, for a caller that rebuilds the start error from it.
// It is ErrNotStarted, and for a result that ended on its provider's setup screen it also matches ErrSetupScreen.
func (r Result) NotStartedCause() error {
	if r.SetupScreen {
		return fmt.Errorf("%w: %w", ErrSetupScreen, ErrNotStarted)
	}
	return ErrNotStarted
}

// notStartedError returns the error a not-ready teardown with cause leads with.
// A start that never started and ended on its provider's setup screen leads with a setupScreenError.
// That error carries the engine's way forward when the engine is a SetupScreenGuide.
// Any other teardown leads with ErrNotStarted.
func (run *Run) notStartedError(cause error) error {
	if cause != nil || run.state.Started || !run.startupSetupShown {
		return ErrNotStarted
	}
	screen := setupScreenError{}
	if guide, ok := run.engine.(SetupScreenGuide); ok {
		screen.wayForward = guide.SetupWayForward(run.runDir)
	}
	return screen
}

// startRetryable reports whether a start attempt that ended with result may be launched again:
// its provider died before it took its first input, on no setup screen, and the teardown removed its strand.
// A fresh launch then never leaves two agents for one start, nor opens on a screen only the operator answers.
func (run *Run) startRetryable(result Result) bool {
	return result.Outcome == OutcomeDied && !run.startupSetupShown && run.startupStrandRemoved
}
