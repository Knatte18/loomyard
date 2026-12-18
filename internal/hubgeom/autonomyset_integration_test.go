// autonomyset_integration_test.go drives the autonomy write against a real hub pair and the built lym binary.

package hubgeom_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSetAutonomy_WritesTheLevelOfTheBeamItRunsIn pins the write behind an autonomy switch.
// At a beam's location each set writes the beam's level, where the level read looks, and hands on the child's pid.
// It leaves the prime's level alone.
// A set of the level the beam already reads keeps it and starts no child.
// A local override that wins over the write makes the set an error naming the way forward.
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

	sets := []struct {
		level  dobbyengine.AutonomyLevel
		writes bool
	}{
		{dobbyengine.AutonomyFull, true},
		{dobbyengine.AutonomyFull, false},
		{dobbyengine.AutonomyHalts, true},
	}
	for _, set := range sets {
		var pids []int
		err := hubgeom.SetAutonomy(beam, set.level, "a test", lymBinary, env, func(pid int) { pids = append(pids, pid) })
		if err != nil {
			t.Fatalf("SetAutonomy(%q) = %v; want nil", set.level, err)
		}
		if set.writes && (len(pids) != 1 || pids[0] <= 0) {
			t.Errorf("SetAutonomy(%q) handed started %v; want one pid above zero", set.level, pids)
		}
		if !set.writes && len(pids) != 0 {
			t.Errorf("SetAutonomy(%q) of the level already set handed started %v; want no call", set.level, pids)
		}
		if got := hubgeom.Autonomy(beam, beam.WorktreeName); got != set.level {
			t.Errorf("the beam's autonomy = %q after a set of %q; want %q", got, set.level, set.level)
		}
		if got := hubgeom.Autonomy(prime, prime.WorktreeName); got != dobbyengine.AutonomyHalts {
			t.Errorf("the prime's autonomy = %q after the beam's set of %q; want %q", got, set.level, dobbyengine.AutonomyHalts)
		}
	}

	override := execkit.Command(lym, "config", "beam", "--layer", "local", "--set", "autonomy="+string(dobbyengine.AutonomyHalts))
	override.Dir = beam.AnchorPath()
	override.Env = env
	if out, err := override.CombinedOutput(); err != nil {
		t.Fatalf("set the local override: %v\n%s", err, out)
	}
	err = hubgeom.SetAutonomy(beam, dobbyengine.AutonomyFull, "a test", lymBinary, env, nil)
	const wayForward = "lym config beam --layer local --unset autonomy"
	if err == nil || !strings.Contains(err.Error(), wayForward) {
		t.Errorf("SetAutonomy() under a local override = %v; want an error naming %q", err, wayForward)
	}
}
