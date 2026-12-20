// exitcodes.go maps how the serve and probe modes of the farm server ended to their exit codes.

package farmserve

import "errors"

// serveExitFacts is how a serve ended.
type serveExitFacts struct {
	// err is what the serve ended on, nil for a clean end.
	err error
	// ownUser says the server ran in own-user mode.
	ownUser bool
}

// serveExitCode returns the exit code of a serve.
// A held server lock the serve could not hand its pairing past, and a failed start probe, have codes of their own.
// An own-user serve also has one for ending to restart and one for a failed self-check.
func serveExitCode(f serveExitFacts) int {
	switch {
	case f.err == nil:
		return 0
	case f.ownUser && errors.Is(f.err, ErrRestart):
		return exitRestart
	case errors.Is(f.err, ErrRunning):
		return RunningExit
	case errors.Is(f.err, ErrMachineProbe):
		return exitMachine
	case f.ownUser && errors.Is(f.err, ErrSelfCheck):
		return exitBinary
	}
	return exitFailure
}

// probeExitFacts is what the steps of the probe mode returned, nil for a step that passed or has not run.
type probeExitFacts struct {
	selfCheckErr, executableErr, probeErr error
}

// probeExitCode returns the exit code of the probe mode.
// A binary that fails its self-check or cannot be found has one code, and a machine that fails a start probe another.
func probeExitCode(f probeExitFacts) int {
	switch {
	case f.selfCheckErr != nil || f.executableErr != nil:
		return exitBinary
	case f.probeErr != nil:
		return exitMachine
	}
	return 0
}
