// redfirstrules.go decides whether an entry needs the red-first check, and what a red-first run means for its gate.

package loomshed

import (
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// redFirstExemptFacts is what one exemption check has read so far.
// The zero value is an entry without the bug label.
type redFirstExemptFacts struct {
	// bugLabel is true when the entry's labels hold the bug label.
	bugLabel bool
	// recordLifts is true when an added entry of the decision record lifts the check.
	// It counts only once recordRead is true.
	recordRead, recordLifts bool
	// hasMergeBase is true when a merge-base reader is wired.
	hasMergeBase bool
	// proseOnly is true when the diff from the merge base changes only prose, and counts only once diffRead is true.
	diffRead, proseOnly bool
}

// redFirstExemptStep is the next read or the ending of an exemption check.
type redFirstExemptStep int

// The steps of an exemption check.
const (
	// redFirstExemptNoBugLabel ends the check as exempt, since the entry is not labelled a bug.
	redFirstExemptNoBugLabel redFirstExemptStep = iota
	// redFirstReadRecord reads the decision record.
	redFirstReadRecord
	// redFirstExemptByRecord ends the check as exempt, since the record lifts it.
	redFirstExemptByRecord
	// redFirstNotExemptNoMergeBase ends the check as not exempt, since no merge base is wired.
	redFirstNotExemptNoMergeBase
	// redFirstReadDiff reads the diff from the merge base.
	redFirstReadDiff
	// redFirstExemptProseOnly ends the check as exempt, since the diff changes only prose.
	redFirstExemptProseOnly
	// redFirstNotExempt ends the check as not exempt.
	redFirstNotExempt
)

// decideRedFirstExempt returns the next step of an exemption check over facts.
func decideRedFirstExempt(facts redFirstExemptFacts) redFirstExemptStep {
	switch {
	case !facts.bugLabel:
		return redFirstExemptNoBugLabel
	case !facts.recordRead:
		return redFirstReadRecord
	case facts.recordLifts:
		return redFirstExemptByRecord
	case !facts.hasMergeBase:
		return redFirstNotExemptNoMergeBase
	case !facts.diffRead:
		return redFirstReadDiff
	case facts.proseOnly:
		return redFirstExemptProseOnly
	}
	return redFirstNotExempt
}

// redFirstRunFacts is what one red-first run reported.
type redFirstRunFacts struct {
	status   verifytree.Status
	exitCode int
	// timedOut is true when a tier of the run timed out.
	timedOut bool
	// unjudged is true when the run names a cause for judging no code and shows nothing beside it to mend:
	// no test package over a budget, no signal and no refusal of another step.
	// A refusal beside a refused config, a refused tent or a farm fault is not told apart from that cause's own,
	// so it does not count.
	unjudged bool
	// budgetOnly is true when the run's only failures are test packages over a budget.
	budgetOnly bool
	// shellUnstarted is true when the run's shell could not start.
	shellUnstarted bool
}

// redFirstRunFactsOf returns the facts that decide a red-first run's verdict, from res and the run's log.
func redFirstRunFactsOf(res verifytree.Result, log []byte) redFirstRunFacts {
	// A refused config, a refused tent and a farm fault print a refusal of their own beside their cause line.
	ownRefusal := res.Cause == gateslot.CauseConfigRefused || res.Cause == gateslot.CauseTentRefused || res.Cause == gateslot.CauseFarmFault
	refusalBeside := res.ExitCode == 1 && !ownRefusal && earlierRefusal(log) != ""
	return redFirstRunFacts{
		status: res.Status, exitCode: res.ExitCode, timedOut: res.TimedOut,
		// One run holds several test calls, so a cause may come from another one than what else failed.
		// A budget finding and a refusal need a change, and a signal may, so each keeps the run open.
		unjudged:   res.Verdict() == verifytree.VerdictUnjudged && res.BudgetFindings == "" && res.ExitCode >= 0 && !refusalBeside,
		budgetOnly: res.BudgetOnly() && res.Cause == "",
		// The detail of a result with a cause names that cause, never a start failure.
		shellUnstarted: res.ExitCode < 0 && res.Cause == "" && res.Detail != "",
	}
}

// redFirstRunVerdict is what a red-first run means for the gate.
type redFirstRunVerdict int

// The verdicts of a red-first run.
const (
	// redFirstRunPassed is a run that passed or was skipped.
	redFirstRunPassed redFirstRunVerdict = iota
	// redFirstRunDirty is a tree with uncommitted paths.
	redFirstRunDirty
	// redFirstRunCannotJudge is a run whose check cannot judge the tests, which passes.
	redFirstRunCannotJudge
	// redFirstRunTimedOut is a failed run that timed out.
	redFirstRunTimedOut
	// redFirstRunUnjudged is a failed run with a cause for judging no code and nothing beside it to mend.
	redFirstRunUnjudged
	// redFirstRunGreen is a diff whose tests all passed on the merge base.
	redFirstRunGreen
	// redFirstRunHold is a diff with no test, which only a new commit or the parent's record lifts.
	redFirstRunHold
	// redFirstRunBudgetOnly is a failed run whose only failures are test packages over a budget.
	redFirstRunBudgetOnly
	// redFirstRunNoExit is a run whose shell could not start.
	redFirstRunNoExit
	// redFirstRunSignalled is a run that a signal ended, so it has no exit code of its own.
	redFirstRunSignalled
	// redFirstRunOtherExit is a failed run with any other exit code.
	redFirstRunOtherExit
)

// decideRedFirstRun returns the verdict of a red-first run.
// A timeout or an unjudged run outranks its exit code.
func decideRedFirstRun(facts redFirstRunFacts) redFirstRunVerdict {
	switch facts.status {
	case verifytree.StatusPassed, verifytree.StatusSkipped:
		return redFirstRunPassed
	case verifytree.StatusDirty:
		return redFirstRunDirty
	}
	switch {
	case facts.timedOut:
		return redFirstRunTimedOut
	case facts.unjudged:
		return redFirstRunUnjudged
	case facts.exitCode == gateslot.RedFirstUnjudgedExit:
		return redFirstRunCannotJudge
	case facts.exitCode == gateslot.RedFirstGreenExit:
		return redFirstRunGreen
	case facts.exitCode == gateslot.RedFirstNoTestExit:
		return redFirstRunHold
	case facts.budgetOnly:
		return redFirstRunBudgetOnly
	case facts.shellUnstarted:
		return redFirstRunNoExit
	case facts.exitCode < 0:
		return redFirstRunSignalled
	}
	return redFirstRunOtherExit
}

// terminal reports whether it is known that no change to the code mends a run of this verdict.
func (v redFirstRunVerdict) terminal() bool {
	return v == redFirstRunUnjudged || v == redFirstRunNoExit
}
