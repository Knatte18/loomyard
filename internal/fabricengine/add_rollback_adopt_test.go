// add_rollback_adopt_test.go covers Add on a real hub.
// Two cases are rollbacks, over a code branch adopted from origin and over a records branch that already stood.
// The others are the flow a successful add runs and the reason a git failure carries.
// A failure after the adopt is injected as a real directory where a junction goes.
//
// Package fabricengine_test, reusing the external-test-package fixture idiom of lifecycle_differential_test.go;
// it shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// mustRecordsRepoRoot resolves fabricengine.RecordsRepoRoot(l), failing the test on any error.
// The many call sites across this package's tests use it to get the weft prime worktree path.
func mustRecordsRepoRoot(t *testing.T, l *lymcwd.Location) string {
	t.Helper()

	root, err := fabricengine.RecordsRepoRoot(l)
	if err != nil {
		t.Fatalf("RecordsRepoRoot: %v", err)
	}
	return root
}

// failAddBeforeWiring makes Add on topology fail once the pair's worktrees and weft branch exist.
// Before the junctions are wired it plants a real directory where the pair's `_lym` junction goes, which wiring refuses.
// The failure sends Add through its rollback.
func failAddBeforeWiring(tb testing.TB, topology *fabricengine.Topology, l *lymcwd.Location, slug string) {
	tb.Helper()

	fabricengine.SetBeforeWireForTest(topology, func() {
		if err := os.MkdirAll(fabricengine.CodeLymLink(l, slug), 0o755); err != nil {
			tb.Errorf("plant the real directory at the _lym junction of %s: %v", slug, err)
		}
	})
}

// TestAddRollback_AdoptedWarpBranchLocalCopyDeleted forces Add to fail after it adopted a warp branch:
// a live pair's branch taken from origin.
// It asserts the rollback deletes the local copy and leaves origin's branch untouched.
//
//testtiming:keep origin's warp branch left untouched at its tip when the rollback deletes the adopted local copy; coverage of its blocks by other tests does not show an assertion of this
func TestAddRollback_AdoptedWarpBranchLocalCopyDeleted(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "adopted-warp-rollback"
	h := removedPair(t, slug)
	l := h.Location
	// A weft branch on origin that moved past its archive tag makes the pair live, so Add adopts both branches from origin.
	pushCommitToOrigin(t, h.RecordsBare, fabriclayout.RecordsBranchName(slug))
	originTip := gitkit.RevParse(t, h.CodeBare, slug)

	failAddBeforeWiring(t, h.Topology, l, slug)

	if _, err := h.Topology.Add(l, slug, fabricengine.AddOptions{}); err == nil {
		t.Fatalf("Add should have failed (junction blocker)")
	}

	if gitkit.BranchExists(t, l.WorktreePath(), slug) {
		t.Errorf("local warp branch %q adopted from origin survived the rollback", slug)
	}
	if got := gitkit.RevParse(t, h.CodeBare, slug); got != originTip {
		t.Errorf("origin warp branch = %s; want unchanged %s", got, originTip)
	}
}

// TestAddRollback_KeepsARecordsBranchThatStood forces Add to fail over a records branch that already stood locally.
// It asserts the rollback leaves the branch at its unpushed commit.
func TestAddRollback_KeepsARecordsBranchThatStood(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "kept-records-rollback"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	records := mustRecordsRepoRoot(t, l)
	recordsBranch := fabriclayout.RecordsBranchName(slug)
	seed := filepath.Join(t.TempDir(), "seed")
	gitkit.Git(t, records, "worktree", "add", "-b", recordsBranch, seed)
	tip := gitkit.CommitFile(t, seed, "kept.txt", "kept\n", "unpushed records work")
	gitkit.Git(t, records, "worktree", "remove", seed)

	failAddBeforeWiring(t, h.Topology, l, slug)

	if _, err := h.Topology.Add(l, slug, fabricengine.AddOptions{SkipPush: true}); err == nil {
		t.Fatalf("Add should have failed (junction blocker)")
	}

	if got := gitkit.RevParse(t, records, "refs/heads/"+recordsBranch); got != tip {
		t.Errorf("records branch %s after the rollback = %s; want it kept at %s", recordsBranch, got, tip)
	}
}

