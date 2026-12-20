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

// RunPlanOf returns the shared machinery's view of g.
func RunPlanOf(g Geometry) runplan.Geometry { return g.runPlan() }
