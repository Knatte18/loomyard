// redfirstrules_test.go tables the red-first gate's exemption steps and run verdicts.

package loomshed

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

func TestDecideRedFirstExempt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name  string
		facts redFirstExemptFacts
		want  redFirstExemptStep
	}{
		{"no bug label", redFirstExemptFacts{hasMergeBase: true}, redFirstExemptNoBugLabel},
		{"a record whose added entry lifts the check", redFirstExemptFacts{bugLabel: true, recordRead: true, recordLifts: true, hasMergeBase: true}, redFirstExemptByRecord},
		{"a record that lifts nothing with no merge base wired", redFirstExemptFacts{bugLabel: true, recordRead: true}, redFirstNotExemptNoMergeBase},
		{"a prose-only diff", redFirstExemptFacts{bugLabel: true, recordRead: true, hasMergeBase: true, diffRead: true, proseOnly: true}, redFirstExemptProseOnly},
		{"a diff with code", redFirstExemptFacts{bugLabel: true, recordRead: true, hasMergeBase: true, diffRead: true}, redFirstNotExempt},
	} {
		if got := decideRedFirstExempt(tt.facts); got != tt.want {
			t.Errorf("%s: decideRedFirstExempt(%+v) = %d; want %d", tt.name, tt.facts, got, tt.want)
		}
	}
}

func TestDecideRedFirstRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failed := func(exitCode int) redFirstRunFacts {
		return redFirstRunFacts{status: verifytree.StatusFailed, exitCode: exitCode}
	}
	timedOut := func(exitCode int) redFirstRunFacts {
		facts := failed(exitCode)
		facts.timedOut = true
		return facts
	}
	unjudged := func(exitCode int) redFirstRunFacts {
		facts := failed(exitCode)
		facts.unjudged = true
		return facts
	}
	for _, tt := range []struct {
		name         string
		facts        redFirstRunFacts
		want         redFirstRunVerdict
		wantTerminal bool
	}{
		{"passed", redFirstRunFacts{status: verifytree.StatusPassed}, redFirstRunPassed, false},
		{"skipped", redFirstRunFacts{status: verifytree.StatusSkipped}, redFirstRunPassed, false},
		{"dirty", redFirstRunFacts{status: verifytree.StatusDirty}, redFirstRunDirty, false},
		{"the unjudged exit", failed(5), redFirstRunCannotJudge, false},
		{"exit 3", failed(3), redFirstRunGreen, false},
		{"any other exit code", failed(9), redFirstRunOtherExit, false},
		{"a shell that could not start", redFirstRunFacts{status: verifytree.StatusFailed, exitCode: -1, shellUnstarted: true}, redFirstRunNoExit, true},
		{"a run that a signal ended", failed(-1), redFirstRunSignalled, false},
		{"a package over its budget alone", redFirstRunFacts{status: verifytree.StatusFailed, exitCode: 1, budgetOnly: true}, redFirstRunBudgetOnly, false},
		{"the no-test exit", failed(4), redFirstRunHold, false},
		{"the no-test exit after a timeout", timedOut(4), redFirstRunTimedOut, false},
		{"the unjudged exit after a timeout", timedOut(5), redFirstRunTimedOut, false},
		{"the no-test exit of an unjudged run", unjudged(4), redFirstRunUnjudged, true},
		{"the unjudged exit of an unjudged run", unjudged(5), redFirstRunUnjudged, true},
	} {
		got := decideRedFirstRun(tt.facts)
		if got != tt.want || got.terminal() != tt.wantTerminal {
			t.Errorf("%s: decideRedFirstRun(%+v) = %d, terminal %v; want %d, terminal %v", tt.name, tt.facts, got, got.terminal(), tt.want, tt.wantTerminal)
		}
	}
}
