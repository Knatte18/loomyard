// verbs.go — the rule of Defer: what it admits from the run's status, and the records it writes.

package driftengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// verifyRow is the row Drift-Verify runs at, one of the rows whose halts a deferral may settle.
const verifyRow = "Drift-Verify"

// VerbStatus is what a drift verb judges: the run status and the facts read beside it.
// The zero VerbStatus is a run with no current row, which every verb refuses.
type VerbStatus struct {
	Status      shedengine.Status
	CaptureHeld bool
}

// errNoScope is the refusal of a verb that needs a recorded scope.
var errNoScope = errors.New("drift: no scope is recorded yet; way forward: lym loom status shows the row the run is at")

// deferHaltRows are the rows past Drift-Await whose halts a deferral may settle,
// when the halt names `lym drift defer` or the baseline check fails:
// Drift-Expect, the writer rows, Drift-Verify and Drift-Recheck.
var deferHaltRows = []string{expectRow, darnWriteRow, weaveRow, verifyRow, recheckRow}

// Defer settles the baseline wait with no baseline taken, so the run goes on to code changes.
// It marks the scope as deferred and records when the wait was settled.
// The run must be blocked at Drift-Await, or at a capture halt on Drift-Baseline or Dependency-Await.
// It also settles a blocked halt on Drift-Expect, a writer row, Drift-Verify or Drift-Recheck,
// when the halt's reason opens with the defer halt prefix, optionally after the decision halt prefix.
// It also settles such a halt when the scope is neither off nor deferred and the baseline check fails.
// The capture lock must be free, because captures and checks hold it.
func Defer(d Deps, st VerbStatus) error {
	admitted, err := deferAdmitted(d, st)
	if err != nil {
		return err
	}
	if !admitted {
		return fmt.Errorf("drift defer refused: the run is at %s (%s), and defer settles only a blocked %s, a %s or %s capture halt, or a blocked %s halt whose reason names lym drift defer or whose baseline check fails; way forward: lym loom status shows the halt's own ways forward", orNone(st.Status.CurrentProducer), st.Status.State, captureRowAwait, captureRowBaseline, captureRowDependencyAwait, strings.Join(deferHaltRows, ", "))
	}
	if st.CaptureHeld {
		return errors.New("drift defer refused: a capture holds the capture lock; way forward: lym loom resume, whose row waits on a running capture, or, when a lym drift check or the drift gate holds it, wait for that check to finish, then run lym drift defer again")
	}
	records, err := ReadRecords(d)
	if err != nil {
		return err
	}
	if !records.ScopeFound {
		return errNoScope
	}
	return WriteRecords(d, func(scope *ScopeRecord, _ *JudgedRecord) error {
		scope.AwaitedAt, scope.Deferred = stamp(d.now()), true
		return nil
	})
}

// deferAdmitted reports whether a deferral settles the halt that st holds.
func deferAdmitted(d Deps, st VerbStatus) (bool, error) {
	row := st.Status.CurrentProducer
	if st.Status.State != shedengine.StateBlocked {
		return false, nil
	}
	switch {
	case row == captureRowAwait:
		return true, nil
	case isCaptureRow(row):
		return strings.HasPrefix(st.Status.Error, CaptureHaltPrefix), nil
	case !slices.Contains(deferHaltRows, row):
		return false, nil
	case strings.HasPrefix(strings.TrimPrefix(st.Status.Error, shedadapters.DecisionHaltPrefix), DeferHaltPrefix):
		return true, nil
	}
	records, err := ReadRecords(d)
	if err != nil {
		return false, err
	}
	if !records.ScopeFound || records.Scope.Scope == ScopeOff || records.Scope.Deferred {
		return false, nil
	}
	baseline, err := CheckBaseline(d)
	return baseline.Fault != "", err
}
