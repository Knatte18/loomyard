// parentmerge_test.go covers the parent tip choice, the branch point rule and the aligned-tip write.
// The merge record tests run over a temp directory.

package landingshed_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestBranchPoint pins that a merge record's merged tip wins over the merge base.
// It also pins that no record and an undecodable one read the merge base, whose own error is returned.
func TestBranchPoint(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	errBase := errors.New("no merge base")
	tests := []struct {
		name   string
		record *landingshed.MergeRecord
		// raw is written as the record's content when set.
		raw     string
		base    string
		baseErr error
		want    string
		wantErr error
	}{
		{name: "NoRecordReadsTheMergeBase", base: "base", want: "base"},
		{name: "ARecordWithAMergedTipWins", record: &landingshed.MergeRecord{MergedTip: "tip"}, base: "base", want: "tip"},
		{name: "ARecordWithNoMergedTipReadsTheMergeBase", record: &landingshed.MergeRecord{}, base: "base", want: "base"},
		{name: "AnUndecodableRecordReadsTheMergeBase", raw: "merged_tip: [", base: "base", want: "base"},
		{name: "TheMergeBaseErrorIsReturned", baseErr: errBase, wantErr: errBase},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "merge-record.yaml")
			if tt.record != nil {
				if err := landingshed.WriteMergeRecord(path, *tt.record); err != nil {
					t.Fatal(err)
				}
			}
			if tt.raw != "" {
				if err := os.WriteFile(path, []byte(tt.raw), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := landingshed.BranchPoint(path, func() (string, error) { return tt.base, tt.baseErr })
			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("BranchPoint() = %q, %v; want %q, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

// TestHeadAheadWording pins how the refusal groups the commits a task head holds and the parent's upstream tip lacks.
// A commit the local parent lacks is the task branch's own.
// One it holds is an owed landing only with an owed way forward.
func TestHeadAheadWording(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		base   = "the task head is not an ancestor of the parent's upstream tip tip1, so the parent cannot be merged in without a merge of the task's own work"
		resume = `then run "lym loom resume" in the task worktree`
		own    = "; the task branch task holds a1 first; a2 second, which parent branch main lacks; way forward: move them off the task branch, keeping them on another branch, " + resume
		owed   = "; the task forked from the owed landing b1 third, which parent branch main holds and its upstream lacks; way forward: run the recorded step, " + resume
		other  = "; parent branch main holds b1 third, which its upstream lacks; way forward: push those commits of parent branch main to its upstream, or move them off it, " + resume
	)
	ownCommits := []landingshed.AheadCommit{{Line: "a1 first"}, {Line: "a2 second"}}
	parentCommit := landingshed.AheadCommit{Line: "b1 third", InParent: true}
	tests := []struct {
		name           string
		commits        []landingshed.AheadCommit
		owedWayForward string
		want           string
	}{
		{"CommitsOfTheTaskBranchAlone", ownCommits, "", base + own},
		{"AParentCommitWithNoOwedLandingIsItsOwnKind", []landingshed.AheadCommit{parentCommit}, "", base + other},
		{"AParentCommitUnderAnOwedLandingNamesItsWayForward", []landingshed.AheadCommit{parentCommit}, "run the recorded step", base + owed},
		{"OwnCommitsOverAParentCommitNameBothKinds", append(append([]landingshed.AheadCommit{}, ownCommits...), parentCommit), "", base + own + other},
		{"OwnCommitsOverAnOwedLandingNameBothKinds", append(append([]landingshed.AheadCommit{}, ownCommits...), parentCommit), "run the recorded step", base + own + owed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingshed.HeadAheadWording("task", "main", "tip1", tt.commits, tt.owedWayForward); got != tt.want {
				t.Errorf("HeadAheadWording() = %q; want %q", got, tt.want)
			}
		})
	}
}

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
			name:      "a parent behind its upstream merges the upstream tip with no lock",
			tips:      fabriclayout.ParentTips{Local: "p1", Upstream: "u2", Relation: fabriclayout.ParentBehind},
			wantTip:   "u2",
			wantReads: []tipRead{{fetch: true}},
		},
		{
			name:      "a local parent ahead of its upstream merges the upstream tip, never the local-only commit",
			tips:      fabriclayout.ParentTips{Local: "p2", Upstream: "p1", Relation: fabriclayout.ParentAhead},
			wantTip:   "p1",
			wantReads: []tipRead{{fetch: true}},
		},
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

// TestSetAlignedTip pins that the aligned tip is set with every other field kept, and that an absent record is refused.
func TestSetAlignedTip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	path := filepath.Join(t.TempDir(), "merge-record.yaml")
	if err := landingshed.SetAlignedTip(path, "tip"); err == nil {
		t.Errorf("SetAlignedTip() with no record = nil; want an error")
	}
	if err := landingshed.WriteMergeRecord(path, landingshed.MergeRecord{ParentBranch: "main", MergedTip: "tip"}); err != nil {
		t.Fatal(err)
	}
	if err := landingshed.SetAlignedTip(path, "tip"); err != nil {
		t.Fatalf("SetAlignedTip() = %v; want nil", err)
	}
	got, found, err := landingshed.ReadMergeRecord(path)
	want := landingshed.MergeRecord{ParentBranch: "main", MergedTip: "tip", AlignedTip: "tip"}
	if err != nil || !found || got.ParentBranch != want.ParentBranch || got.MergedTip != want.MergedTip || got.AlignedTip != want.AlignedTip {
		t.Errorf("ReadMergeRecord() = %+v, %v, %v; want %+v", got, found, err, want)
	}
}
