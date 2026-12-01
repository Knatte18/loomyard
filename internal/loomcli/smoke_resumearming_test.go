// smoke_resumearming_test.go pins what `loom resume` does past the reed config load, after a hub reconcile.
// It runs on a hub whose reed config is good and whose tmux key is registered with the kit.
// The reconcile half refuses at reed's config load before any server could start.
// The integration tier pins it.

package loomcli

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLoomResumeReconcilesThenRefusesWithoutLiveDriver asserts that `loom resume` reconciles a hub with no build stamp.
// It then gets past the reed config load.
// The stamp exists afterwards, and the verb reaches the run's own state.
// It refuses over the missing driver with the way forward, never over a config.
// A refused resume brings no reed session up, so reed reports no session on the registered hub key.
func TestLoomResumeReconcilesThenRefusesWithoutLiveDriver(t *testing.T) {
	tiergate.Require(t, 2)
	tmuxBinaryPath(t)
	t.Parallel()
	exe := lymbin.Build(t)
	_, loc, worktree, slug := newWiredPairFixture(t)
	registerBootstrapTeardown(t, loc, worktree)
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
	if exit != 1 || !strings.Contains(out, "no live driver") || !strings.Contains(out, "lym loom start") {
		t.Errorf("loom resume exit = %d, output %s; want the no-live-driver refusal naming lym loom start", exit, out)
	}
	reedGeom, err := hubgeom.ReedGeometry(loc)
	if err != nil {
		t.Fatalf("reed geometry: %v", err)
	}
	if _, statusErr := probeReedEngine(t, loc).Status(); !errors.Is(statusErr, reedengine.ErrNoSession) {
		t.Errorf("reed status on key %q after loom resume = %v; want reed's no-session refusal: a refused resume never brings reed up", reedGeom.SocketKey, statusErr)
	}
}
