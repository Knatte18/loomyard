// unwire_test.go tests fabricengine.Unwire, the per-worktree teardown verb.
// It covers full on-disk junction removal, including a stale junction absent from the pathspec.
// It also covers that the content behind a junction stays, and so do the exclude lines a sibling still needs.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestUnwire_RemovesOnDiskJunctionsIncludingStale proves that Unwire enumerates junctions on disk, not configured names:
// it removes every fabric junction present for the worktree, including `_other`.
// The repo-wide pathspec does not name `_other`, so a config-driven teardown would have left it behind.
// It also leaves the root scratch link and its exclude line in place, and the weft side as it was.
//
//testtiming:keep Unwire removing every on-disk fabric junction including one absent from the pathspec while the root scratch link and the weft content stay; coverage of its blocks by other tests does not show an assertion of this
func TestUnwire_RemovesOnDiskJunctionsIncludingStale(t *testing.T) {
	tiergate.Require(t, 1)
	// Serial: t.Setenv("FABRIC_SKIP_PUSH") sets a process-global variable.
	t.Setenv("FABRIC_SKIP_PUSH", "1")

	const slug = "unwire-removes-stale"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	// Set the repo-wide pathspec to "_extra", replacing the template default; Add then wires `_extra`.
	seedRepoWideExtraFabricConfig(t, l.HubPath)
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})

	warpLayout, err := lymcwd.Resolve(fabricengine.WorktreePath(l, slug))
	if err != nil {
		t.Fatalf("lymcwd.Resolve(warp): %v", err)
	}

	// Wire the desired trio (`_lym`, `.lym`, `_extra`) plus a stale name (`_other`) that is on disk but in no pathspec.
	// Unwire's on-disk scan must remove it too, unlike a teardown driven by the configured names.
	if err := fabricengine.WireJunctions(warpLayout, slug, []string{"_lym", ".lym", "_extra", "_other"}); err != nil {
		t.Fatalf("setup WireJunctions: %v", err)
	}

	want := []string{"_other", lymdirs.DotLymDirName, lymdirs.LymDirName, "_extra"}
	sort.Strings(want)

	// The dry run reports exactly what the applied run removes, and removes nothing itself.
	dry, err := fabricengine.Unwire(warpLayout.WorktreePath(), false)
	if err != nil {
		t.Fatalf("dry-run Unwire() = %v; want nil", err)
	}
	dryGot := slices.Clone(dry.JunctionsRemoved)
	sort.Strings(dryGot)
	if !slices.Equal(dryGot, want) {
		t.Errorf("dry run JunctionsRemoved (sorted) = %v; want %v", dryGot, want)
	}
	if dry.GitExclude != "reverted" {
		t.Errorf("dry run GitExclude = %q; want %q", dry.GitExclude, "reverted")
	}
	if dry.Applied {
		t.Error("dry run Applied = true; want false")
	}
	if dry.Mutated().Len() != 0 {
		t.Errorf("dry run Mutations = %v; want none", dry.Mutated().Entries())
	}
	for _, name := range want {
		link := filepath.Join(warpLayout.WorktreePath(), name)
		if _, statErr := os.Lstat(link); statErr != nil {
			t.Errorf("junction %s missing after the dry run: %v", link, statErr)
		}
	}

	// Content behind a junction, and the weft history, are what an unwire must leave alone.
	weftMarker := filepath.Join(fabricengine.WeftLymDirFor(warpLayout, slug), "marker.txt")
	if err := os.WriteFile(weftMarker, []byte("lym state"), 0o644); err != nil {
		t.Fatalf("seed weft _lym content: %v", err)
	}
	weftHead := gitkit.RevParse(t, fabricengine.RecordsWorktreePath(l, slug), "HEAD")

	res, err := fabricengine.Unwire(warpLayout.WorktreePath(), true)
	if err != nil {
		t.Fatalf("Unwire() = %v; want nil", err)
	}
	if !res.Applied {
		t.Error("applied run Applied = false; want true")
	}
	if content, err := os.ReadFile(weftMarker); err != nil || string(content) != "lym state" {
		t.Errorf("weft _lym content after Unwire = %q, %v; want it preserved", content, err)
	}
	if got := gitkit.RevParse(t, fabricengine.RecordsWorktreePath(l, slug), "HEAD"); got != weftHead {
		t.Errorf("weft HEAD after Unwire = %s; want %s, since Unwire commits nothing", got, weftHead)
	}

	got := slices.Clone(res.JunctionsRemoved)
	sort.Strings(got)
	if !slices.Equal(got, want) {
		t.Errorf("res.JunctionsRemoved (sorted) = %v; want %v", got, want)
	}

	// The applied run records one removal per junction, in directory order, and then the exclude rewrite.
	wantRecord := []fabriclayout.Mutation{
		{Kind: fabriclayout.KindLinkRemoved, Target: slug + "/.lym"},
		{Kind: fabriclayout.KindLinkRemoved, Target: slug + "/_extra"},
		{Kind: fabriclayout.KindLinkRemoved, Target: slug + "/_lym"},
		{Kind: fabriclayout.KindLinkRemoved, Target: slug + "/_other"},
		{Kind: fabriclayout.KindFileWritten, Target: filepath.Base(h.PrimeWorktree()) + "/.git/info/exclude"},
	}
	if entries := res.Mutated().Entries(); !slices.Equal(entries, wantRecord) {
		t.Errorf("applied run Mutations = %+v; want %+v", entries, wantRecord)
	}
	if res.GitExclude != "reverted" {
		t.Errorf("applied run GitExclude = %q; want %q", res.GitExclude, "reverted")
	}

	for _, name := range []string{"_other", lymdirs.DotLymDirName, lymdirs.LymDirName, "_extra"} {
		link := filepath.Join(warpLayout.WorktreePath(), name)
		if _, statErr := os.Lstat(link); !os.IsNotExist(statErr) {
			t.Errorf("junction %s still exists after Unwire (stat err: %v)", link, statErr)
		}
	}

	scratchRoot := filepath.Join(warpLayout.WorktreePath(), ".scratch")
	wantScratchTarget := filepath.Join(fabricengine.RecordsWorktreePath(warpLayout, slug), warpLayout.AnchorRel, lymdirs.DotLymDirName, "scratch")
	if raw, rawErr := fslink.RawTarget(scratchRoot); rawErr != nil || filepath.Clean(raw) != wantScratchTarget {
		t.Errorf("root .scratch after Unwire: RawTarget = %q, err %v; want a link to %q", raw, rawErr, wantScratchTarget)
	}
	if lines := gitkit.ExcludeLines(t, warpLayout.WorktreePath()); !containsLine(lines, "/.scratch") {
		t.Errorf("warp .git/info/exclude lost %q after Unwire: %v", "/.scratch", lines)
	}
}

