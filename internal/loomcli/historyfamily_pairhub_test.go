// historyfamily_pairhub_test.go holds the git history reads family's test over a hub holding one pair.
// It reads the records commits that mark a config reconcile, and the task's code subject, merge base and branch commits.

package loomcli

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHistoryFamily_OverAPairHub drives the history reads that need one pair, in order, over one copy of the pair hub.
// The records commit read comes first, since the subjects steps commit to the records side too.
// The subjects steps follow the task across a merged parent tip, and the parent branch is rewound in that step.
// The steps share the hub in order, so none runs in parallel.
func TestHistoryFamily_OverAPairHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, pairHubShape)
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree() error = %v; want nil", err)
	}

	t.Run("RecordsCommitsSinceMarksOnlyAReconcileCommitOfConfigFiles", func(t *testing.T) { historyDriftStep(t, location) })
	t.Run("SubjectsFollowTheTaskAcrossAMergedParentTip", func(t *testing.T) { historySubjectsStep(t, hub, location) })
}

// historyDriftStep pins which records commits of location's pair read as the config reconcile's.
// A commit under the reconcile's subject that changes only config files does.
// One under that subject that changes another path does not, and neither does a config edit under another subject.
func historyDriftStep(t *testing.T, location *lymcwd.Location) {
	records := fabricengine.RecordsWorktree(location)
	since := gitkit.RevParse(t, records, "HEAD")
	reconcileSubject := hubreconcile.WorktreeCommitSubjectPrefix + "rev"
	gitkit.CommitFile(t, records, "_lym/config/beam.yaml", "reconciled\n", reconcileSubject)
	gitkit.CommitFile(t, records, "_lym/decision-record.md", "hand edit\n", reconcileSubject)
	gitkit.CommitFile(t, records, "_lym/config/drift.yaml", "edited\n", "edit the drift config")

	commits, err := recordsCommitsSince(location)(since)

	want := []driftengine.RecordsCommit{
		{Paths: []string{"_lym/config/drift.yaml"}},
		{Paths: []string{"_lym/decision-record.md"}},
		{Paths: []string{"_lym/config/beam.yaml"}, ConfigReconcile: true},
	}
	if err != nil || !reflect.DeepEqual(commits, want) {
		t.Errorf("recordsCommitsSince(%s) = %+v, %v; want %+v", since, commits, err, want)
	}
}

