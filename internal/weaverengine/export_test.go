// export_test.go exposes the package's unexported values to its external tests.

package weaverengine

import (
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// RunVerify runs one evaluation of the plan-level verify over a fresh run state.
func RunVerify(deps RunDeps) (passed, halts bool, findings string, err error) {
	var spans []shuttleengine.GateSpan
	out, err := runVerify(deps, &State{}, 1, &spans)
	return out.Passed, out.Halts, out.Findings, err
}

// BatchGate returns the batch gate of the attempt whose report is at reportPath.
// It runs call in place of the hub's gate call.
// end judges an attempt whose strand is done and whose batch gate last returned last.
// It returns the verdict kind and the parent's step.
func BatchGate(deps RunDeps, call, reportPath string) (gate shuttleengine.Gate, end func(last shuttleengine.GateResult) (kind, need string)) {
	unmerged := &unmergedParent{}
	end = func(last shuttleengine.GateResult) (string, string) {
		state := shuttleengine.GateEntryFailed
		if last.Passed {
			state = shuttleengine.GateEntryPassed
		}
		outcome := &shuttleengine.GateOutcome{Passed: last.Passed, Findings: last.Findings, Entries: []shuttleengine.GateEntryOutcome{{Name: batchGateName, State: state}}}
		verdict := classifyAttempt(shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: outcome}, nil, reportPath, "", unmerged.note)
		return verdict.Kind, verdict.Need
	}
	return batchGateClosure(deps, batchGateName, call, reportPath, unmerged), end
}

// RunPlanOf returns the shared machinery's view of g.
func RunPlanOf(g Geometry) runplan.Geometry { return g.runPlan() }
