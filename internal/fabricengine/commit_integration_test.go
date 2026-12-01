// commit_integration_test.go covers Fabric.Commit's two-sided commit.
// It tests the commit flow over real repositories;
// it also covers the spawnDetachedPushFn push seam, the empty-commit rule, CommitWeft's inherited contract,
// and the secret-file refusal.
// It also covers the caller trailers CommitWithTrailers writes on the weft side alone.
// It is package fabricengine_test and reaches the unexported seams through export_test.go's ForTest shims.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// TestCommit_ResultFields runs the commit flow over a real repository pair.
// It asserts the phases the flow reads, the files it classifies and the warp commit the Warp-SHA trailer names.
// A second commit asserts the result fields and the recorded mutations of the two sides.
func TestCommit_ResultFields(t *testing.T) {
	tiergate.Require(t, 1)
	// Serial: SwapPushRecorderForTest sets the package-level spawnDetachedPushFn.
	f, warpPath, weftPath := fabricengine.NewCommitFixtureForTest(t)
	fabricengine.SwapPushRecorderForTest(t)
	files := []string{"README", "_lym/config.yaml"}

	fabricengine.WriteWarpFileForTest(t, warpPath, "README", "first warp change")
	fabricengine.WriteWeftConfigContentForTest(t, weftPath, "first weft change")
	snapshot, err := fabricengine.CommitSnapshotForTest(f, files, "flow commit", nil, fabricengine.SyncOptions{})
	if err != nil {
		t.Fatalf("CommitSnapshotForTest() error = %v", err)
	}
	if want := []fabriccore.Phase{fabriccore.PhasePreLock, fabriccore.PhaseUnderLock}; !slices.Equal(snapshot.Phases, want) {
		t.Errorf("phases = %v; want %v", snapshot.Phases, want)
	}
	facts := snapshot.Commit
	if !slices.Equal(facts.WarpFiles, files[:1]) || !slices.Equal(facts.WeftFiles, files[1:]) {
		t.Errorf("classified files = %v and %v; want %v and %v", facts.WarpFiles, facts.WeftFiles, files[:1], files[1:])
	}
	warpHead := fabricengine.CurrentSHAForTest(t, warpPath)
	if facts.WarpSHA != warpHead {
		t.Errorf("warp commit = %q; want the warp HEAD %q", facts.WarpSHA, warpHead)
	}
	weftMessage := fabricengine.CommitMessageAtForTest(t, weftPath, fabricengine.CurrentSHAForTest(t, weftPath))
	if got, _ := fabriccore.TrailerValue(weftMessage, fabriclayout.WarpSHATrailerKey); got != warpHead {
		t.Errorf("weft commit's Warp-SHA = %q; want %q", got, warpHead)
	}
	if _, ok := fabriccore.TrailerValue(fabricengine.CommitMessageAtForTest(t, warpPath, warpHead), fabriclayout.WarpSHATrailerKey); ok {
		t.Errorf("warp commit %s carries a Warp-SHA trailer; want none", warpHead)
	}

	fabricengine.WriteWarpFileForTest(t, warpPath, "README", "second warp change")
	fabricengine.WriteWeftConfigContentForTest(t, weftPath, "second weft change")
	result, err := f.Commit(files, "two-sided commit", nil, fabricengine.SyncOptions{})
	if err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	warpSHA, weftSHA := fabricengine.CurrentSHAForTest(t, warpPath), fabricengine.CurrentSHAForTest(t, weftPath)
	if !result.WarpCommitted || !result.WeftCommitted || result.WarpSHA != warpSHA || result.WeftSHA != weftSHA {
		t.Errorf("Commit() = %+v; want both sides committed at %s and %s", result, warpSHA, weftSHA)
	}
	wantMutations := []fabriclayout.Mutation{
		{Kind: fabriclayout.KindCommitCreated, Target: filepath.Base(warpPath), Detail: warpSHA},
		{Kind: fabriclayout.KindCommitCreated, Target: filepath.Base(weftPath), Detail: weftSHA},
	}
	if got := result.Mutations.Entries(); !slices.Equal(got, wantMutations) {
		t.Errorf("Commit() mutations = %+v; want %+v", got, wantMutations)
	}
}

