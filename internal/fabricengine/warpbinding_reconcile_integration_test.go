// warpbinding_reconcile_integration_test.go covers the warp-URL binding comparison of Topology.Reconcile:
// the reads of the origin remote and the record, and the verdict over them.
// A divergent record is reported but never overwritten.
// Unwire leaves a recorded binding untouched.
//
// Every test needs a hub built through CloneHub.
// The comparison reads the warp side's real "origin" remote as CloneHub sets it up.
// hubforge.NewHub's pre-wired template does not set it up that way.
// This file therefore builds its own newClonedHubFixture on top of CloneHub.
// It reuses makeBareRemote from clone_adopt_test.go.
//
// Package fabricengine_test isolates real end-to-end git fixtures from the package's internal unit tests.
// It shares the single TestMain in testmain_test.go with every other file in this package.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// clonedHubFixture bundles a cloned test hub: its clone result, its layout, and a ready-to-use Topology.
// The two bare remote paths let tests author expected binding content and sever and restore the warp origin.
type clonedHubFixture struct {
	Result      fabricengine.CloneResult
	Layout      *lymcwd.Location
	Topology    *fabricengine.Topology
	CodeBare    string
	RecordsBare string
}

// newClonedHubFixture builds a remote-backed hub through fabricengine.CloneHub against two bare fixtures.
// It seeds the repo-wide fabric config and resolves a ready-to-use Topology and Location.
// ForceBootstrap is set because the bare weft fixture is a seeded remote, not a repo that has been a weft;
// it therefore carries no .lym-anchor of its own.
//
// The fixture leaves the board worktree clean only after a local commit.
// CloneHub never commits; only the CLI's Bolt.Commit does, so the board is dirty when CloneHub returns.
// A local stage-all commit through Bolt, with no push, closes that gap.
func newClonedHubFixture(t *testing.T) clonedHubFixture {
	t.Helper()

	fixtures := t.TempDir()
	warpBare := makeBareRemote(t, fixtures, "warpbind-warp")
	weftBare := makeBareRemote(t, fixtures, "warpbind-weft")

	cloneParent := t.TempDir()
	res, err := fabricengine.CloneHub(cloneParent, fabriclayout.CloneOptions{
		WeftURL:        filepath.ToSlash(weftBare),
		WarpURL:        filepath.ToSlash(warpBare),
		Subpath:        ".",
		ForceBootstrap: true,
		Shortname:      "tst",
	})
	if err != nil {
		t.Fatalf("CloneHub() error = %v; want nil", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(res.HubPath) })

	seedRepoWideFabricConfig(t, res.HubPath)

	l, err := lymcwd.Resolve(res.PrimeCwd)
	if err != nil {
		t.Fatalf("lymcwd.Resolve(%s): %v", res.PrimeCwd, err)
	}

	cfg, err := fabricengine.LoadConfig(configengine.Dirs{Board: fabriclayout.BoardDir(res.HubPath)})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	top := fabricengine.NewTopology(cfg)

	if _, _, err := fabricengine.NewBolt(res.BoardDir).Commit("test fixture: record anchor + repo-wide config", fabricengine.SyncOptions{}); err != nil {
		t.Fatalf("commit fixture board state: %v", err)
	}

	return clonedHubFixture{
		Result:      res,
		Layout:      l,
		Topology:    top,
		CodeBare:    warpBare,
		RecordsBare: weftBare,
	}
}

// writeAndCommitBinding overwrites boardDir's recorded warp-binding file with url and commits the change through a Bolt.
// Tests use it to author a record that differs from the warp origin in a chosen way:
// normalized-equal, divergent, or transport-identity-equal.
func writeAndCommitBinding(t *testing.T, boardDir, url string) {
	t.Helper()

	path := filepath.Join(boardDir, fabriclayout.WarpBindingFileName)
	if err := os.WriteFile(path, []byte(url+"\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if _, _, err := fabricengine.NewBolt(boardDir).Commit("test fixture: rewrite warp binding", fabricengine.SyncOptions{}); err != nil {
		t.Fatalf("commit rewritten binding at %s: %v", boardDir, err)
	}
}

// TestReconcile_DivergentRecordIsLeftUntouched asserts that a differing record is not overwritten:
// it reports "diverged" with both URLs named in the detail, and Reconcile still returns a nil error.
func TestReconcile_DivergentRecordIsLeftUntouched(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fixture := newClonedHubFixture(t)

	origin := filepath.ToSlash(fixture.CodeBare)
	divergent := origin + "-not-the-same-repo"
	writeAndCommitBinding(t, fixture.Result.BoardDir, divergent)

	result, err := fixture.Topology.Reconcile(fixture.Layout)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if result.WarpBinding != fabriclayout.WarpBindingOutcomeDiverged {
		t.Fatalf("WarpBinding = %q (detail %q); want %q", result.WarpBinding, result.WarpBindingDetail, fabriclayout.WarpBindingOutcomeDiverged)
	}
	if !strings.Contains(result.WarpBindingDetail, divergent) || !strings.Contains(result.WarpBindingDetail, origin) {
		t.Errorf("WarpBindingDetail = %q; want both %q and %q named", result.WarpBindingDetail, divergent, origin)
	}

	bindingPath := filepath.Join(fixture.Result.BoardDir, fabriclayout.WarpBindingFileName)
	data, err := os.ReadFile(bindingPath)
	if err != nil {
		t.Fatalf("read %s: %v", bindingPath, err)
	}
	if got := strings.TrimSpace(string(data)); got != divergent {
		t.Errorf("binding content = %q; want unchanged %q", got, divergent)
	}
}

// TestUnwire_LeavesWarpBindingInPlace asserts that unwire on a bound hub leaves the record on the weft side untouched.
// Unwire already leaves the anchor marker and the repo-wide config in place the same way.
// No production change is needed; the test stops a future unwire edit from deleting the record.
func TestUnwire_LeavesWarpBindingInPlace(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fixture := newClonedHubFixture(t)

	bindingPath := filepath.Join(fixture.Result.BoardDir, fabriclayout.WarpBindingFileName)
	before, err := os.ReadFile(bindingPath)
	if err != nil {
		t.Fatalf("read %s: %v", bindingPath, err)
	}

	if _, err := fabricengine.Unwire(fixture.Result.PrimeCwd, true); err != nil {
		t.Fatalf("Unwire: %v", err)
	}

	after, err := os.ReadFile(bindingPath)
	if err != nil {
		t.Fatalf("read %s after Unwire: %v", bindingPath, err)
	}
	if string(before) != string(after) {
		t.Errorf("warp binding record changed after Unwire: before %q, after %q", before, after)
	}
}
