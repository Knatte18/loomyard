// verdict.go declares Verdict, the one weighing of what a verify result says about the code.

package verifytree

// Verdict is what a verify result says about the code.
type Verdict int

const (
	// VerdictPassed is a command that passed, now or in the recorded pass that stands for it.
	VerdictPassed Verdict = iota
	// VerdictDirty is a worktree with uncommitted changes, over which nothing ran.
	VerdictDirty
	// VerdictUnjudged is a failed command that judged no code, for the reason Result.Cause gives.
	VerdictUnjudged
	// VerdictBudgetOnly is a failed command whose only failures are test packages over a budget.
	VerdictBudgetOnly
	// VerdictTimedOut is a failed command in which a tier or a build outlived its timeout.
	VerdictTimedOut
	// VerdictNoExit is a command with no exit code of its own: its shell did not start, or a signal ended it.
	VerdictNoExit
	// VerdictFailed is any other failed command.
	VerdictFailed
)

// Verdict weighs the result's cause, budget findings, time limit and exit code, and returns the first that applies.
// Findings and a timeout can stand together.
// Such a result is budget-only, so a caller that words a timeout reads TimedOut first.
func (r Result) Verdict() Verdict {
	switch {
	case r.Status == StatusPassed || r.Status == StatusSkipped:
		return VerdictPassed
	case r.Status == StatusDirty:
		return VerdictDirty
	case r.Cause != "":
		return VerdictUnjudged
	case r.BudgetOnly():
		return VerdictBudgetOnly
	case r.TimedOut:
		return VerdictTimedOut
	case r.ExitCode < 0:
		return VerdictNoExit
	}
	return VerdictFailed
}
