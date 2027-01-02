// green_integration_test.go tests the green record against real git repositories.
// It covers which passes are recorded, which carry to another worktree,
// and which carry over inert-only commits.

package gatecli

import (
	"context"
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
		fingerprint := gateslot.TierFingerprint(greenTier(false), gateslot.BuildStep{}, nil)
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

	noTargets := []invocation{{dir: "."}}
	twoProjects := gateslot.Tier{Command: "dotnet test {targets} {args}", Dir: ".", AllTargets: "A.csproj B.csproj", Counter: "vstest", TimeoutMin: 1, Parallel: 1, Slots: 1}
	tests := []struct {
		name string
		tier gateslot.Tier
		ran  []invocation
		// wantEntries counts the entries each record holds, all of them whole.
		wantEntries int
	}{
		{name: "a pass on the tree the call started on is recorded in the worktree and hub records", tier: greenTier(false), ran: noTargets, wantEntries: 1},
		{name: "a carry: false tier's pass is not recorded", tier: greenTier(true), ran: noTargets, wantEntries: 0},
		{name: "invocations that together ran every project of a whole run are recorded as one whole pass", tier: twoProjects,
			ran: []invocation{{dir: ".", targets: []string{"A.csproj"}}, {dir: ".", targets: []string{"B.csproj"}}}, wantEntries: 1},
		{name: "a pass of one project of two is not recorded", tier: twoProjects,
			ran: []invocation{{dir: ".", targets: []string{"A.csproj"}}}, wantEntries: 0},
		{name: "a pass of every project with one narrowed to some classes is not recorded", tier: twoProjects,
			ran: []invocation{{dir: ".", targets: []string{"A.csproj"}}, {dir: ".", targets: []string{"B.csproj"}, partial: true}}, wantEntries: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			green := &greenRun{path: filepath.Join(t.TempDir(), greenFileName), hubPath: filepath.Join(t.TempDir(), hubGreenFileName), root: root, tree: tree, commit: commit}

			run := tierRun{number: 1, tier: tt.tier}
			green.recordPass(context.Background(), run, tt.ran, greenPlan{}, nil, "", time.Now())

			notWhole := func(entry greenEntry) bool { return !entry.Whole }
			if got := readGreen(green.path).Entries; len(got) != tt.wantEntries || slices.ContainsFunc(got, notWhole) {
				t.Errorf("green record entries after recordPass = %+v; want %d whole", got, tt.wantEntries)
			}
			if got := readGreen(green.hubPath).Entries; len(got) != tt.wantEntries || slices.ContainsFunc(got, notWhole) {
				t.Errorf("hub green record entries after recordPass = %+v; want %d whole", got, tt.wantEntries)
			}
		})
	}
}