// TestUnwire_LeavesSiblingWorktreeUndirtied pins the cross-worktree scope of Unwire.
// .git/info/exclude resolves to the repo's common gitdir.
// Unwiring one worktree must not strip the exclusion that its siblings' live junctions depend on,
// or every one of them reports untracked dirt in git status and trips Remove's no-force dirty gate.
//
// Each row unwires one pair of a hub whose prime is at ".", after the rows' pairs are re-anchored.
// The row then asserts that the prime and the kept pair report the same git status as before.
// It asserts that the kept junction lives.
// It also asserts that an anchored exclude line no sibling still needs is stripped.
func TestUnwire_LeavesSiblingWorktreeUndirtied(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const keptSlug = "unwire-sibling-kept"
	const unwiredSlug = "unwire-sibling-torn-down"

	tests := []struct {
		name          string
		unwiredAnchor string
		keptAnchor    string
		// plantBareLine writes a legacy bare `_lym` line into the exclude file beside the anchored ones.
		plantBareLine bool
		// wantStripped is the anchored exclude line the unwire must remove because no sibling links that path.
		// It is empty when no line is stripped.
		wantStripped string
	}{
		{"PairsAtTheHubAnchor", ".", ".", false, ""},
		{"UnwiredPairAloneAtItsAnchor", "sub", ".", true, "/sub/_lym"},
		{"KeptPairAtTheSameAnchor", "sub", "sub", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			l := h.Location
			for _, slug := range []string{keptSlug, unwiredSlug} {
				hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
			}
			hubforge.ReanchorPair(t, h, keptSlug, tt.keptAnchor)
			hubforge.ReanchorPair(t, h, unwiredSlug, tt.unwiredAnchor)

			keptLayout, err := lymcwd.Resolve(filepath.Join(fabricengine.WorktreePath(l, keptSlug), tt.keptAnchor))
			if err != nil {
				t.Fatalf("lymcwd.Resolve(%s): %v", keptSlug, err)
			}
			unwiredLayout, err := lymcwd.Resolve(filepath.Join(fabricengine.WorktreePath(l, unwiredSlug), tt.unwiredAnchor))
			if err != nil {
				t.Fatalf("lymcwd.Resolve(%s): %v", unwiredSlug, err)
			}

			excludePath := gitkit.Git(t, h.PrimeWorktree(), "rev-parse", "--git-path", "info/exclude")
			if !filepath.IsAbs(excludePath) {
				excludePath = filepath.Join(h.PrimeWorktree(), excludePath)
			}
			if tt.plantBareLine {
				existing, err := os.ReadFile(excludePath)
				if err != nil {
					t.Fatalf("read %s: %v", excludePath, err)
				}
				if err := os.WriteFile(excludePath, append(existing, []byte("_lym\n")...), 0o644); err != nil {
					t.Fatalf("plant the legacy bare line: %v", err)
				}
			}

			if tt.wantStripped != "" {
				if lines := gitkit.ExcludeLines(t, h.PrimeWorktree()); !containsLine(lines, tt.wantStripped) {
					t.Fatalf("setup: exclude file lacks %q before Unwire: %v", tt.wantStripped, lines)
				}
			}

			others := []string{h.PrimeWorktree(), keptLayout.WorktreePath()}
			before := make([]string, len(others))
			for i, other := range others {
				before[i] = worktreeStatusPorcelain(t, other)
			}
			if before[1] != "" {
				t.Fatalf("setup: kept worktree already dirty: %q", before[1])
			}

			if _, err := fabricengine.Unwire(unwiredLayout.AnchorPath(), true); err != nil {
				t.Fatalf("Unwire(%s): %v", unwiredSlug, err)
			}

			for i, other := range others {
				if status := worktreeStatusPorcelain(t, other); status != before[i] {
					t.Errorf("git status in %s = %q; want %q — unwiring a sibling stripped its exclude entries", other, status, before[i])
				}
			}
			if isLink, err := fslink.IsLink(fabricengine.WarpLymLinkHere(keptLayout)); err != nil || !isLink {
				t.Errorf("kept worktree's _lym junction: isLink=%v err=%v; want it still wired", isLink, err)
			}
			if tt.wantStripped != "" {
				if lines := gitkit.ExcludeLines(t, h.PrimeWorktree()); containsLine(lines, tt.wantStripped) {
					t.Errorf("exclude file still holds %q after Unwire; want the unwired pair's anchored line stripped: %v", tt.wantStripped, lines)
				}
			}
		})
	}
}

// worktreeStatusPorcelain returns the trimmed `git status --porcelain` output for the worktree at
// path, failing the test if git itself cannot run.
func worktreeStatusPorcelain(t *testing.T, path string) string {
	t.Helper()
	stdout, stderr, exitCode, err := gitexec.RunGit([]string{"status", "--porcelain"}, path)
	if err != nil {
		t.Fatalf("git status in %s: %v", path, err)
	}
	if exitCode != 0 {
		t.Fatalf("git status in %s exited %d: %s", path, exitCode, stderr)
	}
	return strings.TrimSpace(stdout)
}
