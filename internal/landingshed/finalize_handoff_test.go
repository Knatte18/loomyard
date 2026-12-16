// finalize_handoff_test.go covers what a landed run writes outside the parent branch.

package landingshed

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFinalize_AppliesLocalPatternBeforeTheHandOff pins that a landing writes the declared local PATTERN changes.
// It does so after the parent-side merge and before the landing is recorded.
// A failed write keeps the landing Done and reaches the orchestrator as one line with a way forward.
func TestFinalize_AppliesLocalPatternBeforeTheHandOff(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		applyErr   error
		wantNotice []string
	}{
		{"Applied", nil, nil},
		{"Failed", errors.New("the store\nis locked"), []string{"the store is locked", "lym heddle set"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var order, notices []string
			deps := newTestDeps(t)
			deps.ApplyLocalPattern = func() error { order = append(order, "pattern"); return tt.applyErr }
			deps.LandLocally = func(string) error { order = append(order, "land"); return nil }
			deps.Notify = func(line string) error { notices = append(notices, line); return nil }
			merger := &recordingParentMerger{results: []mergeCallResult{{result: fabriclayout.MergeResult{Committed: true}}}, order: &order, headSHA: "landed1"}
			fz := &Finalize{deps: deps, resolver: &recordingResolver{result: mergeresolve.Result{Outcome: mergeresolve.OutcomeResolved}}, guard: newParentGuard(deps), parentOpener: func() (parentMerger, error) { return merger, nil }}

			shedfake.RequireOutcome(t, fz, shedengine.Done)
			if got, want := strings.Join(order, ","), "merge,pattern,land"; got != want {
				t.Errorf("call order = %q; want %q", got, want)
			}
			if len(tt.wantNotice) == 0 {
				if len(notices) != 0 {
					t.Errorf("notices = %q; want none", notices)
				}
				return
			}
			if len(notices) != 1 {
				t.Fatalf("notices = %q; want one", notices)
			}
			for _, want := range tt.wantNotice {
				if !strings.Contains(notices[0], want) {
					t.Errorf("notice = %q; want it to contain %q", notices[0], want)
				}
			}
		})
	}
}
