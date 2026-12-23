// finalize_land_test.go covers Finalize's land check against a scripted blocker seam.

package landingshed

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFinalize_LandCheck pins that a beam's landing halts while a member or a forked pair remains under it.
// A parent already holding the beam's work lands past them.
func TestFinalize_LandCheck(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, tt := range []struct {
		name     string
		blockers []LandBlocker
		readErr  error
		holds    bool
		// wantInReason names what the halting reason must carry; empty wants the beam to land.
		wantInReason []string
	}{
		{
			name:         "a member with a pair halts",
			blockers:     []LandBlocker{{Slug: "m1", HasPair: true}},
			wantInReason: []string{"m1", "`lym batten cancel m1 --remove`"},
		},
		{
			name:         "a forked pair halts",
			blockers:     []LandBlocker{{Slug: "c1", Pair: true}},
			wantInReason: []string{"the pair c1", "`lym batten cancel c1 --remove`"},
		},
		{
			name:         "a failed read halts",
			readErr:      errors.New("board unreadable"),
			wantInReason: []string{"board unreadable"},
		},
		{
			name:     "a parent already holding the work lands",
			blockers: []LandBlocker{{Slug: "m1", HasPair: true}},
			holds:    true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newTestDeps(t)
			deps.Slug = "beam-x"
			deps.ParentWorktree = "base"
			deps.LandBlockers = func() ([]LandBlocker, error) { return tt.blockers, tt.readErr }
			deps.ParentHoldsTaskWork = func() (bool, error) { return tt.holds, nil }
			deps.Reconcile = func() (fabriclayout.OriginReport, error) { return fabriclayout.OriginReport{}, nil }
			merger := &recordingParentMerger{results: []mergeCallResult{{result: fabriclayout.MergeResult{Committed: true}}}}
			fz := &Finalize{deps: deps, resolver: &recordingResolver{result: resolved(false)}, parentOpener: func() (parentMerger, error) { return merger, nil }}

			if len(tt.wantInReason) == 0 {
				shedfake.RequireOutcome(t, fz, shedengine.Done)
				if len(merger.calls) != 1 {
					t.Errorf("parent-side merge calls = %d; want 1", len(merger.calls))
				}
				return
			}
			ptr := shedfake.RequireOutcome(t, fz, shedengine.Stuck)
			reason := requireFinalizeReason(t, ptr)
			if !ptr.Halt || !strings.HasPrefix(reason, LandHaltPrefix) {
				t.Errorf("Halt = %v, reason = %q; want a halt opening with %q", ptr.Halt, reason, LandHaltPrefix)
			}
			for _, want := range tt.wantInReason {
				if !strings.Contains(reason, want) {
					t.Errorf("reason = %q; want it to carry %q", reason, want)
				}
			}
			if len(merger.calls) != 0 {
				t.Errorf("parent-side merge calls = %d; want 0", len(merger.calls))
			}
		})
	}
}
