// autorun_test.go covers Finalize's halts on the paths of a change:
// an autorun file and the operator's approval, and a lym directory path at a worktree root that is not the anchor.

package landingshed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// lockedMergeResolver resolves every merge.
// Its second one, which Finalize makes under the parent lock, calls underLock first when it is set.
type lockedMergeResolver struct {
	recordingResolver
	merges    int
	underLock func()
}

func (r *lockedMergeResolver) Resolve(ctx context.Context, source, tip string) (mergeresolve.Result, error) {
	r.merges++
	if r.merges == 2 && r.underLock != nil {
		r.underLock()
	}
	return r.recordingResolver.Resolve(ctx, source, tip)
}

// TestFinalize_AutorunFiles pins when Finalize lands a change touching autorun files and when it halts before landing.
// The change runs from the merge record's merged tip to the task head.
// An approval holds while it lists every autorun file and none of them differs between its head and the task head.
// The approval of a change listing a path that is no regular file holds at the approved head alone.
func TestFinalize_AutorunFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const approvedHead = "approved-head"
	tests := []struct {
		name string
		// changed are the paths that differ from the branch point to the task head.
		changed []string
		// present are the files the task worktree holds, and directories the paths it holds as directories.
		present     []string
		directories []string
		// mergedUnderLock are paths the merge under the lock adds to the change, moving the task head.
		mergedUnderLock []string
		// approvedAt is the head an approval listing listed is recorded at, empty for no approval.
		// since are the paths that differ from that head to the task head, and compareErr fails that comparison.
		approvedAt string
		listed     []string
		since      []string
		compareErr error
		want       shedengine.Outcome
		// wantReason are what a halt's reason carries beside the way forward.
		wantReason []string
	}{
		{name: "NoAutorunFileLands", changed: []string{"main.go"}, want: shedengine.Done},
		{name: "UnapprovedAutorunFileHalts", changed: []string{".envrc", "main.go", "web/.vscode/tasks.json"}, present: []string{".envrc", "web/.vscode/tasks.json"}, want: shedengine.Stuck},
		{name: "DeletedAutorunFileLands", changed: []string{".envrc"}, want: shedengine.Done},
		{name: "AutorunFileMergedUnderTheLockHalts", changed: []string{"main.go"}, present: []string{".envrc"}, mergedUnderLock: []string{".envrc"}, want: shedengine.Stuck},
		{name: "ApprovalWithTheFilesUnchangedLands", changed: []string{".envrc"}, present: []string{".envrc"}, approvedAt: approvedHead, listed: []string{".envrc"}, since: []string{"main.go"}, want: shedengine.Done},
		{name: "ApprovalWithAFileChangedSinceHalts", changed: []string{".envrc"}, present: []string{".envrc"}, approvedAt: approvedHead, listed: []string{".envrc"}, since: []string{".envrc"}, want: shedengine.Stuck},
		{name: "ApprovalNotListingAFileHalts", changed: []string{".envrc"}, present: []string{".envrc"}, approvedAt: approvedHead, listed: []string{".idea/app.xml"}, want: shedengine.Stuck},
		{name: "ApprovalOfADirectoryPathHaltsAtALaterHead", changed: []string{".envrc", ".vscode"}, present: []string{".envrc"}, directories: []string{".vscode"}, approvedAt: approvedHead, listed: []string{".envrc", ".vscode"}, since: []string{"evil/tasks.json"}, want: shedengine.Stuck},
		{name: "ApprovalOfADirectoryPathAtTheTaskHeadLands", changed: []string{".vscode"}, directories: []string{".vscode"}, approvedAt: "task-head", listed: []string{".vscode"}, want: shedengine.Done},
		{name: "ApprovalThatCannotBeComparedHaltsSayingSo", changed: []string{".envrc"}, present: []string{".envrc"}, approvedAt: approvedHead, listed: []string{".envrc"}, compareErr: errors.New("bad object"), want: shedengine.Stuck, wantReason: []string{approvedHead, "bad object", "could not be compared"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newTestDeps(t)
			for _, path := range tt.present {
				full := filepath.Join(deps.WorktreeRoot, filepath.FromSlash(path))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte("run\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for _, path := range tt.directories {
				if err := os.MkdirAll(filepath.Join(deps.WorktreeRoot, path), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			head := "task-head"
			deps.TaskHead = func() (string, error) { return head, nil }
			deps.MergeBase = func(string) (string, error) { return "unused-merge-base", nil }
			deps.ChangedPaths = func(from, to string) ([]string, error) {
				switch {
				case from == testParentTip && to == "task-head":
					return tt.changed, nil
				case from == testParentTip && to == "merged-head":
					return append(tt.mergedUnderLock, tt.changed...), nil
				case from == approvedHead:
					return tt.since, tt.compareErr
				}
				return nil, nil
			}
			deps.AutorunApproval = func() (AutorunApproval, bool, error) {
				return AutorunApproval{TaskHead: tt.approvedAt, Paths: tt.listed}, tt.approvedAt != "", nil
			}
			// The queue holds the run's entry, which a halted run must leave out of other leaders' batches.
			deps.Slug = "me"
			deps.RecordsHead = func() (string, error) { return "records-head", nil }
			deps.Queue = &landingqueue.Store{Dir: t.TempDir(), Branch: "main", Alive: func(int, string) bool { return true }}
			resolver := &lockedMergeResolver{recordingResolver: recordingResolver{result: mergeresolve.Result{Outcome: mergeresolve.OutcomeResolved}}}
			if tt.mergedUnderLock != nil {
				resolver.underLock = func() { head = "merged-head" }
			}
			merger := &recordingParentMerger{results: []mergeCallResult{{result: fabriclayout.MergeResult{Committed: true}}}, headSHA: "landed1", preMergeHeadSHA: stringPointer("parent0")}
			fz := &Finalize{deps: deps, resolver: resolver, guard: newParentGuard(deps), parentOpener: func() (parentMerger, error) { return merger, nil }}

			ptr := shedfake.RequireOutcome(t, fz, tt.want)
			if tt.want != shedengine.Stuck {
				return
			}
			if !ptr.Halt {
				t.Error("autorun stop Halt = false; want true")
			}
			if len(merger.calls) != 0 {
				t.Errorf("parent-side merge calls = %d; want none", len(merger.calls))
			}
			reason := requireFinalizeReason(t, ptr)
			if tt.mergedUnderLock != nil {
				entry, found, err := deps.Queue.Read("me")
				if err != nil || !found || entry.Outcome != landingqueue.OutcomeFailed {
					t.Errorf("queue entry = %+v (found %v, err %v); want the failed outcome", entry, found, err)
				}
			}
			for _, want := range append([]string{`".envrc"`, "lym loom autorun-approve", "host shell", deps.WorktreeRoot, "lym loom resume"}, tt.wantReason...) {
				if !strings.Contains(reason, want) {
					t.Errorf("autorun stop reason %q does not carry %q", reason, want)
				}
			}
			if strings.Contains(reason, "main.go") {
				t.Errorf("autorun stop reason %q names main.go; want only the autorun files", reason)
			}
		})
	}
}

// TestFinalize_LymDirsOutsideTheAnchor pins when Finalize halts on a path under a lym directory at the worktree root.
// It halts before landing a _lym or .lym path the change adds there when the root is not the anchor.
// The halt holds whether or not the worktree holds the path.
// A path the task head no longer holds lands, and so does one the branch point already holds.
// So does a lym directory path under the anchor, and one at a root that is the anchor.
func TestFinalize_LymDirsOutsideTheAnchor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// anchor is the anchor's slash-separated path relative to the worktree root.
		anchor string
		// changed are the paths that differ from the branch point to the task head.
		changed []string
		// atHead and atBase are the paths the task head's tree and the branch point's tree hold.
		atHead []string
		atBase []string
		want   shedengine.Outcome
		// wantPaths are the quoted paths a halt's reason names.
		wantPaths []string
	}{
		{name: "SummaryAtTheRootHalts", anchor: "src/app", changed: []string{"_lym/landing/summary.md", "src/app/main.go"}, atHead: []string{"_lym/landing/summary.md", "src/app/main.go"}, want: shedengine.Stuck, wantPaths: []string{`"_lym/landing/summary.md"`}},
		{name: "CacheFileAtTheRootHalts", anchor: "src/app", changed: []string{".lym/x"}, atHead: []string{".lym/x"}, want: shedengine.Stuck, wantPaths: []string{`".lym/x"`}},
		{name: "LymPathUnderTheAnchorLands", anchor: "src/app", changed: []string{"src/app/_lym/landing/summary.md"}, atHead: []string{"src/app/_lym/landing/summary.md"}, want: shedengine.Done},
		{name: "RemovedPathAtTheRootLands", anchor: "src/app", changed: []string{"_lym/landing/summary.md"}, atBase: []string{"_lym/landing/summary.md"}, want: shedengine.Done},
		{name: "ModifiedPathTheBranchPointHoldsLands", anchor: "src/app", changed: []string{"_lym/landing/summary.md"}, atHead: []string{"_lym/landing/summary.md"}, atBase: []string{"_lym/landing/summary.md"}, want: shedengine.Done},
		{name: "AnchorAtTheRootLands", anchor: ".", changed: []string{"_lym/landing/summary.md"}, atHead: []string{"_lym/landing/summary.md"}, want: shedengine.Done},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newTestDeps(t)
			deps.AnchorPath = filepath.Join(deps.WorktreeRoot, filepath.FromSlash(tt.anchor))
			trees := map[string][]string{"task-head": tt.atHead, testParentTip: tt.atBase}
			deps.PathsAt = func(commit string, paths []string) ([]string, error) {
				var held []string
				for _, path := range paths {
					if slices.Contains(trees[commit], path) {
						held = append(held, path)
					}
				}
				return held, nil
			}
			deps.TaskHead = func() (string, error) { return "task-head", nil }
			deps.MergeBase = func(string) (string, error) { return "unused-merge-base", nil }
			deps.ChangedPaths = func(from, to string) ([]string, error) {
				if from == testParentTip && to == "task-head" {
					return tt.changed, nil
				}
				return nil, nil
			}
			deps.Slug = "me"
			deps.RecordsHead = func() (string, error) { return "records-head", nil }
			deps.Queue = &landingqueue.Store{Dir: t.TempDir(), Branch: "main", Alive: func(int, string) bool { return true }}
			resolver := &lockedMergeResolver{recordingResolver: recordingResolver{result: mergeresolve.Result{Outcome: mergeresolve.OutcomeResolved}}}
			merger := &recordingParentMerger{results: []mergeCallResult{{result: fabriclayout.MergeResult{Committed: true}}}, headSHA: "landed1", preMergeHeadSHA: stringPointer("parent0")}
			fz := &Finalize{deps: deps, resolver: resolver, guard: newParentGuard(deps), parentOpener: func() (parentMerger, error) { return merger, nil }}

			ptr := shedfake.RequireOutcome(t, fz, tt.want)
			if tt.want != shedengine.Stuck {
				return
			}
			if !ptr.Halt {
				t.Error("lym directory stop Halt = false; want true")
			}
			if len(merger.calls) != 0 {
				t.Errorf("parent-side merge calls = %d; want none", len(merger.calls))
			}
			reason := requireFinalizeReason(t, ptr)
			for _, want := range append([]string{deps.AnchorPath, "git rm", "lym loom resume"}, tt.wantPaths...) {
				if !strings.Contains(reason, want) {
					t.Errorf("lym directory stop reason %q does not carry %q", reason, want)
				}
			}
			if strings.Contains(reason, "main.go") {
				t.Errorf("lym directory stop reason %q names main.go; want only the lym directory paths", reason)
			}
		})
	}
}
