// broadrig_test.go holds the hub and repository builders and the verb runner that the package's flows build on.
// Each template is built once per test binary, so a test that copies it starts with its pair already made.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
)

// beamPairSlug is the slug of the one pair that beamHub holds.
const beamPairSlug = "beam"

// beamHub is the prime-anchored hub with the local beam "beam", whose pair is not pushed.
var beamHub = hubforge.Registration{
	Key:  "fabriccli-beam",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		hubforge.AddPairWith(tb, h, beamPairSlug, fabricengine.AddOptions{SkipPush: true, Beam: true})
	},
}

// copyCLIHub returns a "." hub of the test's own that holds the pushed pair hubforge.TemplatePairSlug.
func copyCLIHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
}

// runFabricVerb runs a `lym fabric` verb in dir and returns its decoded envelope and exit code.
func runFabricVerb(t *testing.T, dir string, args ...string) (map[string]any, int) {
	t.Helper()
	code, output := runFabric(t, dir, args...)
	t.Logf("fabric %v = %d: %s", args, code, output)
	return envelope.Decode(t, output).Raw, code
}

// makeCLICloneWarpBare creates a bare warp remote at <dir>/<name>.git.
// It is seeded with a README and a committed "backend" subdirectory.
// A clone with --subpath backend anchors at that subdirectory.
// The subdirectory also holds a directory where the Claude instructions file is rendered,
// so the worktree seam fails on every worktree made from it.
func makeCLICloneWarpBare(t *testing.T, dir, name string) string {
	t.Helper()

	bare := filepath.Join(dir, name+".git")
	if err := os.Mkdir(bare, 0o755); err != nil {
		t.Fatalf("mkdir bare: %v", err)
	}
	gitkit.MustRun(t, bare, "git", "init", "--bare")

	scratch := filepath.Join(dir, "scratch-"+name)
	if err := os.Mkdir(scratch, 0o755); err != nil {
		t.Fatalf("mkdir scratch: %v", err)
	}
	gitkit.MustRun(t, scratch, "git", "init", "-b", "main")
	gitkit.MustRun(t, scratch, "git", "config", "user.email", "test@test.com")
	gitkit.MustRun(t, scratch, "git", "config", "user.name", "Test")
	gitkit.MustRun(t, scratch, "git", "remote", "add", "origin", filepath.ToSlash(bare))

	if err := os.WriteFile(filepath.Join(scratch, "README.md"), []byte("# "+name), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	backendDir := filepath.Join(scratch, "backend")
	blocker := filepath.Join(backendDir, heddleengine.ClaudeLocalInstructionsFile)
	if err := os.MkdirAll(blocker, 0o755); err != nil {
		t.Fatalf("mkdir backend: %v", err)
	}
	if err := os.WriteFile(filepath.Join(backendDir, "marker.txt"), []byte("backend content"), 0o644); err != nil {
		t.Fatalf("write backend marker: %v", err)
	}
	if err := os.WriteFile(filepath.Join(blocker, "keep"), []byte("tracked"), 0o644); err != nil {
		t.Fatalf("write the rendered file's blocker: %v", err)
	}

	gitkit.MustRun(t, scratch, "git", "add", "README.md", "backend")
	gitkit.MustRun(t, scratch, "git", "commit", "-m", "init")
	gitkit.MustRun(t, scratch, "git", "push", "-u", "origin", "main")

	return bare
}

// makeCLICloneWeftBare creates a bare weft remote at <dir>/<name>.git with no commits.
// That is the state of a new weft repo before its first clone.
// Cloning it through the CLI exercises the orphan Bolt checkout path.
func makeCLICloneWeftBare(t *testing.T, dir, name string) string {
	t.Helper()

	bare := filepath.Join(dir, name+".git")
	gitkit.MustRun(t, dir, "git", "init", "--bare", "-b", "main", bare)
	return bare
}

// newAnchorCLIHub builds a "." hub whose prime warp tracks sub/.
// It pushes the prime's warp and records branches to the hub's remotes.
func newAnchorCLIHub(t *testing.T) *hubforge.Hub {
	t.Helper()

	traceSinkMu.RLock()
	t.Cleanup(traceSinkMu.RUnlock)
	return trackSubOnPrime(t, hubforge.CopyHub(t, hubforge.Shape{Anchor: "."}))
}

// newAnchorPairHub copies the "." hub that holds the pair hubforge.TemplatePairSlug.
// It makes sub/ a tracked directory of that pair's warp, left unpushed.
func newAnchorPairHub(t *testing.T) *hubforge.Hub {
	t.Helper()

	traceSinkMu.RLock()
	t.Cleanup(traceSinkMu.RUnlock)
	h := copyCLIHub(t)
	// Registered after the copy, so the sink is reset before the hub's directories are removed.
	t.Cleanup(func() { logger.SetDurableSinkDir("") })
	gitkit.CommitFile(t, h.PairCodeWorktree(hubforge.TemplatePairSlug), "sub/.keep", "", "track sub")
	return h
}

// newAnchorCLIBeamHub builds the same hub as newAnchorCLIHub, with the local beam of beamHub made before sub/ is tracked.
func newAnchorCLIBeamHub(t *testing.T) *hubforge.Hub {
	t.Helper()

	traceSinkMu.RLock()
	t.Cleanup(traceSinkMu.RUnlock)
	return trackSubOnPrime(t, hubforge.CopyRegistered(t, &beamHub))
}

// trackSubOnPrime makes sub/ a tracked directory of h's prime warp and pushes the prime's warp and records branches.
// It returns h.
func trackSubOnPrime(t *testing.T, h *hubforge.Hub) *hubforge.Hub {
	t.Helper()

	// The verb points the process-wide trace sink into the hub it moves,
	// so the sink is reset before the hub's directories are removed:
	// a parallel test's record would otherwise recreate a logs directory inside them while they go.
	t.Cleanup(func() { logger.SetDurableSinkDir("") })
	gitkit.CommitFile(t, h.PrimeWorktree(), "sub/.keep", "", "track sub")
	if _, err := fabricengine.CoalescePushBothAt(h.PrimeWorktree(), h.PrimeRecords(), fabricengine.SyncOptions{}); err != nil {
		t.Fatalf("push the prime: %v", err)
	}
	return h
}

// landedPairSlug is the slug of the pair a landed-pair hub holds.
const landedPairSlug = hubforge.TemplatePairSlug

// landedPair holds the commits of a landed-pair hub:
// held is the records commit origin lacks, and tip is the landing commit left unpushed on the prime.
type landedPair struct {
	held string
	tip  string
}

// copyLandedPairHub copies the one-pair hub and lands its pair:
// the pair's records sibling gets a commit origin lacks, and the prime the pair's landing commit, unpushed.
func copyLandedPairHub(t *testing.T) (*hubforge.Hub, landedPair) {
	t.Helper()
	h := copyCLIHub(t)
	held := gitkit.CommitFile(t, h.PairRecordsSibling(landedPairSlug), "held.txt", "held\n", "held records of "+landedPairSlug)
	landing := "land " + landedPairSlug + "\n\n" + fabriclayout.LandingTrailerKey + ": " + landedPairSlug
	tip := gitkit.CommitFile(t, h.PrimeWorktree(), landedPairSlug+".txt", "landed\n", landing)
	return h, landedPair{held: held, tip: tip}
}