// TestAdd_WiresJunctionsEagerly runs a successful Add through the flow on a real hub.
// It asserts the phases read, the facts read, the actions run in order and the mutations recorded,
// and that the new worktree's junctions are wired at once, with _lym and _extra resolving to their weft directories.
//
//testtiming:keep a successful add's phases, facts, actions and printed mutations, and its junctions wired at once
func TestAdd_WiresJunctionsEagerly(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "eager-wire-add"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	// hubforge.NewHub seeds the repo-wide config with fabricengine.ConfigTemplate()'s own
	// default pathspec; override it to "_extra" so Add's RepoWiredNames-driven wiring below
	// wires the junction name this test asserts against.
	seedRepoWideExtraFabricConfig(t, l.HubPath)
	primeBranch := gitkit.CurrentBranch(t, l.WorktreePath())

	snapshot, result, err := fabricengine.AddSnapshotForTest(h.Topology, l, slug, fabricengine.AddOptions{SkipPush: true})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}

	wantPhases := []fabriccore.Phase{fabriccore.PhasePreLock, fabriccore.PhaseUnderLock, fabriccore.PhaseOrigin}
	if !slices.Equal(snapshot.Phases, wantPhases) {
		t.Errorf("phases = %v; want %v", snapshot.Phases, wantPhases)
	}
	facts := snapshot.Add
	if facts.CodeBranch != result.Branch || facts.CodeBranchExists || !facts.HasRemote || !facts.RecordsRepo ||
		facts.RecordsPathStands || facts.TargetStands || facts.RecordsLive || facts.HeadBranch != primeBranch {
		t.Errorf("facts = %+v; want a new branch forked from %s with nothing standing", facts, primeBranch)
	}
	var kinds []fabriccore.ActionKind
	for _, outcome := range snapshot.Outcomes {
		kinds = append(kinds, outcome.Action.Kind)
	}
	wantKinds := []fabriccore.ActionKind{
		fabriccore.ActionStoreGCOff, fabriccore.ActionTrackingDrop, fabriccore.ActionWorktreeAdd, fabriccore.ActionHookInstall,
		fabriccore.ActionRecordsFork, fabriccore.ActionJunctionWire, fabriccore.ActionOriginRecordWrite, fabriccore.ActionCommit,
		fabriccore.ActionSeamCall, fabriccore.ActionWorkspaceRegenerate,
	}
	if !slices.Equal(kinds, wantKinds) {
		t.Errorf("actions = %v; want %v", kinds, wantKinds)
	}
	wantMutations := []fabriclayout.Mutation{
		{Kind: fabriclayout.KindFileWritten, Target: scratchHubRelative(t, l, fabriclayout.TeardownLockPath(l.HubPath, slug))},
		{Kind: fabriclayout.KindWorktreeCreated, Target: slug},
		{Kind: fabriclayout.KindBranchCreated, Target: slug, Detail: "side=code repo=" + filepath.ToSlash(l.WorktreePath())},
		{Kind: fabriclayout.KindWorktreeCreated, Target: slug + "-weft"},
		{Kind: fabriclayout.KindBranchCreated, Target: slug + "-weft", Detail: "side=records repo=" + filepath.ToSlash(mustRecordsRepoRoot(t, l))},
		{Kind: fabriclayout.KindLinkCreated, Target: slug + "/_lym"},
		{Kind: fabriclayout.KindLinkCreated, Target: slug + "/.lym"},
		{Kind: fabriclayout.KindLinkCreated, Target: slug + "/_extra"},
		{Kind: fabriclayout.KindFileWritten, Target: filepath.Base(l.WorktreePath()) + "/.git/info/exclude"},
		{Kind: fabriclayout.KindDirCreated, Target: slug + "-weft/.lym/scratch"},
		{Kind: fabriclayout.KindLinkCreated, Target: slug + "/.scratch"},
		{Kind: fabriclayout.KindFileWritten, Target: slug + "-weft/_lym/fabric/origin.json"},
		{Kind: fabriclayout.KindCommitCreated, Target: slug + "-weft", Detail: gitkit.RevParse(t, fabricengine.RecordsWorktreePath(l, slug), "HEAD")},
	}
	if got := result.Mutations.Entries(); !slices.Equal(got, wantMutations) {
		t.Errorf("mutations = %#v; want %#v", got, wantMutations)
	}

	for _, tc := range []struct {
		name   string
		link   string
		target string
	}{
		{"_lym", fabricengine.CodeLymLink(l, slug), fabricengine.WeftLymDirFor(l, slug)},
		{"_extra", filepath.Join(fabricengine.WorktreePath(l, slug), l.AnchorRel, "_extra"), filepath.Join(fabricengine.RecordsWorktreePath(l, slug), l.AnchorRel, "_extra")},
	} {
		isLink, err := fslink.IsLink(tc.link)
		if err != nil || !isLink {
			t.Fatalf("%s: junction at %s is not a link immediately after Add: isLink=%v err=%v", tc.name, tc.link, isLink, err)
		}
		resolved, err := fslink.PointsTo(tc.link)
		if err != nil {
			t.Fatalf("%s: PointsTo(%s): %v", tc.name, tc.link, err)
		}
		wantResolved, err := filepath.EvalSymlinks(tc.target)
		if err != nil {
			t.Fatalf("%s: EvalSymlinks(%s): %v", tc.name, tc.target, err)
		}
		if resolved != wantResolved {
			t.Errorf("%s: junction resolves to %s; want %s", tc.name, resolved, wantResolved)
		}
	}
}

// TestAdd_GitFailureCarriesGitsOwnReason pins that a git failure inside Add reaches the operator
// with git's explanation attached, not a bare exit code and not a claim about cwd.
//
// Every RunGit failure in Add names its operation and carries git's output.
// A message with only an exit code, or one that blames the cwd, hides the cause.
func TestAdd_GitFailureCarriesGitsOwnReason(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location

	// Point origin at a path that does not exist, so the warp origin probe fails for a reason
	// only git can state while every fabric-side precondition still passes.
	gitkit.MustRun(t, l.WorktreePath(), "git", "remote", "set-url", "origin",
		filepath.Join(t.TempDir(), "no-such-remote.git"))

	topology := fabricengine.NewTopology(fabricengine.Config{})
	_, err := topology.Add(l, "probe-fail", fabricengine.AddOptions{})
	if err == nil {
		t.Fatal("Add() error = nil; want a probe failure against a nonexistent remote")
	}
	if !strings.Contains(err.Error(), "look up branch") {
		t.Errorf("Add() error = %q; want the warp origin probe failure", err.Error())
	}
	if strings.Contains(err.Error(), "cwd is not a valid git worktree") {
		t.Errorf("Add() error = %q; want the real cause, not a claim about cwd", err.Error())
	}
	if !strings.Contains(err.Error(), "does not appear to be a git repository") &&
		!strings.Contains(err.Error(), "fatal:") {
		t.Errorf("Add() error = %q; want git's own explanation included, not just an exit code", err.Error())
	}
}
