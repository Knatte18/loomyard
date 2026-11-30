// junction_pattern_integration_test.go covers junction wiring, health, and unwiring in a repository with two junctions:
// _lym and a second, non-_lym junction.
// It checks the health of each site: reconcile, status, and drift.
// Wiring materialises a missing weft target and succeeds again over it.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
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

// extraFabricConfigYAML is the repo-wide fabric.yaml override that tests seed.
// It names "_extra" as the pathspec, instead of the default from fabricengine.ConfigTemplate().
// Production code that consumes RepoWiredNames reads fabric.yaml to decide which optional junction it expects wired.
// A test that wires "_extra" with WireJunctions must also set RepoWiredNames to "_extra" to match the disk.
// A case seeds the file with hubforge.SeedFabricConfig, or with seedRepoWideExtraFabricConfig.
const extraFabricConfigYAML = "branch_prefix: \"\"\npathspec: _extra\n"

// seedRepoWideExtraFabricConfig overwrites the repo-wide fabric.yaml at fabriclayout.BoardDir(hub)
// with extraFabricConfigYAML.
// It takes a bare hub path rather than a *hubforge.Hub.
func seedRepoWideExtraFabricConfig(t testing.TB, hub string) {
	t.Helper()

	boardDir := fabriclayout.BoardDir(hub)
	if err := os.MkdirAll(configengine.ConfigDir(boardDir), 0o755); err != nil {
		t.Fatalf("mkdir repo-wide config dir: %v", err)
	}
	configPath := configengine.ConfigFile(boardDir, "fabric")
	if err := os.WriteFile(configPath, []byte(extraFabricConfigYAML), 0o644); err != nil {
		t.Fatalf("write repo-wide fabric config: %v", err)
	}
}

// TestWireJunctions_MaterialisesMissingWeftTarget checks that seedLymJunction creates a missing weft-side target.
// The junction then resolves at once.
// A second WireJunctions call on the same worktree must also succeed, as the checkout and reconcile path needs.
//
//testtiming:keep WireJunctions creating a missing weft target so the junction resolves at once and a second call succeeds; coverage of its blocks by other tests does not show an assertion of this
func TestWireJunctions_MaterialisesMissingWeftTarget(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})

	l := h.Location
	slug := l.WorktreeName
	target := fabricengine.WeftLymDirFor(l, slug)

	// The weft-prime template pre-seeds _lym/config/placeholder; remove the whole target directory,
	// so the junction points at a target that does not exist, as a checkout or reconcile leaves it.
	if err := os.RemoveAll(target); err != nil {
		t.Fatalf("remove weft target %s: %v", target, err)
	}

	if err := fabricengine.WireJunctions(l, slug, []string{"_lym", "_extra"}); err != nil {
		t.Fatalf("WireJunctions with missing weft target: %v", err)
	}

	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		t.Fatalf("weft target %s not materialised: stat err=%v", target, err)
	}

	link := fabricengine.CodeLymLink(l, slug)
	isLink, err := fslink.IsLink(link)
	if err != nil || !isLink {
		t.Fatalf("junction at %s is not a link after WireJunctions: isLink=%v err=%v", link, isLink, err)
	}
	if _, err := fslink.PointsTo(link); err != nil {
		t.Errorf("junction at %s does not resolve immediately after WireJunctions: %v", link, err)
	}

	// A second WireJunctions on the same worktree must succeed.
	// The checkout and reconcile path makes that call, and the link-exists branch must cope with a still-missing target.
	if err := fabricengine.WireJunctions(l, slug, []string{"_lym", "_extra"}); err != nil {
		t.Fatalf("second WireJunctions = %v; want nil (self-repair path)", err)
	}
}

// containsLine reports whether a line, with surrounding space trimmed, equals name exactly.
func containsLine(lines []string, name string) bool {
	for _, line := range lines {
		if strings.TrimSpace(line) == name {
			return true
		}
	}
	return false
}

