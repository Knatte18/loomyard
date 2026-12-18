// rootdrive_integration_test.go drives `lym beam root-drive` over a hubforge hub holding a self-driven beam.

package beamcli

import (
	"bytes"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRootDrive_HandsTheBeamsReleasedTaskToTheDobbyAbove takes the self-driven beam b, owned here, to root-driven.
// b's member t1 is released and not started.
// The prime's dobby starts a released task whose Tasks view names the prime's worktree as its parent,
// so the view moving from b to the prime is the start passing from b's dobby to the prime's.
// The start rule `released` in internal/dobbyengine/starts.go reads exactly those two fields, the parent and the owner,
// and the test runs no start, since the dobby's start step has no seam that runs without launching a batten run.
// A second call is refused, since b is root-driven already.
func TestRootDrive_HandsTheBeamsReleasedTaskToTheDobbyAbove(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	board := boardengine.New(cfg)
	for _, fields := range []map[string]any{
		{"slug": "b", "kind": "project", "title": "b", "labels": []string{"bug"}},
		{"slug": "t1", "kind": "task", "title": "t1", "project": "b", "labels": []string{"bug"}},
	} {
		if _, err := board.UpsertTask(fields); err != nil {
			t.Fatalf("seed the board entry %v: %v", fields["slug"], err)
		}
	}
	if err := board.SetStatus("t1", nil); err != nil {
		t.Fatalf("release t1: %v", err)
	}
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machine name: %v", err)
	}
	if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: machine, Slugs: []string{"b"}, Beam: true}); err != nil {
		t.Fatalf("make b a self-driven beam owned here: %v", err)
	}

	geom, err := hubgeom.DobbyGeometry(h.Location, h.Location.WorktreeName)
	if err != nil {
		t.Fatalf("DobbyGeometry(prime) = %v; want nil", err)
	}
	prime, err := hubDobbyDeps(h.Location, geom)
	if err != nil {
		t.Fatalf("hubDobbyDeps(prime) = %v; want nil", err)
	}
	// t1Placement reads t1 as the prime's dobby reads it at the start of a tick.
	t1Placement := func() (parent string, ownedElsewhere bool) {
		t.Helper()
		prime.TickStarts()
		tasks, err := prime.Tasks()
		if err != nil {
			t.Fatalf("Tasks() = %v; want nil", err)
		}
		for _, task := range tasks {
			if task.Slug == "t1" {
				return task.Parent, task.OwnedElsewhere
			}
		}
		t.Fatalf("Tasks() = %v; want t1 among them", tasks)
		return "", false
	}
	if parent, _ := t1Placement(); parent != "b" {
		t.Fatalf("t1's parent before root-drive = %q; want b, whose own dobby starts it", parent)
	}

	var out bytes.Buffer
	if exit := clihelp.ExecuteIn(Command(), h.PrimeWorktree(), &out, []string{"root-drive", "b"}); exit != 0 {
		t.Fatalf("lym beam root-drive b exit = %d; want 0; output:\n%s", exit, out.String())
	}

	owners, err := boardengine.ReadOwners(h.BoardDir())
	if err != nil {
		t.Fatalf("ReadOwners() = %v; want nil", err)
	}
	if entry := owners.Entries["b"]; !entry.Beam || !entry.RootDriven || entry.Owner != "" {
		t.Errorf("b after root-drive = beam %v, root-driven %v, owner %q; want a root-driven beam with no owner", entry.Beam, entry.RootDriven, entry.Owner)
	}
	if parent, ownedElsewhere := t1Placement(); parent != h.Location.WorktreeName || ownedElsewhere {
		t.Errorf("t1 after root-drive = parent %q, owned elsewhere %v; want parent %q, the prime, owned here", parent, ownedElsewhere, h.Location.WorktreeName)
	}

	out.Reset()
	if exit := clihelp.ExecuteIn(Command(), h.PrimeWorktree(), &out, []string{"root-drive", "b"}); exit == 0 {
		t.Errorf("a second lym beam root-drive b exit = 0; want non-zero")
	}
	envelope.RequireErr(t, out.String(), "the beam b is root-driven already, and the dobby and orch of root drive its tasks")
}