// TestCommit_InvokesPushRecorder asserts that a successful two-sided Fabric.Commit calls spawnDetachedPushFn once.
// Its subtests check the push request, and that an unresolvable prime spawns no push and lands no commit.
func TestCommit_InvokesPushRecorder(t *testing.T) {
	tiergate.Require(t, 1)
	// Serial: SwapPushRecorderForTest sets the package-level spawnDetachedPushFn.
	t.Run("PrimePushesRecordsSideOnly", func(t *testing.T) {
		// The plain fixture is a single repo, so its warp worktree is the prime.
		f, warpPath, weftPath := fabricengine.NewCommitFixtureForTest(t)
		recorder := fabricengine.SwapPushRecorderForTest(t)

		fabricengine.WriteWarpFileForTest(t, warpPath, "README", "warp change")
		fabricengine.WriteWeftConfigContentForTest(t, weftPath, "weft change")

		if _, err := f.Commit([]string{"README", "_lym/config.yaml"}, "two-sided commit", nil, fabricengine.SyncOptions{}); err != nil {
			t.Fatalf("Commit() error = %v", err)
		}

		calls := recorder.Calls()
		if len(calls) != 1 {
			t.Fatalf("push recorder invocation count = %d; want 1 (calls: %+v)", len(calls), calls)
		}
		// The push request names the records worktree of the warp location, not the weft repo at weftPath.
		warpLocation, err := lymcwd.ResolveWorktree(warpPath)
		if err != nil {
			t.Fatalf("ResolveWorktree: %v", err)
		}
		wantWeft := fabricengine.RecordsWorktree(warpLocation)
		if calls[0].WarpPath != "" || calls[0].WeftPath != wantWeft {
			t.Errorf("push recorder called with (%q, %q); want (%q, %q)", calls[0].WarpPath, calls[0].WeftPath, "", wantWeft)
		}
	})

	t.Run("TaskPairPushesBothSides", func(t *testing.T) {
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
		pairLocation, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(hubforge.TemplatePairSlug))
		if err != nil {
			t.Fatalf("ResolveWorktree: %v", err)
		}
		f, err := fabricengine.Open(pairLocation)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		recorder := fabricengine.SwapPushRecorderForTest(t)

		fabricengine.WriteWarpFileForTest(t, h.PairCodeWorktree(hubforge.TemplatePairSlug), "pair-file.txt", "warp change")

		if _, err := f.Commit([]string{"pair-file.txt"}, "pair commit", nil, fabricengine.SyncOptions{}); err != nil {
			t.Fatalf("Commit() error = %v", err)
		}

		calls := recorder.Calls()
		if len(calls) != 1 {
			t.Fatalf("push recorder invocation count = %d; want 1 (calls: %+v)", len(calls), calls)
		}
		if calls[0].WarpPath != h.PairCodeWorktree(hubforge.TemplatePairSlug) || calls[0].WeftPath != h.PairRecordsSibling(hubforge.TemplatePairSlug) {
			t.Errorf("push recorder called with (%q, %q); want (%q, %q)", calls[0].WarpPath, calls[0].WeftPath, h.PairCodeWorktree(hubforge.TemplatePairSlug), h.PairRecordsSibling(hubforge.TemplatePairSlug))
		}
	})

	t.Run("UnresolvablePrimeFailsBeforeCommitting", func(t *testing.T) {
		f, warpPath, _ := fabricengine.NewCommitFixtureForTest(t)
		recorder := fabricengine.SwapPushRecorderForTest(t)
		// An anchor naming a subdirectory absent from the worktree makes the worktree list read fail in the anchor path.
		writeFabricAnchor(t, warpPath, "absent/subdir")
		headBefore := gitkit.RevParse(t, warpPath, "HEAD")
		fabricengine.WriteWarpFileForTest(t, warpPath, "README", "warp change")

		result, err := f.Commit([]string{"README"}, "unresolvable prime", nil, fabricengine.SyncOptions{})

		if err == nil || !strings.Contains(err.Error(), "resolve main worktree") {
			t.Fatalf("Commit() error = %v; want one carrying %q", err, "resolve main worktree")
		}
		if result.Committed() || gitkit.RevParse(t, warpPath, "HEAD") != headBefore {
			t.Errorf("Commit() landed a commit despite the error: %+v", result)
		}
		if len(recorder.Calls()) != 0 {
			t.Errorf("push recorder invoked %d times; want none", len(recorder.Calls()))
		}
	})
}

