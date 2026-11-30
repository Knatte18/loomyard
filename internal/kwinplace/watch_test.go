// watch_test.go pins the wait for a placed window to close and the grid built again on the desktop it left.

package kwinplace

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/google/go-cmp/cmp"
)

// retileRequest is the harness's hub as a retile or a regrid is told it, every worktree's mode answered by mode;
// nil answers same for all.
func (h *flowHarness) retileRequest(mode func(worktree string) (string, error)) RetileRequest {
	if mode == nil {
		mode = func(string) (string, error) { return "same", nil }
	}
	return RetileRequest{
		BoltDir:       h.req.BoltDir,
		OtherBoltDirs: h.req.OtherBoltDirs,
		MinTileWidth:  h.req.MinTileWidth,
		MinTileHeight: h.req.MinTileHeight,
		Mode:          mode,
	}
}

// wantApplies checks that the flow ran the applies want names, in order.
func (h *flowHarness) wantApplies(want []ApplyOrder) {
	h.t.Helper()
	if diff := cmp.Diff(want, h.applies); diff != "" {
		h.t.Errorf("applies mismatch (-want +got):\n%s", diff)
	}
}

func TestFlow_RegridAfterClose(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	run := func(name string, body func(t *testing.T, h *flowHarness)) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body(t, newFlowHarness(t))
		})
	}
	// closedOn records window 1 as last seen on desktop, its process alive for the first checks of it.
	closedOn := func(h *flowHarness, desktop string, checks int) {
		closed := homed(1, desktop, 2)
		closed.LastDesktop = desktop
		h.seed(closed)
		h.alive = func(pid int) bool {
			if pid != 1 || checks == 0 {
				return false
			}
			checks--
			return true
		}
	}

	run("TheDesktopTheWindowLeftIsBuiltAgain", func(t *testing.T, h *flowHarness) {
		closedOn(h, "d2", 6)
		// Window 4 is homed elsewhere and window 100 is of no hub.
		h.windows = []Window{planWindow(2, "d2"), planWindow(3, "d2"), planWindow(4, "d2"), planWindow(100, "d2")}
		h.seed(homed(2, "d2", 1))
		h.seed(homed(3, "d2", 0))
		h.seed(homed(4, "d3", 0))
		if err := h.flow.RegridAfterClose(context.Background(), h.retileRequest(offFor()), "t1", 1, "d3"); err != nil {
			t.Fatalf("RegridAfterClose() error = %v", err)
		}
		want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second, 8 * time.Second}
		if !slices.Equal(h.sleeps, want) {
			t.Errorf("sleeps = %v; want %v", h.sleeps, want)
		}
		ids := []string{"w3", "w2", "w4"}
		h.wantApplies([]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Rows: 1, Cols: 3, Zones: ids, Moved: ids}})
	})

	run("AnEntryThatTookANewerWindowBuildsTheGridTheWindowWasPlacedIn", func(t *testing.T, h *flowHarness) {
		closedOn(h, "d3", 0)
		h.reopen("t1", 50)
		h.windows = []Window{planWindow(2, "d2")}
		h.seed(homed(2, "d2", 0))
		if err := h.flow.RegridAfterClose(context.Background(), h.retileRequest(offFor()), "t1", 1, "d2"); err != nil {
			t.Fatalf("RegridAfterClose() error = %v", err)
		}
		h.wantApplies([]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Rows: 1, Cols: 1, Zones: []string{"w2"}, Moved: []string{"w2"}}})
	})

	run("AHeldPlacementLockIsTriedAgain", func(t *testing.T, h *flowHarness) {
		closedOn(h, "d2", 0)
		holder, err := lock.AcquireWriteLock(h.flow.lockPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = holder.Release() })
		h.flow.lockWait = 50 * time.Millisecond
		err = h.flow.RegridAfterClose(context.Background(), h.retileRequest(offFor()), "t1", 1, "d2")
		if err == nil || !strings.Contains(err.Error(), "placement lock") {
			t.Errorf("RegridAfterClose() error = %v; want one naming the placement lock", err)
		}
		if want := []time.Duration{defaultRetryPause, defaultRetryPause}; !slices.Equal(h.sleeps, want) {
			t.Errorf("sleeps = %v; want %v", h.sleeps, want)
		}
	})

	run("AnEndedContextBuildsNoGrid", func(t *testing.T, h *flowHarness) {
		h.alive = func(int) bool { return true }
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		h.onSleep = func(int) { cancel() }
		if err := h.flow.RegridAfterClose(ctx, h.retileRequest(offFor()), "t1", 1, "d2"); !errors.Is(err, context.Canceled) {
			t.Errorf("RegridAfterClose() error = %v; want %v", err, context.Canceled)
		}
		if len(h.queries) != 0 {
			t.Errorf("queries = %d; want none", len(h.queries))
		}
	})
}

