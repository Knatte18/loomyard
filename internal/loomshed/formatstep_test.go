// formatstep_test.go covers the format step's wrappers: which verdicts of a row run the step, and the notes it posts.

package loomshed_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// producerFunc is a ShedProducer that answers with its function.
type producerFunc func() (shedengine.Outcome, error)

func (f producerFunc) Call(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	outcome, err := f()
	return outcome, shedengine.OutputPointer{}, err
}

// verdict is a ShedProducer that answers every call with one outcome and pointer.
type verdict struct {
	outcome shedengine.Outcome
	pointer shedengine.OutputPointer
}

func (v verdict) Call(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return v.outcome, v.pointer, nil
}

func TestWithFormatStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const posted = "Row: the format step left work undone: python: ruff exited 1: bad input; a.go does not parse"
	handedOn := shedengine.OutputPointer{BudgetExempt: true}
	tests := []struct {
		name  string
		wrap  func(shedengine.ShedProducer, string, func() (string, error), func(context.Context, string) ([]string, error), func(string) error) shedengine.ShedProducer
		inner verdict
		// wantFormats says whether the verdict runs the step.
		wantFormats bool
	}{
		{"DoneRow_Formats", loomshed.WithFormatStepOnDone, verdict{outcome: shedengine.Done}, true},
		{"StuckRow_FormatsNothing", loomshed.WithFormatStepOnDone, verdict{outcome: shedengine.Stuck}, false},
		{"StuckRowOnAWait_FormatsNothing", loomshed.WithFormatStepOnDone, verdict{shedengine.Stuck, handedOn}, false},
		{"FixHandedOn_Formats", loomshed.WithFormatStepOnFix, verdict{shedengine.Stuck, handedOn}, true},
		{"FixWhoseGatesFailed_FormatsNothing", loomshed.WithFormatStepOnFix, verdict{outcome: shedengine.Stuck}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var bases, lines []string
			format := func(_ context.Context, base string) ([]string, error) {
				bases = append(bases, base)
				return []string{"python: ruff exited 1: bad\ninput", "a.go does not parse"}, errors.New("commit failed")
			}
			notify := func(line string) error { lines = append(lines, line); return nil }
			producer := tt.wrap(tt.inner, "Row", func() (string, error) { return "base", nil }, format, notify)

			// The second call returns the same notes, which are posted once.
			for range 2 {
				outcome, pointer, err := producer.Call(context.Background())
				if err != nil || outcome != tt.inner.outcome || pointer.BudgetExempt != tt.inner.pointer.BudgetExempt {
					t.Errorf("Call() = (%q, %+v, %v); want the row's own verdict %+v", outcome, pointer, err, tt.inner)
				}
			}

			var wantBases, wantLines []string
			if tt.wantFormats {
				wantBases, wantLines = []string{"base", "base"}, []string{posted}
			}
			if !slices.Equal(bases, wantBases) {
				t.Errorf("format ran over %q; want %q", bases, wantBases)
			}
			if !slices.Equal(lines, wantLines) {
				t.Errorf("posted %q; want %q", lines, wantLines)
			}
		})
	}
}
