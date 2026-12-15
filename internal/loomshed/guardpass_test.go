// guardpass_test.go covers the guard pass run once a row is Done: when it runs, the notice it posts, and its error.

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

func TestWithGuardPassOnDone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const notice = "Weave guard pass: the guard tests still fail after the guard pass's cold fixer; the row goes on, and Finalize's gate runs them again"
	passErr := errors.New("fixer record unwritable")
	tests := []struct {
		name    string
		outcome shedengine.Outcome
		left    bool
		passErr error
		// wantRuns is how many times the pass runs.
		wantRuns    int
		wantOutcome shedengine.Outcome
		wantErr     error
		wantLines   []string
	}{
		{name: "DoneRowWhoseGuardsPassPostsNothing", outcome: shedengine.Done, wantRuns: 1, wantOutcome: shedengine.Done},
		{name: "DoneRowWhoseGuardsStillFailPostsOneNoticeAndStaysDone", outcome: shedengine.Done, left: true, wantRuns: 1, wantOutcome: shedengine.Done, wantLines: []string{notice}},
		{name: "StuckRowRunsNoPass", outcome: shedengine.Stuck, wantOutcome: shedengine.Stuck},
		{name: "APassErrorIsTheCallsError", outcome: shedengine.Done, passErr: passErr, wantRuns: 1, wantErr: passErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runs := 0
			var lines []string
			pass := func() (shuttleengine.GateResult, error) {
				runs++
				return shuttleengine.GateResult{Passed: tt.passErr == nil}, tt.passErr
			}
			left := func() bool { return tt.left }
			notify := func(line string) error { lines = append(lines, line); return nil }
			inner := producerFunc(func() (shedengine.Outcome, error) { return tt.outcome, nil })

			outcome, _, err := loomshed.WithGuardPassOnDone(inner, "Weave guard pass", pass, left, notify).Call(context.Background())

			if !errors.Is(err, tt.wantErr) || outcome != tt.wantOutcome {
				t.Errorf("Call() = (%q, %v); want (%q, %v)", outcome, err, tt.wantOutcome, tt.wantErr)
			}
			if runs != tt.wantRuns {
				t.Errorf("the pass ran %d times; want %d", runs, tt.wantRuns)
			}
			if !slices.Equal(lines, tt.wantLines) {
				t.Errorf("posted %q; want %q", lines, tt.wantLines)
			}
		})
	}
}
