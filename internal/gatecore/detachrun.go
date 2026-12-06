// detachrun.go decides what a detached runner records: its lease, its exit and its card line's phase and exit.
// Its functions turn the facts a runner read into a result the runner writes.

package gatecore

import (
	"strconv"
	"strings"
	"time"
)

// LeaseDeadline returns the deadline a lease holds after a call proposes one.
// A stored deadline that lies after the proposed one is kept, so the lease holds the latest deadline any call wrote.
func LeaseDeadline(stored time.Time, found bool, proposed time.Time) time.Time {
	if found && stored.After(proposed) {
		return stored
	}
	return proposed
}

// LeaseLapsed reports whether a lease that was read no longer holds at now.
// A lease that does not exist has lapsed; a lease that holds at now has not.
func LeaseLapsed(found bool, deadline, now time.Time) bool {
	return !found || !deadline.After(now)
}

// Exit is how a runner's call ended.
type Exit struct {
	// Code is the call's exit code.
	Code int
	// Abandoned is whether a terminating signal or a passed lease cut the call short.
	Abandoned bool
}

// CallExit returns how a runner's call ended.
// A caught terminating signal ends it as 128 plus the signal number, abandoned, whatever else happened.
// A lease that passed while the call ran ends it as 1, abandoned.
// Otherwise the call's own code stands.
func CallExit(signalNumber int32, code int, leasePassedDuringCall bool) Exit {
	switch {
	case signalNumber != 0:
		return Exit{Code: 128 + int(signalNumber), Abandoned: true}
	case leasePassedDuringCall:
		return Exit{Code: 1, Abandoned: true}
	}
	return Exit{Code: code}
}

// CardLineExit returns the exit code of a card-verify run whose line ended as how says.
// An empty how is a pass and exits 0.
// A line that `exited N` with N not zero exits N, and any other failure exits 1.
func CardLineExit(how string) int {
	if how == "" {
		return 0
	}
	if code, ok := strings.CutPrefix(how, "exited "); ok {
		if parsed, err := strconv.Atoi(code); err == nil && parsed != 0 {
			return parsed
		}
	}
	return 1
}

// LinePhase is the phase a card-verify run reports while its line waits or runs.
type LinePhase struct {
	// State is PhaseSlots for a wait for a slot, else PhaseRunning.
	State string
	// Line is the card line the phase is for.
	Line string
}

// CardLinePhase returns the phase of a card line that waits for a slot when slotWait is set, else runs.
func CardLinePhase(slotWait bool, line string) LinePhase {
	if slotWait {
		return LinePhase{State: PhaseSlots, Line: line}
	}
	return LinePhase{State: PhaseRunning, Line: line}
}