// historySubjectsStep pins what the task's code subject, merge base and commits follow, over hub's template pair.
// The pair merges a parent tip that the local parent branch has not reached, and the substeps then run in order over it.
// The code subject substep comes first, while no merge record exists.
// Commits of the run records, the run's scratch directory and the harness's own file leave the code subject unchanged.
// An untracked task file changes it, and a location with no recorded parent branch answers not found.
// The merge record, once it names the merged tip, takes the tip out of the code subject's diff.
// The merge base substep then starts from the absent record.
// While the local parent branch lags the tip the record names, the base is the merge base with that tip.
// When the record is absent or undecodable, the base is the merge base with the local parent branch.
// The branch commits substep lists the commits beyond the task's merge base and no other, so the merged tip is left out.
// Its scratch directory is the anchor's `.scratch`.
func historySubjectsStep(t *testing.T, hub *hubforge.Hub, location *lymcwd.Location) {
	const slug = hubforge.TemplatePairSlug
	forkPoint, mergedTip, parentFile := mergeUnreachedParentTip(t, hub, slug)
	recordPath := landingshed.MergeRecordPath(loomengine.LoomScratchDir(location))

	t.Run("CodeSubject", func(t *testing.T) {
		read := func(t *testing.T) shedadapters.Subject {
			t.Helper()
			subject, found, err := codeSubject(location, shedrun.SelfRunID)
			if err != nil || !found {
				t.Fatalf("codeSubject() = %+v, %v, %v; want a subject, found, nil", subject, found, err)
			}
			if subject.Kind != shedadapters.SubjectCode || subject.MergeBase == "" || subject.Head == "" || subject.FullHash == "" {
				t.Fatalf("codeSubject() = %+v; want a code subject carrying its merge base, head and full hash", subject)
			}
			return subject
		}
		before := read(t)

		// A status-like commit and a carry-over commit land on the records side, which no diff of the task's code holds.
		writeTestFile(t, loomengine.DiscussionDecisionRecord(location), "# Record\n\n## Decisions\n\nd.\n\n## Open risks\n\nnone yet.\n")
		if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), location, []string{loomengine.DiscussionDirRel()}, "discussion", fabricengine.EnvSyncOptions()); err != nil {
			t.Fatalf("commit discussion: %v", err)
		}
		entry := discussionparser.CarryOver{Segment: "Webster-Review", Round: 1, Closing: discussionparser.CarryOverConverged, ReviewPath: "r.md", FixerReportPath: "f.md"}
		if err := writeCarryOver(location, entry); err != nil {
			t.Fatalf("writeCarryOver() = %v; want nil", err)
		}
		if after := read(t); !sameCodeSubject(after, before) {
			t.Errorf("subject after commits of the run records = %+v; want the unchanged %+v", after, before)
		}

		// The harness's own file and a file under the run's scratch directory are exempt while untracked.
		writeTestFile(t, filepath.Join(location.WorktreePath(), ".scratch_task.json"), "{}\n")
		writeTestFile(t, filepath.Join(shedrun.ScratchDir(location, shedrun.SelfRunID), "note.txt"), "scratch\n")
		if after := read(t); !sameCodeSubject(after, before) {
			t.Errorf("subject after the harness file and a scratch file = %+v; want the unchanged %+v", after, before)
		}

		// An untracked file outside the exclusion set is part of the task's change.
		writeTestFile(t, filepath.Join(location.WorktreePath(), "task-notes.txt"), "a task file\n")
		if after := read(t); after.FullHash == before.FullHash {
			t.Errorf("subject after an untracked task file = %+v; want a changed full hash", after)
		}

		// A parent tip the task merged stays in the task's diff while the local parent branch has not reached it.
		// The merge record, once it names that tip, takes the tip out of the diff.
		if after := read(t); after.MergeBase != forkPoint || !bytes.Contains(after.Patch, []byte(parentFile)) {
			t.Errorf("subject without a merge record: merge base %q, patch holds the parent file = %v; want the local parent branch's merge base %q and the parent file in the patch", after.MergeBase, bytes.Contains(after.Patch, []byte(parentFile)), forkPoint)
		}
		writeMergeRecordNaming(t, location, mergedTip)
		if after := read(t); after.MergeBase != mergedTip || bytes.Contains(after.Patch, []byte(parentFile)) {
			t.Errorf("subject with a merge record: merge base %q, patch holds the parent file = %v; want the merged tip %q and no parent file in the patch", after.MergeBase, bytes.Contains(after.Patch, []byte(parentFile)), mergedTip)
		}

		// The prime worktree records no parent branch, so its code segments write no records.
		prime, err := lymcwd.ResolveWorktree(hub.PrimeWorktree())
		if err != nil {
			t.Fatalf("ResolveWorktree(prime) error = %v; want nil", err)
		}
		if subject, found, err := codeSubject(prime, shedrun.SelfRunID); err != nil || found {
			t.Errorf("codeSubject(prime) = %+v, %v, %v; want not found, nil", subject, found, err)
		}
	})

	t.Run("TaskMergeBase", func(t *testing.T) {
		// The code subject substep left a merge record; the rows begin with none.
		if err := os.Remove(recordPath); err != nil {
			t.Fatalf("remove the merge record the code subject step wrote: %v", err)
		}
		mergeBase := taskMergeBase(location)

		tests := []struct {
			name   string
			record func(t *testing.T)
			want   string
		}{
			{"no merge record", func(t *testing.T) {}, forkPoint},
			{"undecodable merge record", func(t *testing.T) {
				writeTestFile(t, recordPath, "merged_tip: [unclosed\n")
			}, forkPoint},
			{"merge record naming the merged tip", func(t *testing.T) {
				if err := os.Remove(recordPath); err != nil {
					t.Fatalf("remove the undecodable record: %v", err)
				}
				writeMergeRecordNaming(t, location, mergedTip)
			}, mergedTip},
		}
		// The rows share one pair and run in order: each row replaces the record the row before left.
		for _, tt := range tests {
			tt.record(t)
			if got, err := mergeBase(); err != nil || got != tt.want {
				t.Errorf("taskMergeBase() with %s = %q, %v; want %q, nil", tt.name, got, err, tt.want)
			}
		}
	})

	t.Run("DarnDepsBranchWork", func(t *testing.T) {
		// The merge base substep left the record naming the merged tip; it is written again so this one does not rely on that.
		writeMergeRecordNaming(t, location, mergedTip)
		sha := gitkit.CommitFile(t, hub.PairCodeWorktree(slug), "solver.txt", "branch table\n", "solver: add the branch table")

		deps := darnDeps(location, shedrun.SelfRunID, shedrun.RecipeDarn)

		// The three commits are the task's newest, the one before it and the merge; the parent's commit is not among them.
		newest := sha[:7] + " solver: add the branch table"
		got, err := deps.BranchCommits()
		if err != nil || len(got) != 3 || got[0] != newest ||
			!strings.HasSuffix(got[1], " task: work after the merge") || !strings.HasSuffix(got[2], " merge the parent tip") {
			t.Errorf("BranchCommits() = %q, %v; want %q, the task commit after the merge and the merge, nil", got, err, newest)
		}
		if want := filepath.Join(location.AnchorPath(), ".scratch"); deps.ScratchDir != want {
			t.Errorf("ScratchDir = %q; want %q", deps.ScratchDir, want)
		}
	})
}

