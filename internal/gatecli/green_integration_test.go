// green_integration_test.go covers the green-record rules that need a real git repository.
// A pass is recorded only while the tree it ran on is still HEAD's and the worktree is clean.
// A pass the hub record holds carries in another worktree on the same tree.
// A detached runner takes the dirty paths its front read while HEAD's tree matches them.
// A whole tier carries over inert-only history, for Finalize's gate key only from a pass that ran on the ancestor's tree.

package gatecli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestGreenRunRecordPass(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	root := t.TempDir()
	gitkit.Git(t, root, "init", "-q")
	gitkit.CommitFile(t, root, "a.txt", "one\n", "first")
	tree, commit, err := headIdentity(root)
	if err != nil {
		t.Fatalf("headIdentity() = %v; want nil", err)
	}
	greenTier := func(noCarry bool) gateslot.Tier {
		return gateslot.Tier{Command: "go test {args}", Dir: ".", Counter: "go-json", TimeoutMin: 1, Parallel: 1, Slots: 1, NoCarry: noCarry}
	}

	// It runs before the rows, since the last row moves root's HEAD for good.
	t.Run("a pass the hub record holds carries in another worktree on the same tree", func(t *testing.T) {
		hubDir := t.TempDir()
		first := &greenRun{path: filepath.Join(t.TempDir(), greenFileName), hubPath: filepath.Join(hubDir, hubGreenFileName), root: root, tree: tree, commit: commit}
		first.recordPass(context.Background(), tierRun{number: 1, tier: greenTier(false)}, []invocation{{dir: "."}}, greenPlan{}, nil, "", time.Now())

		other := t.TempDir()
		gitkit.Git(t, other, "init", "-q")
		gitkit.CommitFile(t, other, "a.txt", "one\n", "the same content in another repository")
		start, read := readStartTree(other, nil)
		if !read {
			t.Fatal("readStartTree(other worktree) = not read; want the clean tree read")
		}
		second := openGreen(t.TempDir(), hubDir, start, "go", gateslot.Config{}, gateslot.FinalizeGateKey)
		if second == nil || second.tree != tree {
			t.Fatalf("openGreen(other worktree) = %+v; want a clean call on tree %s", second, tree)
		}
		fingerprint := tierFingerprint(greenTier(false), gateslot.BuildStep{}, nil)
		if whole, _ := second.record.covered(fingerprint, tree, ".", nil, nil, true); whole == nil {
			t.Errorf("covered(exact tree) in the other worktree over %+v = no whole entry; want the first worktree's pass", second.record.Entries)
		}
		if alone := openGreen(t.TempDir(), "", start, "go", gateslot.Config{}, ""); len(alone.record.Entries) != 0 {
			t.Errorf("openGreen(outside a hub) entries = %+v; want none", alone.record.Entries)
		}
	})

	// root is clean, so a dirty path the start tree holds can only come from the front's identity.
	t.Run("a front's identity of HEAD's tree gives the dirty paths, and one of another tree leaves them to git status", func(t *testing.T) {
		recorded := []string{"recorded.go"}
		start, read := readStartTree(root, &treeRecord{Tree: tree, Dirty: recorded})
		if !read || start.tree != tree || start.commit != commit || !slices.Equal(start.dirty, recorded) {
			t.Errorf("readStartTree(front identity of HEAD's tree) = (%+v, %t); want tree %s, commit %s and dirty %q", start, read, tree, commit, recorded)
		}
		start, read = readStartTree(root, &treeRecord{Tree: "another tree", Dirty: recorded})
		if !read || len(start.dirty) != 0 {
			t.Errorf("readStartTree(front identity of another tree) = (%+v, %t); want the clean worktree read", start, read)
		}
	})

	// The rows run one after another over the one repository: the last commits a change, which moves HEAD for good.
	tests := []struct {
		name string
		// moveHead commits a change after the call started, so HEAD's tree is no longer the one the pass ran on.
		moveHead bool
		// editDuringRun leaves an uncommitted file in the worktree, as an edit made while the run went on does.
		editDuringRun bool
		// noCarry declares the tier with carry: false.
		noCarry     bool
		wantEntries int
	}{
		{name: "a pass on the tree the call started on is recorded in the worktree and hub records", wantEntries: 1},
		{name: "a carry: false tier's pass is not recorded", noCarry: true, wantEntries: 0},
		{name: "an uncommitted edit made during the run records nothing", editDuringRun: true, wantEntries: 0},
		{name: "a tree that changed during the run records nothing", moveHead: true, wantEntries: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			green := &greenRun{path: filepath.Join(t.TempDir(), greenFileName), hubPath: filepath.Join(t.TempDir(), hubGreenFileName), root: root, tree: tree, commit: commit}

			if tt.moveHead {
				gitkit.CommitFile(t, root, "b.txt", "two\n", "second")
			}
			if tt.editDuringRun {
				edit := filepath.Join(root, "edit.txt")
				if err := os.WriteFile(edit, []byte("edit\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := os.Remove(edit); err != nil {
						t.Error(err)
					}
				})
			}
			run := tierRun{number: 1, tier: greenTier(tt.noCarry)}
			green.recordPass(context.Background(), run, []invocation{{dir: "."}}, greenPlan{}, nil, "", time.Now())

			if got := len(readGreen(green.path).Entries); got != tt.wantEntries {
				t.Errorf("green record entries after recordPass = %d; want %d", got, tt.wantEntries)
			}
			if got := len(readGreen(green.hubPath).Entries); got != tt.wantEntries {
				t.Errorf("hub green record entries after recordPass = %d; want %d", got, tt.wantEntries)
			}
		})
	}
}

