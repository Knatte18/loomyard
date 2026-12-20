// steprules.go decides what a step does with the verdict a producer call returned.

package shedengine

// outcomeFacts is what a step holds once its producer call returns.
type outcomeFacts struct {
	// callFailed is true when the call returned an error.
	callFailed bool
	// cancelled is true when the call returned an error and the context was cancelled then.
	cancelled bool
	outcome   Outcome
	// reroute, halt, budgetExempt and generationStart are the marks of the verdict's pointer.
	reroute         bool
	halt            bool
	budgetExempt    bool
	generationStart bool
	// onStuck, onDone and onReroute are the routes of the row that ran.
	onStuck   string
	onDone    string
	onReroute string
	// stuckCount is the number of Stucks counted in the row's current episode before this verdict.
	stuckCount int
	// budget is the row's bounce budget.
	budget int
	// reroutes is the number of reroutes the row has spent of its allowance before this verdict.
	reroutes int
}

// outcomeArm names the one set of effects a step runs for a verdict.
type outcomeArm int

// The arms of a step's verdict.
const (
	armCancelledPause outcomeArm = iota
	armFailedCall
	// armRerouteUnwired is a reroute verdict from a row with no reroute route.
	armRerouteUnwired
	armReroute
	armRerouteCapped
	// armHalt is a Stuck that blocks the run at its own row.
	armHalt
	armBudgetHalt
	armRoutedStuck
	armAwaiting
	// armTerminalDone is a Done that finishes the run.
	armTerminalDone
	armRoutedDone
	armYield
	armUnrecognised
)

// decideOutcome returns the arm a step runs for facts.
// A failed call wins over any outcome, and a halt wins over both routes of a Stuck.
func decideOutcome(facts outcomeFacts) outcomeArm {
	switch {
	case facts.cancelled:
		return armCancelledPause
	case facts.callFailed:
		return armFailedCall
	case facts.outcome == Stuck && facts.reroute && !facts.halt:
		switch {
		case facts.onReroute == "":
			return armRerouteUnwired
		case facts.reroutes < rerouteCap:
			return armReroute
		}
		return armRerouteCapped
	case facts.outcome == Stuck:
		switch {
		case facts.halt || facts.onStuck == "":
			return armHalt
		// An exempt Stuck skips the budget comparison.
		// Comparing would block the first exempt one, since the count already reads N after N counted Stucks.
		// A generation-start Stuck is counted but never halts: it opens a new episode whose count reads 1.
		// The boundary is exact: a budget of three performs three bounce-backs and blocks on the fourth Stuck.
		case !facts.budgetExempt && !facts.generationStart && facts.stuckCount >= facts.budget:
			return armBudgetHalt
		}
		return armRoutedStuck
	case facts.outcome == Awaiting:
		return armAwaiting
	case facts.outcome == Done:
		if facts.onDone == "" {
			return armTerminalDone
		}
		return armRoutedDone
	case facts.outcome == Yield:
		return armYield
	}
	return armUnrecognised
}
