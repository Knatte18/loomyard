// historyfamily_pairhub_test.go holds the git history reads family's test over the pair hub.
// It reads the records commits that mark a config reconcile or a settle.
// It also reads the task's code subject, merge base, branch commits and changed paths.

package loomcli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHistoryFamily_OverAPairHub drives the history reads that need one pair, in order, over one copy of the pair hub.
// The records commit read comes first, since the subjects steps commit to the records side too.
// The steps share the hub in order, so none runs in parallel.
func TestHistoryFamily_OverAPairHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := copyHubTemplate(t, pairHubRegistration)
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree() error = %v; want nil", err)
	}

	t.Run("RecordsCommitsSinceMarksOnlyLymsOwnCommits", func(t *testing.T) { historyDriftStep(t, location) })
	t.Run("SubjectsFollowTheTaskAcrossAMergedParentTip", func(t *testing.T) { historySubjectsStep(t, hub, location) })
}

// historyDriftStep pins which records commits of location's pair read as lym's own.
// A commit under the reconcile's subject that changes only config files does.
// So does one under the settle's subject that changes only what a settle may commit.
// One under either subject that changes another path does not, and neither does a config edit under another subject.
func historyDriftStep(t *testing.T, location *lymcwd.Location) {
	records := fabricengine.RecordsWorktree(location)
	since := gitkit.RevParse(t, records, "HEAD")
	reconcileSubject := hubreconcile.WorktreeCommitSubjectPrefix + "rev"
	for _, commit := range []struct{ path, content, subject string }{
		{"_lym/config/beam.yaml", "reconciled\n", reconcileSubject},
		{"_lym/decision-record.md", "hand edit\n", reconcileSubject},
		{"_lym/config/drift.yaml", "edited\n", "edit the drift config"},
		{"_lym/plan-approval.yaml", "digest: settled\n", hubgeom.SettleCommitSubject},
		{"_lym/decision-record.md", "another hand edit\n", hubgeom.SettleCommitSubject},
	} {
		gitkit.CommitFile(t, records, commit.path, commit.content, commit.subject)
	}

	commits, err := recordsCommitsSince(location)(since)

	want := []driftengine.RecordsCommit{
		{Paths: []string{"_lym/decision-record.md"}},
		{Paths: []string{"_lym/plan-approval.yaml"}, LymsOwn: true},
		{Paths: []string{"_lym/config/drift.yaml"}},
		{Paths: []string{"_lym/decision-record.md"}},
		{Paths: []string{"_lym/config/beam.yaml"}, LymsOwn: true},
	}
	if err != nil || !reflect.DeepEqual(commits, want) {
		t.Errorf("recordsCommitsSince(%s) = %+v, %v; want %+v", since, commits, err, want)
	}
}

