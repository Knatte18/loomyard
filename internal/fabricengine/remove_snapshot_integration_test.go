// remove_snapshot_integration_test.go covers the seam between Remove's snapshot and the actions it runs.
// Both tests set package-global hooks, so neither is parallel.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// mutationLines renders a mutation record one "kind target" line per entry.
func mutationLines(record fabriclayout.Mutations) []string {
	var lines []string
	for _, m := range record.Entries() {
		lines = append(lines, fmt.Sprintf("%s %s", m.Kind, m.Target))
	}
	return lines
}

func TestRemove_Snapshot(t *testing.T) {
	tiergate.Require(t, 1)

	const slug = "remove-snapshot"
	const rel = "_lym/record.txt"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	weftRoot := mustRecordsRepoRoot(t, l)
	weftBranch := fabriclayout.RecordsBranchName(slug)

	t.Run("AReservedSlugIsRefusedFirst", func(t *testing.T) {
		marker := filepath.Join(l.HubPath, lymdirs.DotLymDirName, "keep-me")
		writeFile(t, marker, "keep\n")
		if _, err := h.Topology.Remove(l, lymdirs.DotLymDirName, true, false, ""); !errors.Is(err, fabricengine.ErrInvalidSlug) {
			t.Errorf("Remove(%q) error = %v; want it to wrap ErrInvalidSlug", lymdirs.DotLymDirName, err)
		}
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("the refused Remove destroyed %s: %v", marker, err)
		}
	})

	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{})
	writeFile(t, filepath.Join(fabricengine.RecordsWorktreePath(l, slug), filepath.FromSlash(rel)), "run record\n")
	tipBefore := gitkit.RevParse(t, weftRoot, weftBranch)

	snapshot, err := fabricengine.RemoveSnapshotForTest(h.Topology, l, slug, false, true)
	if err != nil {
		t.Fatalf("RemoveSnapshotForTest: %v", err)
	}
	if want := []fabriccore.Phase{fabriccore.PhasePreLock, fabriccore.PhaseUnderLock}; !slices.Equal(snapshot.Phases, want) {
		t.Errorf("phases = %v; want %v", snapshot.Phases, want)
	}
	facts := snapshot.Remove
	wantPair := fabriccore.PairFacts{TaskWorktree: true, SiblingWorktree: true, TaskBranch: true, SiblingBranch: true, WarpBranch: slug}
	if facts.Pair != wantPair {
		t.Errorf("Pair = %+v; want %+v", facts.Pair, wantPair)
	}
	if !facts.RecordsHasOrigin || facts.RecordsTip != tipBefore || !slices.Contains(facts.RecordPaths, lymdirs.LymDirName) {
		t.Errorf("RecordsHasOrigin = %v, RecordsTip = %q, RecordPaths = %v; want an origin, the tip %s and the records directory",
			facts.RecordsHasOrigin, facts.RecordsTip, facts.RecordPaths, tipBefore)
	}
	if want := gitkit.Git(t, l.WorktreePath(), "rev-parse", "--abbrev-ref", "HEAD"); facts.ParentBranch != strings.TrimSpace(want) {
		t.Errorf("ParentBranch = %q; want %q", facts.ParentBranch, strings.TrimSpace(want))
	}

	var events []string
	defer fabricengine.SetHousekeepHookForTest(func(string) { events = append(events, "housekeeping") })()
	defer fabricengine.SetTeardownChildReadHookForTest(func() {
		held, acquired, err := lock.TryAcquireReadLock(fabriclayout.TeardownLockPath(h.Path, slug))
		if err != nil {
			t.Errorf("try the teardown lock: %v", err)
			return
		}
		if acquired {
			_ = held.Release()
		}
		events = append(events, fmt.Sprintf("child read, lock held %t", !acquired))
	})()

	res, err := h.Topology.Remove(l, slug, false, true, "")
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}

	if want := []string{"housekeeping", "child read, lock held true"}; !slices.Equal(events, want) {
		t.Errorf("events = %q; want %q", events, want)
	}
	for _, path := range []string{fabricengine.WorktreePath(l, slug), fabricengine.RecordsWorktreePath(l, slug)} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s still present after Remove: %v", path, err)
		}
	}
	if gitkit.BranchExists(t, l.WorktreePath(), slug) || gitkit.BranchExists(t, weftRoot, weftBranch) || gitkit.BranchExists(t, h.RecordsBare, weftBranch) {
		t.Errorf("a branch of the removed pair is left")
	}
	tip := tagTargetAt(t, h.RecordsBare, res.ArchiveTag)
	if tip == tipBefore || res.ArchiveTag != fabriclayout.ArchiveTagName(slug, tip) {
		t.Errorf("origin tag %q points at %q; want the tag of the post-commit tip", res.ArchiveTag, tip)
	}
	for _, root := range []string{h.RecordsBare, weftRoot} {
		if tags := archiveTagsAt(t, root); !slices.Equal(tags, []string{res.ArchiveTag}) {
			t.Errorf("archive tags in %s = %v; want exactly [%s]", root, tags, res.ArchiveTag)
		}
	}
	wantMutations := []string{
		"commit_created " + slug + "-weft",
		"link_removed " + slug + "/.lym",
		"link_removed " + slug + "/_lym",
		"link_removed " + slug + "/.scratch",
		"worktree_removed " + slug,
		"worktree_removed " + slug + "-weft",
		"branch_deleted " + weftBranch,
		"branch_deleted " + slug,
		"tag_pushed warp-bare-weft",
		"remote_branch_deleted " + weftBranch,
		"remote_branch_deleted " + slug,
		"file_written warp-bare.code-workspace",
	}
	if got := mutationLines(res.Mutations); !slices.Equal(got, wantMutations) {
		t.Errorf("mutations = %q; want %q", got, wantMutations)
	}
}

// TestRemove_RefusesATargetThatTurnedDirtyAfterTheSnapshot writes into the task worktree once it was read clean:
// the worktree removal's own dirtiness check refuses.
func TestRemove_RefusesATargetThatTurnedDirtyAfterTheSnapshot(t *testing.T) {
	tiergate.Require(t, 1)

	const slug = "remove-turned-dirty"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{})
	defer fabricengine.SetRemoveAfterLockHookForTest(func() error {
		writeFile(t, filepath.Join(fabricengine.WorktreePath(l, slug), "late.txt"), "written after the snapshot\n")
		return nil
	})()

	_, err := h.Topology.Remove(l, slug, false, false, "")
	if _, refused := fabricengine.RefusalOf(err); !refused {
		t.Fatalf("Remove error = %v; want the destructive gate's refusal", err)
	}
	requirePairIntact(t, h, slug)
}
