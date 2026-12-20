// resumerefusal_integration_test.go pins what `loom resume` does past the reed config load, after a hub reconcile.
// Its one test is TestLoomResumeReconcilesThenRefusesWithoutALiveDriver.
// It runs git and the built lym but no tmux server: a resume with no live driver refuses before it brings reed up.
// The reconcile half, which refuses at reed's config load, is pinned by TestLoomVerbsOverABadReedPair.

package loomcli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLoomResumeReconcilesThenRefusesWithoutALiveDriver resumes a seeded go-driver run on a hub with no build stamp.
// Resume reconciles the hub, gets past the reed config load and writes the stamp.
// It then refuses over the missing driver.
// A refused resume brings no reed session up, so reed's state file for the pair is never written.
func TestLoomResumeReconcilesThenRefusesWithoutALiveDriver(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	exe := lymbin.Build(t)
	_, loc, worktree, slug := newWiredPairFixture(t)
	seedGoDriverRun(t, loc)
	seedAndCommitStatus(t, loc, slug)
	deleteBoardLensesDefault(t, loc)

	out, exit, err := runLoomCLIWithEnvNoFatal(exe, worktree, skipWalkPush, 60*time.Second, "loom", "resume")
	if err != nil {
		t.Fatalf("loom resume: %v; output: %s", err, out)
	}

	if _, err := os.Stat(hubStampPath(loc)); err != nil {
		t.Errorf("hub build stamp after loom resume: %v; want it written", err)
	}
	if exit != 1 {
		t.Errorf("loom resume exit = %d; want 1 with no live driver; output: %s", exit, out)
	}
	reedGeom, err := hubgeom.ReedGeometry(loc)
	if err != nil {
		t.Fatalf("reed geometry: %v", err)
	}
	reedStatePath := filepath.Join(reedGeom.AnchorPath, lymdirs.DotLymDirName, "reed.json")
	if _, statErr := os.Stat(reedStatePath); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("reed state file %s after loom resume: stat error = %v; want it absent: a refused resume never brings reed up", reedStatePath, statErr)
	}
}