// writeFabricAnchor writes anchor as the .lym-anchor marker in the records sibling of the worktree at warpPath.
// A later lymcwd.ResolveWorktree call then resolves the anchor instead of falling back to a cwd-derived ".".
// The writeAnchor helper in lymcwd_test.go cannot be imported across packages, so this copy duplicates it.
func writeFabricAnchor(t *testing.T, warpPath, anchor string) {
	t.Helper()

	recordsDir := weftname.SiblingPath(filepath.Dir(warpPath), filepath.Base(warpPath))
	if err := os.MkdirAll(recordsDir, 0o755); err != nil {
		t.Fatalf("mkdir records dir: %v", err)
	}
	anchorPath := filepath.Join(recordsDir, lymcwd.AnchorFileName)
	if err := os.WriteFile(anchorPath, []byte(anchor), 0o644); err != nil {
		t.Fatalf("write %s: %v", anchorPath, err)
	}
}

// newUnbornWeftRepo creates an isolated git repo on branch main with no commits, so its HEAD is unborn.
// A plain weft fixture and a real hub's weft worktree both carry commits, so neither can reach this state.
func newUnbornWeftRepo(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	gitkit.MustRun(t, dir, "git", "init", "-q", "-b", "main")
	gitkit.MustRun(t, dir, "git", "config", "user.email", "test@test.com")
	gitkit.MustRun(t, dir, "git", "config", "user.name", "Test")
	return dir
}

// The "did not match any files" fallback in commitWeftLocked, combined with tags, has no test in this file.
// weftPathspecFilter pre-checks the pathspec with the same git semantics StageAndCommit's git add uses,
// so the fallback is defense-in-depth for other StageAndCommit callers and cannot be forced from these tests.

// TestCommit_UnbornWeftHEAD_WithTags_LandsAsRootCommit covers an unborn weft HEAD with snapshot tags.
// The call lands an empty commit as weft's root commit, carrying its Warp-SHA and Snapshot trailers.
func TestCommit_UnbornWeftHEAD_WithTags_LandsAsRootCommit(t *testing.T) {
	tiergate.Require(t, 1)
	// Serial: SwapPushRecorderForTest sets the package-level spawnDetachedPushFn.
	warpPath := fabricengine.NewPlainWarpRepoForTest(t)
	weftPath := newUnbornWeftRepo(t)
	fabricengine.SeedFabricConfigForTest(t, warpPath)
	f := fabricengine.NewFabricForTest(t, warpPath, weftPath)
	fabricengine.SwapPushRecorderForTest(t)

	warpHEAD := fabricengine.CurrentSHAForTest(t, warpPath)

	result, err := f.Commit(nil, "unborn weft, tags only", []string{"raddle"}, fabricengine.SyncOptions{})
	if err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	if !result.WeftCommitted || result.WeftSHA == "" {
		t.Fatalf("Commit() = %+v; want an empty weft commit to have landed as weft's root commit", result)
	}

	msg := fabricengine.CommitMessageAtForTest(t, weftPath, result.WeftSHA)
	wantTrailer := fabriclayout.WarpSHATrailerKey + ": " + warpHEAD
	if !strings.Contains(msg, wantTrailer) {
		t.Errorf("root weft commit message = %q; want it to contain %q", msg, wantTrailer)
	}
	if !strings.Contains(msg, fabriclayout.SnapshotTrailerKey+": raddle") {
		t.Errorf("root weft commit message = %q; want it to contain the Snapshot trailer", msg)
	}

	got, err := fabricengine.SnapshotWarpSHAForTest(f, "raddle")
	if err != nil {
		t.Fatalf("SnapshotWarpSHAForTest() error = %v", err)
	}
	if got != warpHEAD {
		t.Errorf("SnapshotWarpSHAForTest() = %q; want %q", got, warpHEAD)
	}
}