// TestDetectWarpPollution_LymTrackedAsRestorable checks the restore remedy for a tracked _lym path in the warp index.
// The path is reported as pollution with a git rm --cached remedy.
// The remedy also reminds to restore the junction and exclude entry.
// Every pollution class this scan reports carries a remedy.
//
//testtiming:keep a tracked _lym path in the warp index being reported with an automated restore remedy; coverage of its blocks by other tests does not show an assertion of this
func TestDetectWarpPollution_LymTrackedAsRestorable(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location

	// hubforge's CloneAndWire wires _lym as a junction and excludes it in .git/info/exclude.
	// Unwiring it first clears both, so the test can track a real _lym directory.
	// While the exclude entry stays, git add refuses the path.
	if _, err := fabricengine.UnwireJunctions(l, l.WorktreeName, []string{lymdirs.LymDirName}); err != nil {
		t.Fatalf("pre-unwire _lym: %v", err)
	}

	// Track a file under _lym directly in the warp worktree's index.
	// This is the mistake the scan exists to catch: hand-authored _lym content committed to warp.
	warpLymDir := filepath.Join(l.WorktreePath(), lymdirs.LymDirName)
	if err := os.MkdirAll(warpLymDir, 0o755); err != nil {
		t.Fatalf("mkdir warp _lym dir: %v", err)
	}
	trackedFile := filepath.Join(warpLymDir, "PATTERN.md")
	if err := os.WriteFile(trackedFile, []byte("# constraints\n"), 0o644); err != nil {
		t.Fatalf("write tracked file: %v", err)
	}
	gitkit.MustRun(t, l.WorktreePath(), "git", "add", "--", lymdirs.LymDirName)
	gitkit.MustRun(t, l.WorktreePath(), "git", "commit", "-m", "accidentally track _lym")

	topology := h.Topology
	result, err := topology.Status(l)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(result.Pairs) == 0 {
		t.Fatal("Status returned no pairs")
	}

	wantPath := lymdirs.LymDirName + "/PATTERN.md"
	var found *fabriclayout.PollutionEntry
	for i, entry := range result.Pairs[0].Pollution {
		if entry.Path == wantPath {
			found = &result.Pairs[0].Pollution[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("no pollution entry for %q found in %+v", wantPath, result.Pairs[0].Pollution)
	}
	if found.Remedy == "" {
		t.Errorf("PollutionEntry for %q has empty Remedy; want an automated git rm --cached remedy", wantPath)
	}
	if !strings.Contains(found.Remedy, "rm --cached") {
		t.Errorf("PollutionEntry for %q remedy = %q; want it to contain \"rm --cached\"", wantPath, found.Remedy)
	}
}

// TestDetectWarpPollution_ScanErrorIsNonFatal checks that a detectWarpPollution failure does not fail Status.
// The pair still comes back with a synthetic "<scan error: ...>" pollution entry that has an empty Remedy.
// The empty Remedy alone signals that no automated remedy applies.
func TestDetectWarpPollution_ScanErrorIsNonFatal(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location

	// Corrupt only the warp worktree's index file so `git ls-files` fails inside detectWarpPollution.
	// That forces Status down its scan-error branch.
	// `git worktree list` does not read the index, so it still succeeds.
	stdout, _, exitCode, err := gitexec.RunGit([]string{"rev-parse", "--git-path", "index"}, l.WorktreePath())
	if err != nil || exitCode != 0 {
		t.Fatalf("git rev-parse --git-path index failed: %v (exit %d)", err, exitCode)
	}
	indexPath := strings.TrimSpace(stdout)
	if !filepath.IsAbs(indexPath) {
		indexPath = filepath.Join(l.WorktreePath(), indexPath)
	}
	if err := os.WriteFile(indexPath, []byte("not a git index"), 0o644); err != nil {
		t.Fatalf("corrupt warp index file: %v", err)
	}

	topology := h.Topology
	result, err := topology.Status(l)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(result.Pairs) == 0 {
		t.Fatal("Status returned no pairs")
	}

	pollution := result.Pairs[0].Pollution
	if len(pollution) != 1 {
		t.Fatalf("Pollution = %+v; want exactly one synthetic scan-error entry", pollution)
	}
	if !strings.Contains(pollution[0].Path, "<scan error:") {
		t.Errorf("Pollution[0].Path = %q; want it to contain the scan-error marker", pollution[0].Path)
	}
	if pollution[0].Remedy != "" {
		t.Errorf("Pollution[0].Remedy = %q; want empty for a scan-error entry", pollution[0].Remedy)
	}
}

// TestStatus_ReportsOptionalJunctionUnhealthy checks that Status reports an unhealthy non-_lym junction.
// With _lym healthy and the second junction mis-pointed, Status must report JunctionHealthy false:
// it sets a JunctionReason naming that junction, and the pair is not in sync.
// Status computes its verdict on its own, separate from Healthy's, so it needs this test.
func TestStatus_ReportsOptionalJunctionUnhealthy(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "status-extra-unhealthy"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	l := h.Location
	// hubforge.NewHub seeds the repo-wide config with the default pathspec of fabricengine.ConfigTemplate().
	// Override it to "_extra" so the junction Add wires is the one this test drifts.
	seedRepoWideExtraFabricConfig(t, l.HubPath)
	topology := h.Topology
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
	if err := fabricengine.WireJunctions(l, slug, []string{"_lym", "_extra"}); err != nil {
		t.Fatalf("WireJunctions: %v", err)
	}

	warpLayout, err := lymcwd.Resolve(fabricengine.WorktreePath(l, slug))
	if err != nil {
		t.Fatalf("lymcwd.Resolve(warp): %v", err)
	}

	// _lym stays healthy; only _extra is re-pointed at an unrelated directory.
	extraLink := filepath.Join(warpLayout.WorktreePath(), warpLayout.AnchorRel, "_extra")
	if err := fslink.Remove(extraLink); err != nil {
		t.Fatalf("remove _extra junction: %v", err)
	}
	wrongTarget := filepath.Join(h.PrimeWorktree(), "not-the-weft-extra-dir")
	if err := os.MkdirAll(wrongTarget, 0o755); err != nil {
		t.Fatalf("mkdir wrong target: %v", err)
	}
	if err := fslink.CreateDirLink(extraLink, wrongTarget); err != nil {
		t.Fatalf("seed wrong-target junction: %v", err)
	}

	result, err := topology.Status(l)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}

	warpPath := fabricengine.WorktreePath(l, slug)
	var found bool
	for _, pair := range result.Pairs {
		if pair.CodeWorktree != filepath.ToSlash(warpPath) {
			continue
		}
		found = true
		if pair.JunctionHealthy {
			t.Error("JunctionHealthy = true; want false")
		}
		if !strings.Contains(pair.JunctionReason, "_extra") {
			t.Errorf("JunctionReason = %q; want it to name %q", pair.JunctionReason, "_extra")
		}
		if pair.InSync {
			t.Error("InSync = true; want false")
		}
	}
	if !found {
		t.Fatalf("Status result has no pair for warp path %s: %+v", warpPath, result.Pairs)
	}
}

// excludeFilePath resolves the .git/info/exclude path of the worktree named slug and creates its parent directory.
func excludeFilePath(t *testing.T, l *lymcwd.Location, slug string) string {
	t.Helper()
	worktreePath := fabricengine.WorktreePath(l, slug)
	excludePath := gitkit.Git(t, worktreePath, "rev-parse", "--git-path", "info/exclude")
	if !filepath.IsAbs(excludePath) {
		excludePath = filepath.Join(worktreePath, excludePath)
	}
	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		t.Fatalf("mkdir exclude dir: %v", err)
	}
	return excludePath
}
