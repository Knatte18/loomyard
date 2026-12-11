// autonomytoggle_integration_test.go drives the autonomy buttons' write against a real hub pair and the built lym binary.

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

// TestSetAutonomy_WritesTheLevelOfTheBeamItRunsIn pins the write behind a click on an autonomy button.
// From a beam's anchor each click sets the beam's level to the clicked one, where the level read looks.
// It leaves the prime's level alone.
// A click on the level the beam already reads keeps it.
// A local override that wins over the write makes the click an error naming the way forward.
func TestSetAutonomy_WritesTheLevelOfTheBeamItRunsIn(t *testing.T) {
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

	clicks := []dobbyengine.AutonomyLevel{dobbyengine.AutonomyFull, dobbyengine.AutonomyFull, dobbyengine.AutonomyHalts, dobbyengine.AutonomyOff}
	for _, want := range clicks {
		worktree, hubPath, err := setAutonomy(beam.AnchorPath(), want, lymBinary, env)
		if err != nil || worktree != "b" || hubPath != beam.HubPath {
			t.Fatalf("setAutonomy(%q) = %q, %q, %v; want \"b\", %q, nil", want, worktree, hubPath, err, beam.HubPath)
		}
		if got := hubgeom.Autonomy(beam, beam.WorktreeName); got != want {
			t.Errorf("the beam's autonomy = %q after a click on %q; want %q", got, want, want)
		}
		if got := hubgeom.Autonomy(prime, prime.WorktreeName); got != dobbyengine.AutonomyOff {
			t.Errorf("the prime's autonomy = %q after the beam's click on %q; want %q", got, want, dobbyengine.AutonomyOff)
		}
	}

	override := exec.Command(lym, "config", "beam", "--layer", "local", "--set", "autonomy="+string(dobbyengine.AutonomyHalts))
	override.Dir = beam.AnchorPath()
	override.Env = env
	if out, err := override.CombinedOutput(); err != nil {
		t.Fatalf("set the local override: %v\n%s", err, out)
	}
	_, _, err = setAutonomy(beam.AnchorPath(), dobbyengine.AutonomyFull, lymBinary, env)
	const wayForward = "lym config beam --layer local --unset autonomy"
	if err == nil || !strings.Contains(err.Error(), wayForward) {
		t.Errorf("setAutonomy() under a local override = %v; want an error naming %q", err, wayForward)
	}
}
