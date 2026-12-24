// gaterules.go holds the gated wait's decisions as pure functions over facts the caller has already read:
// the step at a turn boundary, the busy-pane bound, each entry's state and contract problem, and the recheck spacing.

package shuttleengine

import "time"

// gateBoundaryStep is what a gated run does after evaluating its gate list at a turn boundary.
type gateBoundaryStep int

const (
	// gateBoundaryPending keeps the run waiting on an entry that has no verdict yet.
	gateBoundaryPending gateBoundaryStep = iota
	// gateBoundaryFinalize ends the run with the verdict just evaluated.
	gateBoundaryFinalize
	// gateBoundaryReprompt sends the writer back to work on the failing entry's findings.
	gateBoundaryReprompt
)

// gateBoundaryFacts is what one evaluation of the gate list found.
type gateBoundaryFacts struct {
	// pending reports that an entry has no verdict yet.
	pending bool
	// failedAt is the failing entry's index, or -1 for none.
	failedAt int
	// terminal reports that the failure allows no re-prompt.
	terminal bool
	// fails and attempts are the failing entry's failure count and budget, zero when failedAt is -1.
	fails, attempts int
}

// decideGateBoundary returns the step after an evaluation.
// A pending entry holds the run; no failing entry, a terminal failure or a spent budget ends it;
// a failure with budget left re-prompts.
func decideGateBoundary(f gateBoundaryFacts) gateBoundaryStep {
	switch {
	case f.pending:
		return gateBoundaryPending
	case f.failedAt < 0 || f.terminal || f.fails >= f.attempts:
		return gateBoundaryFinalize
	}
	return gateBoundaryReprompt
}

// heldRepromptCount counts the re-prompt sends held in a row by a pane with no input box.
// It returns the next count, which is zero when the pane did show an input box.
// It also reports whether that count reached the bound on such sends.
func heldRepromptCount(count int, noInputBox bool) (int, bool) {
	if !noInputBox {
		return 0, false
	}
	count++
	return count, count >= maxNoInputBoxReprompts
}

// gateEntryFacts is what decides one gate entry's state at an evaluation.
type gateEntryFacts struct {
	// attempts is the entry's re-prompt budget; zero turns the entry off.
	attempts int
	// passOnCap, mayHold and setsFinal mirror the entry's declaration.
	passOnCap, mayHold, setsFinal bool
	// fails is the entry's consecutive failure count.
	fails int
	// stopped reports that an earlier entry already stopped the list.
	stopped bool
}

// gateEntrySpecProblem returns what is wrong with an entry's declaration, or "" for a valid one.
func gateEntrySpecProblem(f gateEntryFacts) string {
	if f.setsFinal && !f.passOnCap && !f.mayHold {
		return "sets Final but is not pass_on_cap"
	}
	return ""
}

// gateEntryStateBefore returns the state of an entry that is settled without running its closure.
// It reports false when the closure has to run.
func gateEntryStateBefore(f gateEntryFacts) (GateEntryState, bool) {
	switch {
	case f.attempts <= 0:
		return GateEntryOff, true
	case f.stopped:
		return GateEntryNotReached, true
	case f.passOnCap && f.fails >= f.attempts:
		return GateEntryLetThrough, true
	}
	return "", false
}

// gateResultState returns the state a closure's result gives its entry.
// A result that breaks the gate contract returns no state and the problem's text.
func gateResultState(f gateEntryFacts, result GateResult) (GateEntryState, string) {
	switch {
	case result.Pending && !f.passOnCap && !f.mayHold:
		return "", "returned pending but is not pass_on_cap"
	case result.Pending && result.Terminal:
		return "", "returned a terminal pending result"
	case result.Pending:
		return GateEntryWaiting, ""
	case result.Passed && result.Terminal:
		return "", "returned a terminal passed result"
	case result.Passed:
		return GateEntryPassed, ""
	case result.Terminal && f.passOnCap:
		return "", "returned a terminal result but is pass_on_cap"
	}
	return GateEntryFailed, ""
}

// gateRecheckDueAt reports whether a new gate evaluation is due at now, the previous one having run at last.
// A zero last, meaning no evaluation yet, is always due.
func gateRecheckDueAt(last, now time.Time) bool {
	return last.IsZero() || now.Sub(last) >= gateRecheckEvery
}
