// autonomytoggle_integration_test.go drives the autonomy toggle's step against a real hub pair and the built lym binary.

package beamcli

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestStepAutonomy_WritesTheLevelOfTheBeamItRunsIn pins the write behind a click on the autonomy toggle.
// From a beam's anchor each step sets the beam's next level, where the level read looks, and leaves the prime's alone.
// A local override that wins over the write makes the step an error naming the way forward.
func TestStepAutonomy_WritesTheLevelOfTheBeamItRunsIn(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The config writes of the child binary would otherwise start detached pushers that outlive the test:
	// the write's own pusher, and the board's pusher its event record's commit starts.
	env := append(os.Environ(), "FABRIC_SKIP_PUSH=1", "BOARD_SKIP_GIT=1")
	boardkit.InstallReplay(t)
	lym := lymbin.Build(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	prime, err := lymcwd.ResolveWorktree(h.PrimeWorktree())
	if err != nil {
		t.Fatalf("resolve the prime: %v", err)
	}
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("b"))
	if err != nil {
		t.Fatalf("resolve the beam: %v", err)
	}
	lymBinary := func() (string, error) { return lym, nil }

	for _, want := range []dobbyengine.AutonomyLevel{dobbyengine.AutonomyHalts, dobbyengine.AutonomyFull} {
		next, worktree, hubPath, err := stepAutonomy(beam.AnchorPath(), lymBinary, env)
		if err != nil || next != want || worktree != "b" || hubPath != beam.HubPath {
			t.Fatalf("stepAutonomy() = %q, %q, %q, %v; want %q, \"b\", %q, nil", next, worktree, hubPath, err, want, beam.HubPath)
		}
		if got := hubgeom.Autonomy(beam, beam.WorktreeName); got != want {
			t.Errorf("the beam's autonomy = %q after the step; want %q", got, want)
		}
		if got := hubgeom.Autonomy(prime, prime.WorktreeName); got != dobbyengine.AutonomyOff {
			t.Errorf("the prime's autonomy = %q after the beam's step; want %q", got, dobbyengine.AutonomyOff)
		}
	}

	override := exec.Command(lym, "config", "beam", "--layer", "local", "--set", "autonomy="+string(dobbyengine.AutonomyHalts))
	override.Dir = beam.AnchorPath()
	override.Env = env
	if out, err := override.CombinedOutput(); err != nil {
		t.Fatalf("set the local override: %v\n%s", err, out)
	}
	_, _, _, err = stepAutonomy(beam.AnchorPath(), lymBinary, env)
	const wayForward = "lym config beam --layer local --unset autonomy"
	if err == nil || !strings.Contains(err.Error(), wayForward) {
		t.Errorf("stepAutonomy() under a local override = %v; want an error naming %q", err, wayForward)
	}
}
