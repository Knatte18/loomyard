// runpost_integration_test.go proves RunPostReceiver over a real hub.
// It shows which runs' posts reach the module of their parent's dobby, and which stay with the orch.

package orchroute

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunPostReceiver(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	hubforge.AddPairWith(t, h, "nb", fabricengine.AddOptions{SkipPush: true, Beam: true})
	hubforge.AddPairWith(t, h, "m", fabricengine.AddOptions{SkipPush: true, Parent: "b"})
	hubforge.AddPairWith(t, h, "n", fabricengine.AddOptions{SkipPush: true, Parent: "nb"})
	hubforge.AddPairWith(t, h, "p", fabricengine.AddOptions{SkipPush: true})
	hubforge.AddPairWith(t, h, "c", fabricengine.AddOptions{SkipPush: true, Parent: "p"})
	if err := os.RemoveAll(h.PairCodeWorktree("nb")); err != nil {
		t.Fatalf("remove the worktree of nb: %v", err)
	}

	primeName := h.Location.WorktreeName
	anchorOf := func(worktree string) string {
		if worktree == primeName {
			return h.Location.AnchorPath()
		}
		return h.PairCodeWorktree(worktree)
	}
	writeLevel := func(t *testing.T, worktree, level string) {
		t.Helper()
		path := configengine.ConfigFile(anchorOf(worktree), "beam")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte("autonomy: "+level+"\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q): %v", path, err)
		}
	}
	holdDobby := func(t *testing.T, worktree string) {
		t.Helper()
		geometry, err := hubgeom.DobbyGeometry(h.Location, worktree)
		if err != nil {
			t.Fatalf("DobbyGeometry(%q): %v", worktree, err)
		}
		if err := os.MkdirAll(filepath.Dir(geometry.LockPath), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q): %v", filepath.Dir(geometry.LockPath), err)
		}
		held, acquired, err := lock.TryAcquireWriteLock(geometry.LockPath)
		if err != nil || !acquired {
			t.Fatalf("TryAcquireWriteLock(%q) = (_, %v, %v); want (_, true, nil)", geometry.LockPath, acquired, err)
		}
		t.Cleanup(func() { _ = held.Release() })
	}

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	const (
		tickFresh = "fresh"
		tickStale = "stale"
		tickNone  = "none"
	)
	primeOrch := hubforge.TestShortname + ":orch"
	beamOrch := hubforge.TestShortname + ":b:orch"
	primeModule := hubforge.TestShortname + ":AUTONOMY"
	beamModule := hubforge.TestShortname + ":b:AUTONOMY"

	tests := []struct {
		name string
		run  string
		// level is the beam.autonomy the run's worktree sets.
		level string
		// parent is the worktree whose dobby lock and tick record the row sets.
		parent    string
		dobbyLive bool
		tick      string
		orch      Receiver
		want      Receiver
	}{
		{name: "A run under the prime at halts goes to the prime's module", run: "p", level: "halts", parent: primeName, dobbyLive: true, tick: tickFresh,
			orch: Receiver{Name: primeOrch, Recorded: true}, want: Receiver{Name: primeModule, Recorded: true, Fallback: primeOrch}},
		{name: "A run under the prime at full goes to the prime's module", run: "p", level: "full", parent: primeName, dobbyLive: true, tick: tickFresh,
			orch: Receiver{Name: primeOrch, Recorded: true}, want: Receiver{Name: primeModule, Recorded: true, Fallback: primeOrch}},
		{name: "A run whose level is refused reads unread and goes to the module", run: "p", level: "bogus", parent: primeName, dobbyLive: true, tick: tickFresh,
			orch: Receiver{Name: primeOrch, Recorded: true}, want: Receiver{Name: primeModule, Recorded: true, Fallback: primeOrch}},
		{name: "A beam's run goes to the beam's module", run: "m", level: "halts", parent: "b", dobbyLive: true, tick: tickFresh,
			orch: Receiver{Name: beamOrch, Recorded: true}, want: Receiver{Name: beamModule, Recorded: true, Fallback: beamOrch}},
		{name: "A run at off stays with the orch", run: "p", level: "off", parent: primeName, dobbyLive: true, tick: tickFresh,
			orch: Receiver{Name: primeOrch, Recorded: true}, want: Receiver{Name: primeOrch, Recorded: true}},
		{name: "A run whose dobby lock is free stays with the orch", run: "p", level: "halts", parent: primeName, dobbyLive: false, tick: tickFresh,
			orch: Receiver{Name: primeOrch, Recorded: true}, want: Receiver{Name: primeOrch, Recorded: true}},
		{name: "A run whose tick record is stale stays with the orch", run: "p", level: "halts", parent: primeName, dobbyLive: true, tick: tickStale,
			orch: Receiver{Name: primeOrch, Recorded: true}, want: Receiver{Name: primeOrch, Recorded: true}},
		{name: "A run whose tick record is absent stays with the orch", run: "p", level: "halts", parent: primeName, dobbyLive: true, tick: tickNone,
			orch: Receiver{Name: primeOrch, Recorded: true}, want: Receiver{Name: primeOrch, Recorded: true}},
		{name: "A post naming a beam stays with the orch", run: "b", level: "halts", parent: primeName, dobbyLive: true, tick: tickFresh,
			orch: Receiver{Name: primeOrch, Recorded: true}, want: Receiver{Name: primeOrch, Recorded: true}},
		{name: "A post naming the prime stays with the orch", run: primeName, level: "halts", parent: primeName, dobbyLive: true, tick: tickFresh,
			orch: Receiver{Name: primeOrch, Recorded: true}, want: Receiver{Name: primeOrch, Recorded: true}},
		{name: "A run whose parent is another run stays with the orch", run: "c", level: "halts", parent: "p", dobbyLive: true, tick: tickFresh,
			orch: Receiver{Name: primeOrch, Recorded: true}, want: Receiver{Name: primeOrch, Recorded: true}},
		{name: "A run whose parent beam has no worktree here stays with the orch", run: "n", level: "halts", parent: primeName, dobbyLive: true, tick: tickFresh,
			orch: Receiver{Name: primeOrch, Recorded: true}, want: Receiver{Name: primeOrch, Recorded: true}},
		{name: "An orch with no strand recorded answers not recorded", run: "p", level: "halts", parent: primeName, dobbyLive: true, tick: tickFresh,
			orch: Receiver{}, want: Receiver{}},
	}
	// The rows rewrite the one hub's files and hold dobby locks, so they run serially.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.run != primeName && tt.run != "b" {
				writeLevel(t, tt.run, tt.level)
			}
			if tt.dobbyLive {
				holdDobby(t, tt.parent)
			}
			paths := autonomyengine.PathsAt(anchorOf(tt.parent))
			if err := os.RemoveAll(paths.TickPath); err != nil {
				t.Fatalf("remove %s: %v", paths.TickPath, err)
			}
			switch tt.tick {
			case tickFresh:
				if err := autonomyengine.WriteTick(paths, now.Add(-time.Minute)); err != nil {
					t.Fatalf("WriteTick: %v", err)
				}
			case tickStale:
				if err := autonomyengine.WriteTick(paths, now.Add(-time.Hour)); err != nil {
					t.Fatalf("WriteTick: %v", err)
				}
			}
			got := RunPostReceiver(h.Location, tt.run, tt.orch, now)
			if got != tt.want {
				t.Errorf("RunPostReceiver(%q) = %+v; want %+v", tt.run, got, tt.want)
			}
		})
	}
}
