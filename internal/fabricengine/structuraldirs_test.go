// structuraldirs_test.go covers fabriclayout.StructuralCommittedDirs and fabriclayout.StructuralNeverCommittedDirs.
// It runs them over a hand-built Config.
// It checks the name-sets built on them: wired, pathspec and commit-routing, and slug reservation.
// Any two of these three can pass while the third is broken, so all three are tested together in this file.

package fabricengine

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// wiredNamesFromConfig returns the wired name-set for cfg: the structural directories plus cfg's pathspec directories.
// Hub-reserved names are filtered from the pathspec, and duplicates are removed.
// It does no file I/O, so a hand-built Config needs no fixture on disk.
func wiredNamesFromConfig(cfg Config) []string {
	return fabriccore.JunctionNames(cfg.Dirs())
}

// TestStructuralNameSets_ForAConfigNamingNeitherStructuralDirectory asserts the following:
// The wired name-set always contains `_lym`, which arrives structurally, not from config,
// so an empty or unrelated pathspec cannot remove it.
// The pathspec/commit-routing set always contains `_lym` but never `.lym`:
// A `.lym` in it would make fabriclayout.ClassifyPaths or Commit put never-committed content in the weft-side commit.
// The wired name-set does contain `.lym`, since fabriclayout.StructuralNeverCommittedDirs is folded in;
// the routing set never does.
// That asymmetry is deliberate.
// `.lym` is refused as a worktree slug even when the caller-supplied junctionNames argument is empty.
// The refusal comes from the fabriclayout.StructuralNeverCommittedDirs union in IsReservedHubName.
// It does not depend on what a config wires.
//
//testtiming:keep _lym always wired and routed, .lym wired but never routed, .lym refused as a slug; coverage of its blocks by other tests does not show an assertion of this
func TestStructuralNameSets_ForAConfigNamingNeitherStructuralDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	cfg := Config{Pathspec: "_extra"}

	wired := wiredNamesFromConfig(cfg)
	if !slices.Contains(wired, "_lym") {
		t.Errorf("wiredNamesFromConfig(%+v) = %v; want it to contain %q", cfg, wired, "_lym")
	}
	if !slices.Contains(wired, ".lym") {
		t.Errorf("wiredNamesFromConfig(%+v) = %v; want it to contain %q", cfg, wired, ".lym")
	}

	routing := pathspecNames(cfg)
	if !slices.Contains(routing, "_lym") {
		t.Errorf("pathspecNames(%+v) = %v; want it to contain %q", cfg, routing, "_lym")
	}
	if slices.Contains(routing, ".lym") {
		t.Errorf("pathspecNames(%+v) = %v; want it to NEVER contain %q", cfg, routing, ".lym")
	}

	if !fabriclayout.IsReservedHubName(".lym", nil) {
		t.Errorf("IsReservedHubName(%q, nil) = false; want true", ".lym")
	}
}