// TestCommit_InvalidTag_OtherwiseEmpty_NothingCommitted pins that validation survives the empty-commit path.
// `fabriccore.AppendSnapshotTrailers` validates every tag before it appends any.
// An invalid tag on an otherwise empty call fails before anything is staged or committed, on either side.
func TestCommit_InvalidTag_OtherwiseEmpty_NothingCommitted(t *testing.T) {
	tiergate.Require(t, 1)
	// Serial: it swaps the package-level `spawnDetachedPushFn` hook, so it must not run in parallel.
	f, warpPath, _ := fabricengine.NewCommitFixtureForTest(t)
	fabricengine.SwapPushRecorderForTest(t)

	preWarpSHA := fabricengine.CurrentSHAForTest(t, warpPath)
	preWeftSHA, err := fabricengine.WeftForTest(f).CurrentSHA()
	if err != nil {
		t.Fatalf("Weft.CurrentSHA() error = %v", err)
	}

	_, err = f.Commit(nil, "invalid tag commit", []string{"bad tag with spaces"}, fabricengine.SyncOptions{})
	var invalidTagErr *fabriccore.ErrInvalidSnapshotTag
	if !errors.As(err, &invalidTagErr) {
		t.Fatalf("Commit() error = %v; want *fabriccore.ErrInvalidSnapshotTag via errors.As", err)
	}

	postWarpSHA := fabricengine.CurrentSHAForTest(t, warpPath)
	postWeftSHA, err := fabricengine.WeftForTest(f).CurrentSHA()
	if err != nil {
		t.Fatalf("Weft.CurrentSHA() error = %v", err)
	}
	if postWarpSHA != preWarpSHA {
		t.Errorf("warp HEAD changed from %q to %q; want unchanged", preWarpSHA, postWarpSHA)
	}
	if postWeftSHA != preWeftSHA {
		t.Errorf("weft HEAD changed from %q to %q; want unchanged", preWeftSHA, postWeftSHA)
	}
}

