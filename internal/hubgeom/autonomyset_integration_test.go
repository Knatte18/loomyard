// autonomyset_integration_test.go drives the autonomy write against a real hub pair and the built lym binary.

package hubgeom_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSetAutonomy_WritesTheLevelOfTheBeamItRunsIn pins the writes behind an autonomy switch.
// At a beam's location each set writes the beam's own level, where the level read looks, and hands on the child's pid.
// It leaves the prime's level alone.
// A set of the level the beam only inherits writes it, and one of the beam's own level starts no child.
// An inherit takes the beam's own level away, so the beam reads the prime's, and a second one changes nothing.
// A local override that wins over the write makes either an error naming the way forward.
// The prime cannot inherit.
func TestSetAutonomy_WritesTheLevelOfTheBeamItRunsIn(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The config writes of the child binary would otherwise start detached pushers that outlive the test:
	// the write's own pusher, and the board's pusher its event record's commit starts.
	env := append(os.Environ(), "FABRIC_SKIP_PUSH=1", "BOARD_SKIP_GIT=1")
	// The copy comes before the replay seam is installed, so a template build this copy starts runs without it.
	h := hubforge.CopyRegistered(t, geometryHub)
	boardkit.InstallReplay(t)
	lym := lymbin.Build(t)
	prime, err := lymcwd.ResolveWorktree(h.PrimeWorktree())
	if err != nil {
		t.Fatalf("resolve the prime: %v", err)
	}
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(templateBeam))
	if err != nil {
		t.Fatalf("resolve the beam: %v", err)
	}
	lymBinary := func() (string, error) { return lym, nil }

	sets := []struct {
		level  dobbyengine.AutonomyLevel
		writes bool
	}{
		{dobbyengine.AutonomyOff, true},
		{dobbyengine.AutonomyOff, false},
		{dobbyengine.AutonomyOn, true},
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
		if got, _ := hubgeom.ReadAutonomyState(beam, beam.WorktreeName); got.Reading.Level != set.level || got.From != beam.WorktreeName {
			t.Errorf("the beam's autonomy = %q from %q after a set of %q; want %q from the beam", got.Reading.Level, got.From, set.level, set.level)
		}
		if got := hubgeom.Autonomy(prime, prime.WorktreeName); got != dobbyengine.AutonomyOff {
			t.Errorf("the prime's autonomy = %q after the beam's set of %q; want %q", got, set.level, dobbyengine.AutonomyOff)
		}
	}

	for call := 1; call <= 2; call++ {
		got, err := hubgeom.InheritAutonomy(beam, "a test", lymBinary, env, nil)
		if err != nil {
			t.Fatalf("InheritAutonomy() call %d = %v; want nil", call, err)
		}
		if got.Reading.Level != dobbyengine.AutonomyOff || got.From != prime.WorktreeName {
			t.Errorf("InheritAutonomy() call %d = %q from %q; want %q from %q", call, got.Reading.Level, got.From, dobbyengine.AutonomyOff, prime.WorktreeName)
		}
	}
	if _, err := hubgeom.InheritAutonomy(prime, "a test", lymBinary, env, nil); err == nil {
		t.Error("InheritAutonomy() of the prime = nil; want an error")
	}

	override := execkit.Command(lym, "config", "beam", "--layer", "local", "--set", "autonomy="+string(dobbyengine.AutonomyOff))
	override.Dir = beam.AnchorPath()
	override.Env = env
	if out, err := override.CombinedOutput(); err != nil {
		t.Fatalf("set the local override: %v\n%s", err, out)
	}
	err = hubgeom.SetAutonomy(beam, dobbyengine.AutonomyOn, "a test", lymBinary, env, nil)
	const wayForward = "lym config beam --layer local --unset autonomy"
	if err == nil || !strings.Contains(err.Error(), wayForward) {
		t.Errorf("SetAutonomy() under a local override = %v; want an error naming %q", err, wayForward)
	}
	if _, err := hubgeom.InheritAutonomy(beam, "a test", lymBinary, env, nil); err == nil || !strings.Contains(err.Error(), wayForward) {
		t.Errorf("InheritAutonomy() under a local override = %v; want an error naming %q", err, wayForward)
	}
}
