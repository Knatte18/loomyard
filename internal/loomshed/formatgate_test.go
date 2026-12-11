// formatgate_test.go covers the format step's wrappers: when each runs the step, and the notes each posts.

package loomshed_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// producerFunc is a ShedProducer that answers with its function.
type producerFunc func() (shedengine.Outcome, error)

func (f producerFunc) Call(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	outcome, err := f()
	return outcome, shedengine.OutputPointer{}, err
}

func TestWithFormatStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	mergeBase := func() (string, error) { return "base", nil }
	const posted = "Row: the format step left files unformatted: python: ruff exited 1: bad input; a.go does not parse"
	tests := []struct {
		name    string
		outcome shedengine.Outcome
		// wantBases are the bases the step is run over, one per run.
		wantBases []string
		wantLines []string
	}{
		{"DoneRowFormatsAndPostsTheNotesAsOneLine", shedengine.Done, []string{"base"}, []string{posted}},
		{"StuckRowFormatsNothing", shedengine.Stuck, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var bases, lines []string
			format := func(base string) ([]string, error) {
				bases = append(bases, base)
				return []string{"python: ruff exited 1: bad\ninput", "a.go does not parse"}, errors.New("commit failed")
			}
			notify := func(line string) error { lines = append(lines, line); return nil }
			inner := producerFunc(func() (shedengine.Outcome, error) { return tt.outcome, nil })

			outcome, _, err := loomshed.WithFormatStepOnDone(inner, "Row", mergeBase, format, notify).Call(context.Background())

			if err != nil || outcome != tt.outcome {
				t.Errorf("Call() = (%q, %v); want (%q, nil)", outcome, err, tt.outcome)
			}
			if !slices.Equal(bases, tt.wantBases) {
				t.Errorf("format ran over %q; want %q", bases, tt.wantBases)
			}
			if !slices.Equal(lines, tt.wantLines) {
				t.Errorf("posted %q; want %q", lines, tt.wantLines)
			}
		})
	}

	t.Run("AGateReachedAgainWithTheSameNotes_PostsThemOnce", func(t *testing.T) {
		t.Parallel()
		var lines []string
		format := func(string) ([]string, error) { return []string{"a.go does not parse"}, nil }
		notify := func(line string) error { lines = append(lines, line); return nil }
		pass := func() (shuttleengine.GateResult, error) { return shuttleengine.GateResult{Passed: true}, nil }
		gate := loomshed.WithFormatStep(pass, "Row gate", mergeBase, format, notify)

		for range 2 {
			if result, err := gate(); err != nil || !result.Passed {
				t.Fatalf("gate() = (%+v, %v); want a pass", result, err)
			}
		}

		if want := []string{"Row gate: the format step left files unformatted: a.go does not parse"}; !slices.Equal(lines, want) {
			t.Errorf("posted %q; want %q", lines, want)
		}
	})
}