// TestCommitWithTrailers pins that the caller's trailers end the weft commit's message after its Warp-SHA trailer.
// The warp commit carries none of them, and an invalid trailer commits nothing on either side.
func TestCommitWithTrailers(t *testing.T) {
	tiergate.Require(t, 1)
	// Serial: SwapPushRecorderForTest sets the package-level spawnDetachedPushFn.
	t.Run("TrailersEndTheWeftMessageOnly", func(t *testing.T) {
		f, warpPath, weftPath := fabricengine.NewCommitFixtureForTest(t)
		fabricengine.SwapPushRecorderForTest(t)
		fabricengine.WriteWarpFileForTest(t, warpPath, "README", "warp change")
		fabricengine.WriteWeftConfigContentForTest(t, weftPath, "weft change")

		trailers := []fabriclayout.Trailer{{Key: fabriclayout.TransitionTrailerKey, Value: "run-1"}}
		result, err := f.CommitWithTrailers([]string{"README", "_lym/config.yaml"}, "trailer commit", trailers, fabricengine.SyncOptions{})
		if err != nil {
			t.Fatalf("CommitWithTrailers() error = %v", err)
		}
		if !result.WarpCommitted || !result.WeftCommitted {
			t.Fatalf("CommitWithTrailers() = %+v; want both sides committed", result)
		}

		weftMessage := strings.TrimSpace(fabricengine.CommitMessageAtForTest(t, weftPath, result.WeftSHA))
		wantTail := fabriclayout.WarpSHATrailerKey + ": " + result.WarpSHA + "\n" + fabriclayout.TransitionTrailerKey + ": run-1"
		if !strings.HasSuffix(weftMessage, wantTail) {
			t.Errorf("weft commit message = %q; want it to end with %q", weftMessage, wantTail)
		}
		if warpMessage := fabricengine.CommitMessageAtForTest(t, warpPath, result.WarpSHA); strings.Contains(warpMessage, fabriclayout.TransitionTrailerKey) {
			t.Errorf("warp commit message = %q; want no %s trailer", warpMessage, fabriclayout.TransitionTrailerKey)
		}
	})

	t.Run("UnchangedWeftFilesStillLandACommitCarryingTheTrailers", func(t *testing.T) {
		f, _, weftPath := fabricengine.NewCommitFixtureForTest(t)
		fabricengine.SwapPushRecorderForTest(t)
		preWeftSHA := fabricengine.CurrentSHAForTest(t, weftPath)

		trailers := []fabriclayout.Trailer{{Key: fabriclayout.TransitionTrailerKey, Value: "run-1"}}
		result, err := f.CommitWithTrailers([]string{"_lym/config.yaml"}, "trailer commit", trailers, fabricengine.SyncOptions{})
		if err != nil {
			t.Fatalf("CommitWithTrailers() error = %v", err)
		}
		if !result.WeftCommitted || result.WeftSHA == "" || result.WeftSHA == preWeftSHA {
			t.Fatalf("CommitWithTrailers() = %+v; want an empty weft commit above %s", result, preWeftSHA)
		}

		weftMessage := strings.TrimSpace(fabricengine.CommitMessageAtForTest(t, weftPath, result.WeftSHA))
		if wantTail := fabriclayout.TransitionTrailerKey + ": run-1"; !strings.HasSuffix(weftMessage, wantTail) {
			t.Errorf("weft commit message = %q; want it to end with %q", weftMessage, wantTail)
		}
	})

	t.Run("AnInvalidTrailerCommitsNothing", func(t *testing.T) {
		f, warpPath, weftPath := fabricengine.NewCommitFixtureForTest(t)
		fabricengine.SwapPushRecorderForTest(t)
		fabricengine.WriteWarpFileForTest(t, warpPath, "README", "warp change")
		fabricengine.WriteWeftConfigContentForTest(t, weftPath, "weft change")
		preWarpSHA := fabricengine.CurrentSHAForTest(t, warpPath)
		preWeftSHA := fabricengine.CurrentSHAForTest(t, weftPath)

		for _, trailer := range []fabriclayout.Trailer{{Key: "Bad Key", Value: "run-1"}, {Key: fabriclayout.TransitionTrailerKey, Value: "run-1\nInjected: x"}} {
			result, err := f.CommitWithTrailers([]string{"README", "_lym/config.yaml"}, "trailer commit", []fabriclayout.Trailer{trailer}, fabricengine.SyncOptions{})
			if err == nil || result.Committed() {
				t.Errorf("CommitWithTrailers(%+v) = %+v, %v; want a refusal that commits nothing", trailer, result, err)
			}
		}
		if got := fabricengine.CurrentSHAForTest(t, warpPath); got != preWarpSHA {
			t.Errorf("warp HEAD moved from %s to %s; want it unchanged", preWarpSHA, got)
		}
		if got := fabricengine.CurrentSHAForTest(t, weftPath); got != preWeftSHA {
			t.Errorf("weft HEAD moved from %s to %s; want it unchanged", preWeftSHA, got)
		}
	})
}

