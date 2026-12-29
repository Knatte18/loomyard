// dobbyloop_integration_test.go drives a prime's dobby loop over a real hub on a clock that every sleep moves at once.
// It pins that neither an unreachable origin nor one run that does not read holds up the ticks.

package beamcli

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hostwait"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// steppedClock is a clock that every sleep moves at once.
type steppedClock struct {
	mu  sync.Mutex
	now time.Time
}

// newSteppedClock returns a clock at a fixed start.
func newSteppedClock() *steppedClock {
	return &steppedClock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
}

// Now returns the clock's time.
func (c *steppedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Sleep moves the clock forward by d.
func (c *steppedClock) Sleep(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// loopDeps returns the seams of a prime's dobby over clock that has no runs and no tasks.
func loopDeps(clock *steppedClock) dobbyengine.Deps {
	start := clock.Now()
	return dobbyengine.Deps{
		Now:           clock.Now,
		Awake:         func() time.Duration { return clock.Now().Sub(start) },
		Sleep:         func(_ context.Context, d time.Duration) { clock.Sleep(d) },
		Owner:         func() (string, bool, error) { return "", false, nil },
		StartTicks:    func() string { return "4242" },
		CheckBinary:   func(func(), func(error)) {},
		Log:           func(string, string, bool) {},
		Notice:        func(context.Context, string) error { return nil },
		Locked:        func() error { return nil },
		ProbeInterval: 10 * time.Second,
		Runs:          func() ([]dobbyengine.RunView, error) { return nil, nil },
		LoadConfig:    func() (dobbyengine.Config, error) { return dobbyengine.Config{MaxRuns: 3}, nil },
		Tasks:         func() ([]dobbyengine.TaskView, error) { return nil, nil },
	}
}

// loopGeometry returns the files of a prime's dobby under a temp directory.
func loopGeometry(t *testing.T) dobbyengine.Geometry {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "beam")
	return dobbyengine.Geometry{
		WorktreeName: "prime",
		LockPath:     filepath.Join(dir, dobbyengine.LockFileName),
		StatePath:    filepath.Join(dir, dobbyengine.StateFileName),
		LogPath:      filepath.Join(dir, "dobby.log"),
	}
}

func TestDobbyKeepsTickingWhileOriginIsUnreachable(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: it installs the process-wide host gate and probe.
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	// The hermetic git environment refuses the https transport, so no call reaches the network.
	gitkit.Git(t, h.BoardDir(), "remote", "set-url", "origin", "https://github.com/o/r.git")
	pull := func() error {
		_, _, err := fabricengine.NewBolt(h.BoardDir()).Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(h.Path))
		return err
	}
	tests := []struct {
		name string
		// wire has one seam of the dobby reach origin.
		wire func(deps *dobbyengine.Deps)
	}{
		{"FromTheProbesBoltPull", func(deps *dobbyengine.Deps) { deps.PullBolt = pull }},
		{"FromTheCatchUp", func(deps *dobbyengine.Deps) {
			deps.CatchUp = dobbyengine.CatchUpDeps{
				PullBolt:          pull,
				Register:          func() error { return nil },
				Runs:              func() ([]string, error) { return nil, nil },
				FetchRun:          func(string) error { return nil },
				ReadRun:           func(string) (dobbyengine.CatchUpRun, error) { return dobbyengine.CatchUpRun{}, nil },
				PushOwed:          func(string) error { return nil },
				HandOver:          func(string, string) error { return nil },
				ApplyPauseIntents: func([]string) error { return nil },
			}
		}},
		{"FromTheRunListing", func(deps *dobbyengine.Deps) {
			deps.Runs = func() ([]dobbyengine.RunView, error) {
				_ = pull()
				return nil, nil
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := newSteppedClock()
			gate := hostwait.Gate{Dir: t.TempDir(), Now: clock.Now, Sleep: clock.Sleep}
			t.Cleanup(gitexec.SetHostGate(gate))
			t.Cleanup(gitexec.SetHostProbe(func(context.Context, string, string) bool { return false }))
			// Five calls in a row did not reach the host, so its wait has grown to the longest one.
			for range 5 {
				if err := gate.NoteNetworkFailure("github.com", clock.Now()); err != nil {
					t.Fatalf("NoteNetworkFailure() = %v; want nil", err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			start := clock.Now()
			last, longest := start, time.Duration(0)
			deps := loopDeps(clock)
			tt.wire(&deps)
			deps.Tick = func(context.Context, dobbyengine.TickInput) (bool, error) {
				now := clock.Now()
				longest = max(longest, now.Sub(last))
				last = now
				if now.Sub(start) > time.Hour {
					cancel()
				}
				return false, nil
			}

			if err := dobbyengine.Run(ctx, loopGeometry(t), deps); err != nil {
				t.Fatalf("Run() = %v; want nil", err)
			}

			if longest > time.Minute {
				t.Errorf("longest gap between two ticks while origin is unreachable = %v; want at most 1m, since the probe interval is 10s", longest)
			}
		})
	}
}

func TestDobbyTellsOfARunWhoseUnreadableRecordStopsEveryTick(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.Location
	for _, slug := range []string{"broken", "healthy"} {
		hubforge.AddPair(t, h, slug)
		seedBattenRun(t, prime, slug)
	}
	mark := fabriclayout.HandOverMarkPath(h.Path, "broken")
	writeTextFile(t, mark, "{half a rec")

	clock := newSteppedClock()
	start := clock.Now()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	geom := loopGeometry(t)
	geom.BoardDir = h.BoardDir()
	pauseRecord := filepath.Join(t.TempDir(), "pause.json")
	parents := battencli.NewDobbyParents(prime)
	ticks := 0
	var notices []string
	deps := loopDeps(clock)
	deps.Runs = func() ([]dobbyengine.RunView, error) {
		if clock.Now().Sub(start) > time.Hour {
			cancel()
		}
		return battencli.DobbyRuns(prime, geom, parents, pauseRecord, runpusher.StartIfAhead)
	}
	deps.SpawnPass = func(string, bool, bool) (<-chan dobbyengine.PassExit, error) {
		exit := make(chan dobbyengine.PassExit, 1)
		exit <- dobbyengine.PassExit{}
		return exit, nil
	}
	deps.PauseCovers = func(string) (bool, error) { return false, nil }
	deps.Notice = func(_ context.Context, line string) error {
		if strings.HasPrefix(line, "broken: ") {
			notices = append(notices, line)
		}
		return nil
	}
	deps.Tick = func(context.Context, dobbyengine.TickInput) (bool, error) {
		ticks++
		return false, nil
	}

	if err := dobbyengine.Run(ctx, geom, deps); err != nil {
		t.Fatalf("Run() = %v; want nil", err)
	}

	if ticks == 0 {
		t.Errorf("whole ticks in an hour beside a run that does not read = 0; want the other runs served")
	}
	if len(notices) != 1 || !strings.Contains(notices[0], mark) {
		t.Errorf("notices of the run broken in that hour = %q; want one naming the file %s", notices, mark)
	}
}
