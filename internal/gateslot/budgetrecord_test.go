// budgetrecord_test.go covers the rendering of a cost finding's rises.

package gateslot_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRisesText(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	gitCalls := gateslot.CostRise{Measure: "git calls", Baseline: 30, Measured: 40, Allowed: 36}
	// A CPU time of 3.46 past the 3.45 that a factor of 1.5 allows over a baseline of 2.3: at one decimal both read 3.5.
	cpu := gateslot.CostRise{Measure: "CPU seconds", Baseline: 2.3, Measured: 3.46, Allowed: 3.45}
	tests := []struct {
		name  string
		rises []gateslot.CostRise
		want  string
	}{
		{"whole figures render without a fraction", []gateslot.CostRise{gitCalls}, "git calls 40, 4 past the 36 a baseline of 30 allows"},
		{
			"a rise that reads equal to its allowance at one decimal renders with the decimals that tell them apart",
			[]gateslot.CostRise{cpu}, "CPU seconds 3.46, 0.01 past the 3.45 a baseline of 2.30 allows",
		},
		{
			"a whole count beside a fractional allowance keeps the count whole",
			[]gateslot.CostRise{{Measure: "processes", Baseline: 31, Measured: 40, Allowed: 37.2}}, "processes 40, 2.8 past the 37.2 a baseline of 31 allows",
		},
		{
			"a small fractional baseline keeps the decimals that stop it reading as zero",
			[]gateslot.CostRise{{Measure: "CPU seconds", Baseline: 0.03, Allowed: 1.03, Measured: 1.5}},
			"CPU seconds 1.50, 0.47 past the 1.03 a baseline of 0.03 allows",
		},
		{
			"two rises join by a comma, each with its own decimals",
			[]gateslot.CostRise{gitCalls, cpu},
			"git calls 40, 4 past the 36 a baseline of 30 allows, CPU seconds 3.46, 0.01 past the 3.45 a baseline of 2.30 allows",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gateslot.RisesText(tt.rises); got != tt.want {
				t.Errorf("RisesText(%+v) = %q; want %q", tt.rises, got, tt.want)
			}
		})
	}
}