func TestGreenRunSubtract_InertCarry(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tier := gateslot.Tier{Command: "go test {args}", Dir: ".", Counter: "go-json", TimeoutMin: 1, Parallel: 1, Slots: 1}
	cfg := gateslot.Config{InertPaths: []string{"*.md"}}
	noTargets := []invocation{{dir: "."}}
	twoProjects := gateslot.Tier{Command: "dotnet test {targets} {args}", Dir: ".", AllTargets: "A.csproj B.csproj", Counter: "vstest", TimeoutMin: 1, Parallel: 1, Slots: 1}
	tests := []struct {
		name        string
		tier        gateslot.Tier
		invocations []invocation
		// Set when the call uses the finalize gate key.
		exactTreeOnly bool
		// ranOnAncestor marks the ancestor's entry as passed by a run on its tree.
		// When unset, an earlier carry wrote the entry.
		ranOnAncestor bool
		// args are the run's args, and ancestorArgs those the ancestor's entry ran with.
		args, ancestorArgs []string
		// changed is the file the newest commit after the ancestor adds.
		// Rows that change the same file stand together.
		// A source file comes last, since no later row can be inert.
		changed     string
		wantCarried bool
	}{
		{name: "Finalize_CarriesAPassThatRanOnTheAncestorOverAnInertFile", tier: tier, invocations: noTargets, exactTreeOnly: true, ranOnAncestor: true, changed: "notes.md", wantCarried: true},
		{name: "Finalize_RunsOverAnEntryACarryWrote", tier: tier, invocations: noTargets, exactTreeOnly: true, changed: "notes.md"},
		{name: "OtherKey_CarriesAnEntryACarryWrote", tier: tier, invocations: noTargets, changed: "notes.md", wantCarried: true},
		{name: "Finalize_CarriesEveryInvocationOfAWholeRunOverTwoProjects", tier: twoProjects,
			invocations:   []invocation{{dir: ".", targets: []string{"A.csproj"}}, {dir: ".", targets: []string{"B.csproj"}}},
			exactTreeOnly: true, ranOnAncestor: true, changed: "notes.md", wantCarried: true},
		{name: "AWatchSkip_CarriesAnEntryThatRanEveryTest", tier: tier, invocations: noTargets, args: watchSkipArgs([]string{"TestA"}), changed: "notes.md", wantCarried: true},
		{name: "AWatchSkip_RunsOverAnEntryThatSkippedAnotherTest", tier: tier, invocations: noTargets,
			args: watchSkipArgs([]string{"TestA"}), ancestorArgs: watchSkipArgs([]string{"TestA", "TestB"}), changed: "notes.md"},
		{name: "NoSkip_RunsOverAnEntryThatSkippedATest", tier: tier, invocations: noTargets, ancestorArgs: watchSkipArgs([]string{"TestA"}), changed: "notes.md"},
		{name: "Finalize_RunsOverASourceFile", tier: tier, invocations: noTargets, exactTreeOnly: true, ranOnAncestor: true, changed: "main.go"},
	}
	root := t.TempDir()
	gitkit.Git(t, root, "init", "-q")
	gitkit.CommitFile(t, root, "a.txt", "one\n", "the ancestor")
	ancestorTree, ancestor, err := headIdentity(root)
	if err != nil {
		t.Fatalf("headIdentity(ancestor) = %v; want nil", err)
	}
	var committed, tree, commit string
	// The rows are not parallel: they share one repository, whose history grows when a row changes another file.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.changed != committed {
				gitkit.CommitFile(t, root, tt.changed, "two\n", "a commit after the ancestor")
				var err error
				if tree, commit, err = headIdentity(root); err != nil {
					t.Fatalf("headIdentity(HEAD) = %v; want nil", err)
				}
				committed = tt.changed
			}
			entry := greenEntry{Fingerprint: gateslot.TierFingerprint(tt.tier, gateslot.BuildStep{}, cfg.InertPaths), Tree: ancestorTree, Commit: ancestor, ModuleDir: ".", Args: tt.ancestorArgs, Whole: true, Runs: []string{"ancestor.log"}, RanOnTree: tt.ranOnAncestor}
			green := &greenRun{root: root, tree: tree, commit: commit, record: greenRecord{Entries: []greenEntry{entry}}, cfg: cfg, exactTreeOnly: tt.exactTreeOnly}

			plan := green.subtract(context.Background(), tierRun{number: 1, tier: tt.tier, invocations: tt.invocations, args: tt.args}, nil)
			if carried := len(plan.invocations) == 0; carried != tt.wantCarried {
				t.Errorf("subtract() carried the tier = %t; want %t (plan %+v)", carried, tt.wantCarried, plan)
			}
			if tt.wantCarried && !slices.Equal(plan.reusedFrom, []string{"ancestor.log"}) {
				t.Errorf("subtract() reused from %q; want the ancestor's run named once", plan.reusedFrom)
			}
			if tt.wantCarried && plan.inertCarried[0].tree != ancestorTree {
				t.Errorf("subtract() carried from tree %q; want the ancestor's %q", plan.inertCarried[0].tree, ancestorTree)
			}
		})
	}
}