// TestGreenRunSubtract_InertCarry covers which ancestor's whole pass carries a tier over a commit after it.
func TestGreenRunSubtract_InertCarry(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tier := gateslot.Tier{Command: "go test {args}", Dir: ".", Counter: "go-json", TimeoutMin: 1, Parallel: 1, Slots: 1}
	cfg := gateslot.Config{InertPaths: []string{"*.md"}}
	fingerprint := tierFingerprint(tier, gateslot.BuildStep{}, cfg.InertPaths)
	tests := []struct {
		name string
		// exactTreeOnly makes the call one of Finalize's gate key.
		exactTreeOnly bool
		// ranOnAncestor marks the ancestor's entry as passed by a run on its tree; unset, an earlier carry wrote it.
		ranOnAncestor bool
		// changed is the file the commit after the ancestor adds.
		changed     string
		wantCarried bool
	}{
		{name: "Finalize_CarriesAPassThatRanOnTheAncestorOverAnInertFile", exactTreeOnly: true, ranOnAncestor: true, changed: "notes.md", wantCarried: true},
		{name: "Finalize_RunsOverAnEntryACarryWrote", exactTreeOnly: true, changed: "notes.md"},
		{name: "OtherKey_CarriesAnEntryACarryWrote", changed: "notes.md", wantCarried: true},
		{name: "Finalize_RunsOverASourceFile", exactTreeOnly: true, ranOnAncestor: true, changed: "main.go"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			gitkit.Git(t, root, "init", "-q")
			gitkit.CommitFile(t, root, "a.txt", "one\n", "the ancestor")
			ancestorTree, ancestor, err := headIdentity(root)
			if err != nil {
				t.Fatalf("headIdentity(ancestor) = %v; want nil", err)
			}
			gitkit.CommitFile(t, root, tt.changed, "two\n", "the commit after the ancestor")
			tree, commit, err := headIdentity(root)
			if err != nil {
				t.Fatalf("headIdentity(HEAD) = %v; want nil", err)
			}
			entry := greenEntry{Fingerprint: fingerprint, Tree: ancestorTree, Commit: ancestor, ModuleDir: ".", Whole: true, Runs: []string{"ancestor.log"}, RanOnTree: tt.ranOnAncestor}
			green := &greenRun{root: root, tree: tree, commit: commit, record: greenRecord{Entries: []greenEntry{entry}}, cfg: cfg, exactTreeOnly: tt.exactTreeOnly}

			plan := green.subtract(context.Background(), tierRun{number: 1, tier: tier, invocations: []invocation{{dir: "."}}}, nil)
			if carried := len(plan.invocations) == 0; carried != tt.wantCarried {
				t.Errorf("subtract() carried the tier = %t; want %t (plan %+v)", carried, tt.wantCarried, plan)
			}
		})
	}
}