// historySubjectsStep pins what the task's code subject, merge base and commits follow, over hub's template pair,
// once the pair has merged a parent tip that the local parent branch has not reached.
// Commits of the run records leave the code subject unchanged,
// and so do the harness's own file and a file under the run's scratch directory while untracked.
// An untracked task file changes it, and a location with no recorded parent branch answers not found.
// The merge record, once it names the merged tip, takes the tip out of the code subject's diff.
// While the local parent branch lags the tip the record names, the base is the merge base with that tip.
// When the record is absent or undecodable, the base is the merge base with the local parent branch.
// The branch commits are those beyond the task's merge base and no other, so the merged tip is left out.
// The branch work's scratch directory is the anchor's `.scratch`.
// Describe starts from a finished writer's description, and is told the commits after the writer commit.
// The No-Change-Check row halts on the task's changed paths and leaves out the merged tip's.
// It passes once the removal of those paths is committed.
// The Lost-Checks row halts on the removed test that no trailer of the removal names, and on that one alone.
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

		// No diff of the task's code holds a commit on the records side.
		filekit.Write(t, loomengine.DiscussionDecisionRecord(location), "# Record\n\n## Decisions\n\nd.\n\n## Open risks\n\nnone yet.\n")
		if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), location, []string{loomengine.DiscussionDirRel()}, "discussion", fabricengine.EnvSyncOptions()); err != nil {
			t.Fatalf("commit discussion: %v", err)
		}
		entry := discussionparser.CarryOver{Segment: "Code-Review", Round: 1, Closing: discussionparser.CarryOverConverged, ReviewPath: "r.md", FixerReportPath: "f.md"}
		if err := writeCarryOver(location, entry); err != nil {
			t.Fatalf("writeCarryOver() = %v; want nil", err)
		}
		if after := read(t); !sameCodeSubject(after, before) {
			t.Errorf("subject after commits of the run records = %+v; want the unchanged %+v", after, before)
		}

		// The harness's own file and a file under the run's scratch directory are exempt while untracked.
		filekit.Write(t, filepath.Join(location.WorktreePath(), ".scratch_task.json"), "{}\n")
		filekit.Write(t, filepath.Join(shedrun.ScratchDir(location, shedrun.SelfRunID), "note.txt"), "scratch\n")
		if after := read(t); !sameCodeSubject(after, before) {
			t.Errorf("subject after the harness file and a scratch file = %+v; want the unchanged %+v", after, before)
		}

		// An untracked file outside the exclusion set is part of the task's change.
		filekit.Write(t, filepath.Join(location.WorktreePath(), "task-notes.txt"), "a task file\n")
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

		// The prime worktree records no parent branch.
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
				filekit.Write(t, recordPath, "merged_tip: [unclosed\n")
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
		deps := darnDeps(location, shedrun.SelfRunID, shedrun.RecipeDarn, "")
		if err := deps.RecordWriterCommit(); err != nil {
			t.Fatalf("RecordWriterCommit() = %v; want nil", err)
		}
		const solverTests = "package solver\n\nfunc TestSolves(t *testing.T) {\n\tcheckSolution(t, solve())\n}\n\nfunc TestDrains(t *testing.T) {\n\tcheckEmpty(t, queue())\n}\n"
		sha := gitkit.CommitFile(t, hub.PairCodeWorktree(slug), "solver_test.go", solverTests, "solver: add the branch table")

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

		// The newest commit came after the writer commit, which a later record leaves as it is.
		if err := deps.RecordWriterCommit(); err != nil {
			t.Fatalf("RecordWriterCommit() over a recorded commit = %v; want nil", err)
		}
		requireDescribeStart(t, location, shedengine.Stuck, "", "")
		changed := "  - `solver_test.go` +9 -0\n  - `task-after-merge.txt` +1 -0"
		requireDescribeStart(t, location, shedengine.Done, "  - "+newest, changed)
		// The run reached Describe at 11:00, so only a description written after that may be a Describe session's.
		description := summaryparser.Path(loomengine.LandingDir(location))
		filekit.Write(t, description, "# Title\n")
		for _, tt := range []struct{ written, laterCommits, changedFiles string }{
			{"2026-11-20T10:30:00Z", "  - " + newest, changed},
			{"2026-11-20T11:30:00Z", "", ""},
		} {
			written, err := time.Parse(time.RFC3339, tt.written)
			if err != nil {
				t.Fatalf("time.Parse(%q) = %v; want nil", tt.written, err)
			}
			if err := os.Chtimes(description, written, written); err != nil {
				t.Fatalf("Chtimes(%q) = %v; want nil", description, err)
			}
			requireDescribeStart(t, location, shedengine.Done, tt.laterCommits, tt.changedFiles)
		}
		if err := os.Remove(description); err != nil {
			t.Fatalf("remove the description: %v", err)
		}
		if err := deps.ForgetWriterCommit(); err != nil {
			t.Fatalf("ForgetWriterCommit() = %v; want nil", err)
		}
		requireDescribeStart(t, location, shedengine.Done, "", "")

		check := loomshed.NewNoChangeCheck(loomshed.NameNoChangeCheck, taskChangedPaths(location))
		outcome, pointer, err := check.Call(context.Background())
		if err != nil || outcome != shedengine.Stuck || !pointer.Halt {
			t.Errorf("No-Change-Check Call() on a changed branch = %q, halt %v, %v; want Stuck with a halt", outcome, pointer.Halt, err)
		}
		for _, want := range []string{"task-after-merge.txt", "solver_test.go", "way forward:", "lym loom resume"} {
			if !strings.Contains(pointer.Reason, want) {
				t.Errorf("No-Change-Check reason = %q; want it to hold %q", pointer.Reason, want)
			}
		}
		if strings.Contains(pointer.Reason, parentFile) {
			t.Errorf("No-Change-Check reason = %q; want it to leave out %q, which the merged parent tip brought", pointer.Reason, parentFile)
		}
		gitkit.Git(t, hub.PairCodeWorktree(slug), "rm", "solver_test.go", "task-after-merge.txt")
		gitkit.Git(t, hub.PairCodeWorktree(slug), "commit", "-m", "task: remove the task's changes", "-m", "Loosened-Check: TestSolves — removed — the solver is gone")
		if outcome, pointer, err := check.Call(context.Background()); err != nil || outcome != shedengine.Done {
			t.Errorf("No-Change-Check Call() on a branch with its changes removed = %q, %+v, %v; want Done", outcome, pointer, err)
		}

		// From the commit that added the tests, the removal is what the range holds.
		lost := loomshed.NewLostChecks(loomshed.NameLostChecks, lostChecksReader(location, func() (string, error) { return sha, nil }), driftengine.LoosenedCheckTrailerKey)
		outcome, pointer, err = lost.Call(context.Background())
		if err != nil || outcome != shedengine.Stuck || !pointer.Halt {
			t.Errorf("Lost-Checks Call() on a removed test = %q, halt %v, %v; want Stuck with a halt", outcome, pointer.Halt, err)
		}
		for _, want := range []string{`"TestDrains" in solver_test.go is removed`, "way forward:", "Loosened-Check: <test>", "lym loom resume"} {
			if !strings.Contains(pointer.Reason, want) {
				t.Errorf("Lost-Checks reason = %q; want it to hold %q", pointer.Reason, want)
			}
		}
		if strings.Contains(pointer.Reason, "TestSolves") {
			t.Errorf("Lost-Checks reason = %q; want it to leave out TestSolves, which a trailer names", pointer.Reason)
		}
		// From the task's own merge base, the tests came and went within the branch.
		lost = loomshed.NewLostChecks(loomshed.NameLostChecks, lostChecksReader(location, taskMergeBase(location)), driftengine.LoosenedCheckTrailerKey)
		if outcome, pointer, err := lost.Call(context.Background()); err != nil || outcome != shedengine.Done {
			t.Errorf("Lost-Checks Call() on tests the branch added and removed = %q, %+v, %v; want Done", outcome, pointer, err)
		}
	})
}

