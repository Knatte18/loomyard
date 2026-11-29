// mergelifecycle_integration_test.go checks, on a real hub, what the merge lifecycle flows read and leave behind.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMergeLifecycle_Snapshot(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// run drives one verb, checks the phases it read and the mutations it recorded, and returns its snapshot.
	run := func(t *testing.T, f *fabricengine.Fabric, verb string, paths []string, phase fabriccore.Phase, want ...fabriclayout.Mutation) fabriccore.Snapshot {
		t.Helper()
		snapshot, mutations, err := fabricengine.MergeLifecycleSnapshotForTest(f, verb, "", paths)
		if err != nil {
			t.Fatalf("%s error = %v", verb, err)
		}
		if wantPhases := []fabriccore.Phase{phase}; !slices.Equal(snapshot.Phases, wantPhases) {
			t.Errorf("%s phases = %v; want %v", verb, snapshot.Phases, wantPhases)
		}
		if got := mutations.Entries(); !slices.Equal(got, want) {
			t.Errorf("%s mutations = %+v; want %+v", verb, got, want)
		}
		return snapshot
	}
	// assertLockedRecord fails the test unless the record read under the lock names the conflicted merge.
	assertLockedRecord := func(t *testing.T, facts fabriccore.MergeFacts, start, source string) {
		t.Helper()
		record := facts.Locked.Record
		if !facts.Locked.RecordRead || record == nil || record.WarpStart != start || record.WarpSource != source || record.WarpOutcome != fabriccore.MergeOutcomeConflicted {
			t.Errorf("record under the lock: read %v, %+v; want a conflicted merge of %s from %s", facts.Locked.RecordRead, record, source, start)
		}
	}
	assertNoMerge := func(t *testing.T, f *fabricengine.Fabric, dir string) {
		t.Helper()
		if exists, err := fabricengine.MergeRecordExistsForTest(f); err != nil || exists {
			t.Errorf("MergeRecordExistsForTest() = (%v, %v); want (false, nil)", exists, err)
		}
		if mergeHeadPresentInCheckout(t, dir) {
			t.Error("MERGE_HEAD is still live; want no merge in the checkout")
		}
	}

	t.Run("StageAndContinue", func(t *testing.T) {
		t.Parallel()

		h, f, _, _, _, _ := newMergePairFixture(t, ".")
		warpDir := h.PrimeWorktree()
		gitkit.CommitFile(t, warpDir, "tracked.txt", "base\n", "seed tracked.txt")
		setupConflictingDivergence(t, warpDir, "feature", "conflict.txt")
		branchAtCurrentHEAD(t, h.PrimeRecords(), "feature-weft")
		res, err := f.MergeIn("feature")
		if err != nil {
			t.Fatalf("MergeIn(feature) error = %v", err)
		}
		refused, err := f.MergeContinue("")
		var guard *fabricengine.MergeGuardError
		if !errors.As(err, &guard) || !slices.Equal(refused.Conflicts, res.Conflicts) {
			t.Fatalf("MergeContinue() before staging = conflicts %v, error %v; want a *MergeGuardError listing %v", refused.Conflicts, err, res.Conflicts)
		}
		// The records side is no merge participant, so its untracked file is not listed.
		for path, content := range map[string]string{
			filepath.Join(warpDir, "conflict.txt"):           "resolved\n",
			filepath.Join(warpDir, "tracked.txt"):            "edited mid-merge\n",
			filepath.Join(warpDir, "created.txt"):            "new\n",
			filepath.Join(h.PrimeRecords(), "untracked.txt"): "records state\n",
		} {
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf("WriteFile(%s): %v", path, err)
			}
		}
		if untracked, err := f.MergeUntrackedFiles(); err != nil || !slices.Equal(untracked, []string{"created.txt"}) {
			t.Errorf("MergeUntrackedFiles() = %v, %v; want created.txt alone", untracked, err)
		}
		target := hubRelForTest(t, f, warpDir)

		run(t, f, fabriccore.MergeVerbStageResolved, res.Conflicts, fabriccore.PhasePreLock,
			fabriclayout.Mutation{Kind: fabriclayout.KindMergeResolvedStaged, Target: target})
		run(t, f, fabriccore.MergeVerbStageTracked, nil, fabriccore.PhasePreLock,
			fabriclayout.Mutation{Kind: fabriclayout.KindMergeTrackedStaged, Target: target})
		start := gitkit.RevParse(t, warpDir, "HEAD")
		source := gitkit.RevParse(t, warpDir, "feature")
		snapshot, mutations, err := fabricengine.MergeLifecycleSnapshotForTest(f, fabriccore.MergeVerbContinue, "", nil)
		if err != nil {
			t.Fatalf("continue error = %v", err)
		}
		if want := []fabriccore.Phase{fabriccore.PhaseUnderLock}; !slices.Equal(snapshot.Phases, want) {
			t.Errorf("continue phases = %v; want %v", snapshot.Phases, want)
		}
		want := []fabriclayout.Mutation{{Kind: fabriclayout.KindMergeCommitted, Target: target, Detail: gitkit.RevParse(t, warpDir, "HEAD")}}
		if got := mutations.Entries(); !slices.Equal(got, want) {
			t.Errorf("continue mutations = %+v; want %+v", got, want)
		}
		facts := snapshot.Merge
		assertLockedRecord(t, facts, start, source)
		if !facts.ConflictsRead || len(facts.CodeConflicts) != 0 || len(facts.RecordsConflicts) != 0 {
			t.Errorf("continue conflicts: read %v, code %v, records %v; want both read and empty", facts.ConflictsRead, facts.CodeConflicts, facts.RecordsConflicts)
		}
		if !facts.Recorded.MergeHeadsRead || !slices.Equal(facts.Recorded.MergeHeads, []string{source}) {
			t.Errorf("continue recorded-merge facts = %+v; want the one merge head %s", facts.Recorded, source)
		}
		if head := gitkit.RevParse(t, warpDir, "HEAD"); facts.Conclude.Head != start || facts.Concluded != head {
			t.Errorf("continue conclude facts: head %s, concluded %s; want %s and %s", facts.Conclude.Head, facts.Concluded, start, head)
		}
		assertNoMerge(t, f, warpDir)
		if got := strings.TrimSpace(gitkit.Git(t, warpDir, "show", "HEAD:tracked.txt")); got != "edited mid-merge" {
			t.Errorf("tracked.txt in the merge commit = %q; want the mid-merge edit", got)
		}
		if changed := gitkit.Git(t, warpDir, "diff", "--name-only", "HEAD~1", "HEAD"); strings.Contains(changed, "created.txt") {
			t.Errorf("merge commit diff = %q; want the untracked created.txt left out", changed)
		}
	})

	t.Run("Abort", func(t *testing.T) {
		t.Parallel()

		h, f, _, _, _, _ := newMergeLayerFixture(t, &conflictLayer)
		warpDir := h.PrimeWorktree()
		start := gitkit.RevParse(t, warpDir, "HEAD")
		if _, err := f.MergeIn("feature"); err != nil {
			t.Fatalf("MergeIn(feature) error = %v", err)
		}

		source := gitkit.RevParse(t, warpDir, "feature")

		snapshot := run(t, f, fabriccore.MergeVerbAbort, nil, fabriccore.PhaseUnderLock,
			fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeReset, Target: hubRelForTest(t, f, warpDir), Detail: start})

		facts := snapshot.Merge
		assertLockedRecord(t, facts, start, source)
		// The records side never moved, so the check for a landed conclude reads no head there.
		if facts.ConflictsRead || facts.Conclude.Head != start || facts.RecordsConclude.Head != "" {
			t.Errorf("abort facts: conflicts read %v, code head %q, records head %q; want unread, %s and none", facts.ConflictsRead, facts.Conclude.Head, facts.RecordsConclude.Head, start)
		}
		assertNoMerge(t, f, warpDir)
		if got := gitkit.RevParse(t, warpDir, "HEAD"); got != start {
			t.Errorf("HEAD after the abort = %s; want %s", got, start)
		}
	})
}