// TestCommit_DirtyWeftIndex_UnchangedContentWithTags_SurfacesPartialCommitError pins the no-op-becomes-error case.
// An aborted earlier run leaves unrelated content staged in the weft index.
// The combined write lock serializes callers against that content but does not clean it up.
// A tagged commit whose pathspec content is unchanged reaches the `!committed` fall-through and calls `CommitEmpty`.
// The dirty-index pre-check in `CommitEmpty` refuses with `gitrepo.ErrIndexNotEmpty`.
// That refusal must surface as a `*fabricengine.PartialCommitError` with WeftCommitted=false.
// The warp commit that already landed stands and is still pushed.
func TestCommit_DirtyWeftIndex_UnchangedContentWithTags_SurfacesPartialCommitError(t *testing.T) {
	tiergate.Require(t, 1)
	// Serial: it swaps the package-level `spawnDetachedPushFn` hook, so it must not run in parallel.
	f, warpPath, weftPath := fabricengine.NewCommitFixtureForTest(t)
	recorder := fabricengine.SwapPushRecorderForTest(t)

	fabricengine.WriteWarpFileForTest(t, warpPath, "README", "warp change")

	// The staged file is unrelated to this call's pathspec, so the pathspec-scoped diff in StageAndCommit never sees it.
	// CommitEmpty's unscoped `diff --cached --quiet` does.
	if err := os.WriteFile(filepath.Join(weftPath, "leftover.txt"), []byte("staged by an aborted earlier run"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	gitkit.MustRun(t, weftPath, "git", "add", "leftover.txt")

	// `_lym/config.yaml` stays at its fixture-default content, so the weft-side StageAndCommit reports committed=false.
	// The empty-commit rule's `!committed` fall-through then fires.
	result, err := f.Commit([]string{"README", "_lym/config.yaml"}, "dirty index, tagged", []string{"raddle"}, fabricengine.SyncOptions{})
	if err == nil {
		t.Fatal("Commit() error = nil; want an error (CommitEmpty should refuse on the dirty index)")
	}

	var partialErr *fabricengine.PartialCommitError
	if !errors.As(err, &partialErr) {
		t.Fatalf("Commit() error = %v; want *fabricengine.PartialCommitError via errors.As", err)
	}
	if fabricengine.PartialCommitErrorWeftCommittedForTest(partialErr) {
		t.Errorf("fabricengine.PartialCommitError.weftCommitted = true; want false (CommitEmpty refused, nothing landed)")
	}
	if !errors.Is(err, gitrepo.ErrIndexNotEmpty) {
		t.Errorf("Commit() error = %v; want errors.Is(err, gitrepo.ErrIndexNotEmpty)", err)
	}

	if !result.WarpCommitted || result.WarpSHA == "" {
		t.Errorf("Commit() = %+v; want the warp commit to stand", result)
	}
	if result.WeftCommitted {
		t.Errorf("Commit() = %+v; want WeftCommitted=false", result)
	}

	if len(recorder.Calls()) != 1 {
		t.Errorf("push recorder invocation count = %d; want 1 (the durable warp commit should still be pushed)", len(recorder.Calls()))
	}
}

// TestCommitWeft_PathspecMatchesNothing_WithTags_LandsEmptyCommit pins that CommitWeft lands the empty commit.
// The empty-commit rule is part of CommitWeft's own contract.
// It is called with a pathspec that matches nothing and one snapshot tag.
//
//testtiming:keep CommitWeft called directly with a pathspec matching nothing and one tag landing the empty commit as its own contract; coverage of its blocks by other tests does not show an assertion of this
func TestCommitWeft_PathspecMatchesNothing_WithTags_LandsEmptyCommit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	warpPath := fabricengine.NewPlainWarpRepoForTest(t)
	weftFixture := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	f := fabricengine.NewFabricForTest(t, warpPath, weftFixture.PrimeRecords())

	sha, committed, err := fabricengine.CommitWeftForTest(f, []string{"doesnotexist"}, fabriclayout.DefaultCommitMessage, fabricengine.SyncOptions{}, "raddle")
	if err != nil {
		t.Fatalf("commitWeft() error = %v", err)
	}
	if !committed || sha == "" {
		t.Fatalf("commitWeft() = (%q, %v); want an empty commit to have landed", sha, committed)
	}

	warpSHA := fabricengine.CurrentSHAForTest(t, warpPath)
	msg := fabricengine.CommitMessageAtForTest(t, weftFixture.PrimeRecords(), sha)
	wantWarpTrailer := fabriclayout.WarpSHATrailerKey + ": " + warpSHA
	if !strings.Contains(msg, wantWarpTrailer) {
		t.Errorf("commit message = %q; want it to contain %q", msg, wantWarpTrailer)
	}
	if !strings.Contains(msg, fabriclayout.SnapshotTrailerKey+": raddle") {
		t.Errorf("commit message = %q; want it to contain the Snapshot trailer", msg)
	}
}

// TestCommit_SecretPath_RefusedAndCommitsNothing asserts that adding a secret file on either side fails Fabric.Commit.
// The error names the path with the shipped pattern it matched and the way forward.
// Nothing lands on either side.
func TestCommit_SecretPath_RefusedAndCommitsNothing(t *testing.T) {
	tiergate.Require(t, 1)
	// Serial: it swaps the package-level `spawnDetachedPushFn` hook, so it must not run in parallel.
	tests := []struct {
		name    string
		path    string
		pattern string
		weft    bool
		// hubFabricKeys is appended to the hub's fabric.yaml before the call.
		hubFabricKeys string
	}{
		{"Warp", "id_rsa", "id_rsa", false, ""},
		{"Weft", "_lym/.env", ".env", true, ""},
		{"HubPattern", "tls/server.key", "*.key", false, "secret_paths: \"*.key\"\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, warpPath, weftPath := fabricengine.NewCommitFixtureForTest(t)
			fabricengine.SwapPushRecorderForTest(t)
			if tt.hubFabricKeys != "" {
				fabricConfig := configengine.ConfigFile(fabriclayout.BoardDir(filepath.Dir(warpPath)), "fabric")
				content := "branch_prefix: \"\"\npathspec: _lym _extra\n" + tt.hubFabricKeys
				if err := os.WriteFile(fabricConfig, []byte(content), 0o644); err != nil {
					t.Fatalf("write %s: %v", fabricConfig, err)
				}
			}

			root := warpPath
			if tt.weft {
				root = weftPath
			}
			secretFile := filepath.Join(root, filepath.FromSlash(tt.path))
			if err := os.MkdirAll(filepath.Dir(secretFile), 0o755); err != nil {
				t.Fatalf("create the directory of %s: %v", secretFile, err)
			}
			if err := os.WriteFile(secretFile, []byte("TOKEN=secret\n"), 0o644); err != nil {
				t.Fatalf("write %s: %v", secretFile, err)
			}
			warpSHABefore := fabricengine.CurrentSHAForTest(t, warpPath)
			weftSHABefore := fabricengine.CurrentSHAForTest(t, weftPath)

			result, err := f.Commit([]string{tt.path}, "should never land", nil, fabricengine.SyncOptions{})
			if err == nil {
				t.Fatalf("Commit(%q) error = nil; want the secret-file refusal", tt.path)
			}
			for _, want := range []string{tt.path + " (pattern " + tt.pattern + ")", "way forward: delete each named file"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Commit(%q) error = %q; want it to contain %q", tt.path, err.Error(), want)
				}
			}
			if result.WarpCommitted || result.WeftCommitted {
				t.Errorf("Commit(%q) = %+v; want nothing committed on either side", tt.path, result)
			}
			if got := fabricengine.CurrentSHAForTest(t, warpPath); got != warpSHABefore {
				t.Errorf("warp HEAD moved from %s to %s; want it unchanged by a refused call", warpSHABefore, got)
			}
			if got := fabricengine.CurrentSHAForTest(t, weftPath); got != weftSHABefore {
				t.Errorf("weft HEAD moved from %s to %s; want it unchanged by a refused call", weftSHABefore, got)
			}
			for side, checkout := range map[string]string{"warp": warpPath, "weft": weftPath} {
				if staged := strings.TrimSpace(gitkit.Git(t, checkout, "diff", "--cached", "--name-only")); staged != "" {
					t.Errorf("%s index holds %q after a refused call; want nothing staged", side, staged)
				}
			}
		})
	}
}