// requireDescribeStart gives the run at location a writer that ended with outcome and a later failed Describe step.
// It then fails t unless the Describe lead, and no other seat, is told laterCommits and changedFiles.
// Empty texts mean the session starts from no earlier description.
func requireDescribeStart(t *testing.T, location *lymcwd.Location, outcome shedengine.Outcome, laterCommits, changedFiles string) {
	t.Helper()
	statusPath, statusLock := shedrun.StatusFile(location, shedrun.SelfRunID), shedrun.StatusLock(location, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(statusLock), 0o755); err != nil {
		t.Fatalf("MkdirAll() = %v; want nil", err)
	}
	status := shedengine.Status{
		State: shedengine.StateRunning, CurrentProducer: loomshed.NameDescribe,
		History: []shedengine.HistoryEntry{
			{Producer: loomshed.NameDarnWrite, Outcome: outcome, At: "2026-11-20T10:00:00Z"},
			{Producer: loomshed.NameDriftRecheck, Outcome: shedengine.Done, At: "2026-11-20T11:00:00Z"},
			{Producer: loomshed.NameDescribe, Outcome: shedengine.Stuck, At: "2026-11-20T12:00:00Z"},
		},
	}
	if err := state.WriteJSON(statusPath, statusLock, status); err != nil {
		t.Fatalf("seed the run status: %v", err)
	}
	seedStencilCopies(t, fabriclayout.StencilsDir(location.HubPath))
	c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
	if err := c.wire(location, location.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}
	table, err := c.env.DescribeTable()
	if err != nil {
		t.Fatalf("DescribeTable() error = %v; want nil", err)
	}
	lead := table.Seats[0].Values
	if got := lead["later_commits"]; got != laterCommits {
		t.Errorf("after a writer that ended %s: the lead's Values[later_commits] = %q; want %q", outcome, got, laterCommits)
	}
	if got := lead["changed_files"]; got != changedFiles {
		t.Errorf("after a writer that ended %s: the lead's Values[changed_files] = %q; want %q", outcome, got, changedFiles)
	}
	if got, shared := table.Values["writer_commit"]; shared {
		t.Errorf("after a writer that ended %s: the table's Values[writer_commit] = %q; want it held by the lead alone", outcome, got)
	}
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
