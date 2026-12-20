// report_test.go is the one table over Compute, running the rows of every concern of the convergence report.

package reportengine

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// computeCase is one row over Compute: its name, its options and its world.
type computeCase struct {
	name string
	opts Options
	// world builds the row's world and returns the row's check over the report computed from it.
	world func(w *world) func(t *testing.T, report Report)
}

func TestCompute(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := slices.Concat(repairCases(), fullRunCases(), wakeCases(), weekCases(), selectionCases(), landingCases())
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			check := tt.world(w)

			report, err := Compute(w.sources(), tt.opts)
			if err != nil {
				t.Fatalf("Compute error = %v", err)
			}
			check(t, report)
		})
	}
}