func TestFlow_Regrid(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	run := func(name string, body func(t *testing.T, h *flowHarness)) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body(t, newFlowHarness(t))
		})
	}
	regrid := func(h *flowHarness, desktop string, mode func(string) (string, error)) error {
		return h.flow.Regrid(context.Background(), h.retileRequest(mode), desktop)
	}

	run("WindowsLeftOutKeepTheirZoneAfterTheOthers", func(t *testing.T, h *flowHarness) {
		minimized := planWindow(5, "d2")
		minimized.Minimized = true
		h.windows = []Window{planWindow(2, "d2"), planWindow(3, "d2"), minimized}
		h.seed(homed(2, "d2", 0))
		h.seed(homed(3, "d2", 1))
		h.seed(homed(5, "d2", 2))
		if err := regrid(h, "d2", offFor("t2")); err != nil {
			t.Fatalf("Regrid() error = %v", err)
		}
		h.wantApplies([]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Rows: 1, Cols: 2, Zones: []string{"w3", "w2"}, Moved: []string{"w3"}}})
	})

	run("AnotherHubsWindowKeepsItsZoneAfterTheOthers", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(60, "d2"), planWindow(2, "d2")}
		h.seed(homed(2, "d2", 0))
		// The other hub's entry is written during the locked query, so only a read after it sees it.
		boltDir := h.seedOtherHub()
		h.onQuery = func(int) { h.writeOtherHub(boltDir, homed(60, "d2", 0)) }
		if err := regrid(h, "d2", offFor()); err != nil {
			t.Fatalf("Regrid() error = %v", err)
		}
		h.wantApplies([]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Rows: 1, Cols: 2, Zones: []string{"w2", "w60"}, Moved: []string{"w2"}}})
	})

	run("AWindowStillBeingPlacedKeepsItsZoneAfterTheOthers", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(2, "d2"), planWindow(3, "d2"), planWindow(4, "d2")}
		h.seed(homed(2, "d2", 1))
		h.seed(homed(3, "d2", 2))
		placing := homed(4, "d2", 0)
		placing.SettledBy = 0
		h.seed(placing)
		if err := regrid(h, "d2", offFor()); err != nil {
			t.Fatalf("Regrid() error = %v", err)
		}
		h.wantApplies([]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Rows: 1, Cols: 3, Zones: []string{"w2", "w3", "w4"}, Moved: []string{"w2", "w3"}}})
	})

	run("WindowsPastADesktopsCapacityMoveOnBeforeTheRegrid", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(2, "d2"), planWindow(3, "d2"), planWindow(4, "d2"), planWindow(5, "d2")}
		for n := 2; n <= 5; n++ {
			h.seed(homed(n, "d2", n))
		}
		// Window 6, still being placed, sits on the desktop window 5 goes to.
		h.windows = append(h.windows, planWindow(6, "d3"))
		placing := homed(6, "d3", 0)
		placing.SettledBy = 0
		h.seed(placing)
		h.report = h.landing
		if err := regrid(h, "d2", offFor()); err != nil {
			t.Fatalf("Regrid() error = %v", err)
		}
		ids := []string{"w2", "w3", "w4"}
		h.wantApplies([]ApplyOrder{
			{TilingOutput: "DP", Desktop: "d3", Rows: 1, Cols: 2, Zones: []string{"w5", "w6"}, Moved: []string{"w5"}},
			{TilingOutput: "DP", Desktop: "d2", Rows: 1, Cols: 3, Zones: ids, Moved: []string{}},
			{TilingOutput: "DP", Desktop: "d2", Rows: 1, Cols: 3, Zones: ids, Moved: ids},
		})
	})

	run("AMoveThatFindsTheScriptLockTakenFailsTheRegrid", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(2, "d2"), planWindow(3, "d2"), planWindow(4, "d2"), planWindow(5, "d2")}
		for n := 2; n <= 5; n++ {
			h.seed(homed(n, "d2", n))
		}
		// Only the move's apply finds the lock taken.
		h.report = func(order ApplyOrder) (ApplyReport, error) {
			if len(h.applies) == 1 {
				return ApplyReport{}, errScriptLockBusy
			}
			return movedReport(order)
		}
		if err := regrid(h, "d2", offFor()); !errors.Is(err, errScriptLockBusy) {
			t.Errorf("Regrid() error = %v; want %v", err, errScriptLockBusy)
		}
	})

	run("AStandingGridIsLeftUntouched", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(2, "d2"), planWindow(3, "d2")}
		h.tiles = map[string][]Tile{"d2": {{Windows: []string{"w3"}}, {Windows: []string{"w2"}}}}
		h.seed(homed(2, "d2", 1))
		h.seed(homed(3, "d2", 0))
		if err := regrid(h, "d2", offFor()); err != nil {
			t.Fatalf("Regrid() error = %v", err)
		}
		if len(h.applies) != 0 {
			t.Errorf("applies = %+v; want none", h.applies)
		}
	})

	run("ADesktopThatIsGoneOrHoldsNoWindowOfTheHubIsLeftUntouched", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(100, "d2")}
		for _, desktop := range []string{"d9", "d2"} {
			if err := regrid(h, desktop, offFor()); err != nil {
				t.Errorf("Regrid(%s) error = %v", desktop, err)
			}
		}
		if len(h.applies) != 0 {
			t.Errorf("applies = %+v; want none", h.applies)
		}
	})
}