// mergeUnreachedParentTip commits a file on the hub's parent branch and merges it into the slug pair's task branch.
// It then adds a task commit and rewinds the parent branch to the task's fork point.
// It returns the fork point, the merged tip and the file the parent brought.
// The local parent branch then lags the merged tip.
func mergeUnreachedParentTip(t *testing.T, hub *hubforge.Hub, slug string) (forkPoint, mergedTip, parentFile string) {
	t.Helper()
	worktree := hub.PairCodeWorktree(slug)
	prime := hub.PrimeWorktree()
	parentFile = "parent-progress.txt"
	forkPoint = gitkit.RevParse(t, worktree, "HEAD")
	mergedTip = gitkit.CommitFile(t, prime, parentFile, "parent progress\n", "parent: progress")
	gitkit.Git(t, worktree, "merge", "--no-ff", "-m", "merge the parent tip", mergedTip)
	gitkit.CommitFile(t, worktree, "task-after-merge.txt", "task work\n", "task: work after the merge")
	gitkit.Git(t, prime, "reset", "--hard", forkPoint)
	return forkPoint, mergedTip, parentFile
}

// writeMergeRecordNaming writes the merge record of the run at location.
// The record names mergedTip as the parent tip the task merged.
func writeMergeRecordNaming(t *testing.T, location *lymcwd.Location, mergedTip string) {
	t.Helper()
	recordPath := landingshed.MergeRecordPath(loomengine.LoomScratchDir(location))
	if err := landingshed.WriteMergeRecord(recordPath, landingshed.MergeRecord{MergedTip: mergedTip}); err != nil {
		t.Fatalf("WriteMergeRecord() = %v; want nil", err)
	}
}

// sameCodeSubject reports whether a and b carry the same merge base, head, full hash and patch-id.
func sameCodeSubject(a, b shedadapters.Subject) bool {
	return a.MergeBase == b.MergeBase && a.Head == b.Head && a.FullHash == b.FullHash && a.PatchID == b.PatchID
}
