// parentmerge_test.go covers which tip of the parent branch a merge takes.

package landingshed_test

import (
	"context"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// tipRead is one ReadParentTips call: whether it fetched and whether the run held the parent lock during it.
type tipRead struct {
	fetch    bool
	lockHeld bool
}

// TestParentMergeTip pins which parent tip a merge takes for each relation of the parent to its upstream.
// It also pins when the parent lock is held: for the local-tip read alone, and released afterwards.
func TestParentMergeTip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name        string
		tips        fabriclayout.ParentTips
		pushSkipped bool
		// owedAhead wires the read of owed landings to answer that the parent is ahead by them alone.
		owedAhead bool
		wantTip   string
		wantReads []tipRead
	}{
		{
			name:      "a local parent ahead by owed landing tips alone still merges the upstream tip",
			tips:      fabriclayout.ParentTips{Local: "p2", Upstream: "p1", Relation: fabriclayout.ParentAhead},
			owedAhead: true,
			wantTip:   "p1",
			wantReads: []tipRead{{fetch: true}},
		},
		{
			name:      "a diverged local parent merges the upstream tip",
			tips:      fabriclayout.ParentTips{Local: "p2", Upstream: "u2", Relation: fabriclayout.ParentDiverged},
			wantTip:   "u2",
			wantReads: []tipRead{{fetch: true}},
		},
		{
			name:        "the push skip holds the lock for the local-tip read only",
			tips:        fabriclayout.ParentTips{Local: "p1", Upstream: "u2", Relation: fabriclayout.ParentBehind},
			pushSkipped: true,
			wantTip:     "p1",
			wantReads:   []tipRead{{fetch: false, lockHeld: true}},
		},
		{
			name:      "no upstream holds the lock for the local-tip read only",
			tips:      fabriclayout.ParentTips{Local: "p1", Relation: fabriclayout.ParentNoUpstream},
			wantTip:   "p1",
			wantReads: []tipRead{{fetch: true}, {fetch: false, lockHeld: true}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := landingshed.NewTestDeps(t)
			deps.PushSkipped = tt.pushSkipped
			if tt.owedAhead {
				deps.ParentAheadByOwed = func() (bool, error) { return true, nil }
			}
			var reads []tipRead
			deps.ReadParentTips = func(fetch bool) (fabriclayout.ParentTips, error) {
				_, held, _ := deps.Lock.Store.Read("main")
				reads = append(reads, tipRead{fetch: fetch, lockHeld: held})
				return tt.tips, nil
			}

			tip, reason, err := landingshed.ParentMergeTip(context.Background(), deps, "Finalize")

			if err != nil || reason != "" || tip != tt.wantTip {
				t.Errorf("ParentMergeTip() = %q, %q, %v; want %q, no reason, nil", tip, reason, err, tt.wantTip)
			}
			if !slices.Equal(reads, tt.wantReads) {
				t.Errorf("ReadParentTips calls = %+v; want %+v", reads, tt.wantReads)
			}
			if _, held, _ := deps.Lock.Store.Read("main"); held {
				t.Error("the parent lock outlived the tip choice")
			}
		})
	}
}
