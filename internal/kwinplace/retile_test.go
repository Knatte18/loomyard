// retile_test.go pins the retile's tiles, report, records and lock over hand-built snapshots.

package kwinplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/google/go-cmp/cmp"
)

// retile runs the harness's flow over its hub, with mode answering each worktree's mode;
// nil answers same for all.
func (h *flowHarness) retile(mode func(worktree string) (string, error)) (RetileReport, error) {
	h.t.Helper()
	return h.retileWithin(context.Background(), mode)
}

// retileWithin runs the harness's flow over its hub under ctx, with mode answering each worktree's mode.
func (h *flowHarness) retileWithin(ctx context.Context, mode func(worktree string) (string, error)) (RetileReport, error) {
	h.t.Helper()
	return h.flow.Retile(ctx, h.retileRequest(mode))
}

// retileRequest returns the harness's hub as a request, with each worktree's mode answered by mode;
// nil answers same for all.
func (h *flowHarness) retileRequest(mode func(worktree string) (string, error)) RetileRequest {
	if mode == nil {
		mode = func(string) (string, error) { return "same", nil }
	}
	return RetileRequest{BoltDir: h.req.BoltDir, Mode: mode}
}

// offFor answers off for the named worktrees and same for every other.
func offFor(off ...string) func(string) (string, error) {
	return func(worktree string) (string, error) {
		if slices.Contains(off, worktree) {
			return "off", nil
		}
		return "same", nil
	}
}

// wantReport checks the retile's report and that it ran the applies want names, in order.
func (h *flowHarness) wantReport(got RetileReport, err error, want RetileReport, applies []ApplyOrder) {
	h.t.Helper()
	if err != nil {
		h.t.Fatalf("Retile() error = %v", err)
	}
	for _, list := range []*[]RetiledWindow{&want.Seated, &want.Retiled, &want.InPlace} {
		if *list == nil {
			*list = []RetiledWindow{}
		}
	}
	if want.NotPlaced == nil {
		want.NotPlaced = []UnplacedWindow{}
	}
	if diff := cmp.Diff(want, got); diff != "" {
		h.t.Errorf("Retile() report mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(applies, h.applies); diff != "" {
		h.t.Errorf("Retile() applies mismatch (-want +got):\n%s", diff)
	}
}

func TestFlow_Retile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	run := func(name string, body func(t *testing.T, h *flowHarness)) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body(t, newFlowHarness(t))
		})
	}

	run("AWindowOutOfItsTileGoesIntoAFreeTileOfItsHomeInKeyOrder", func(t *testing.T, h *flowHarness) {
		// Window 1 has left its home d2 for d1;
		// window 100 is no window of the hub.
		h.windows = []Window{planWindow(1, "d1"), planWindow(2, "d2"), planWindow(100, "d2")}
		h.seed(homed(1, "d2", 1))
		h.seed(homed(2, "d2", 0))
		got, err := h.retile(nil)
		h.wantReport(got, err,
			RetileReport{Retiled: []RetiledWindow{{"t2", "B1"}, {"t1", "B1"}}},
			[]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w2", "w1"}, Snaps: []Snap{{"w2", 0}, {"w1", 1}}}})
		if entry := ReadPlaces(h.path)["t1"]; entry.LastDesktop != "d2" || entry.Output != "DP" || entry.Home != "d2" || entry.OrderKey != 1 {
			t.Errorf("entry = %+v; want last seen on d2 on DP, still homed on d2 under key 1", entry)
		}
	})

	run("TheNamedDesktopTakesEveryHandledWindowAndBecomesItsHome", func(t *testing.T, h *flowHarness) {
		// Window 2 stands in a tile of d2 but is homed on d1, and window 3 has no home.
		minimized := planWindow(4, "d3")
		minimized.Minimized = true
		h.windows = []Window{planWindow(1, "d1"), planWindow(2, "d2"), planWindow(3, "d3"), minimized, planWindow(5, "d3")}
		h.tiles["d2"] = tilesHolding("w2", "", "")
		h.seed(homed(1, "d1", 0))
		h.seed(homed(2, "d1", 1))
		h.seed(homed(3, "", 0))
		h.seed(homed(4, "d3", 0))
		h.seed(homed(5, "d3", 1))
		got, err := h.flow.RetileTo(context.Background(), h.retileRequest(offFor("t5")), "B1")
		h.wantReport(got, err,
			RetileReport{
				Retiled:   []RetiledWindow{{"t1", "B1"}, {"t3", "B1"}},
				InPlace:   []RetiledWindow{{"t2", "B1"}},
				NotPlaced: []UnplacedWindow{{"t4", reasonMinimized}, {"t5", reasonOff}},
			},
			[]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1", "w3"}, Snaps: []Snap{{"w1", 1}, {"w3", 2}}}})
		places := ReadPlaces(h.path)
		for worktree, want := range map[string]string{"t1": "d2", "t2": "d2", "t3": "d2", "t4": "d3", "t5": "d3"} {
			if home := places[worktree].Home; home != want {
				t.Errorf("home of %s = %q; want %q", worktree, home, want)
			}
		}
	})

	run("AWindowThatFindsNoFreeTileOnTheNamedDesktopStaysAndTakesItsHome", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(1, "d1"), planWindow(2, "d1")}
		h.tiles["d2"] = tilesHolding("")
		h.seed(homed(1, "d1", 0))
		h.seed(homed(2, "d1", 1))
		got, err := h.flow.RetileTo(context.Background(), h.retileRequest(nil), "B1")
		h.wantReport(got, err,
			RetileReport{Retiled: []RetiledWindow{{"t1", "B1"}}, NotPlaced: []UnplacedWindow{{"t2", reasonFull}}},
			[]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1"}, Snaps: []Snap{{"w1", 0}}}})
		places := ReadPlaces(h.path)
		if moved := places["t1"]; moved.Home != "d2" || moved.LastDesktop != "d2" || moved.AwaitsHome {
			t.Errorf("entry of the moved window = %+v; want it homed and last seen on d2, awaiting nothing", moved)
		}
		if left := places["t2"]; left.Home != "d2" || left.LastDesktop != "d1" || left.AwaitsHome {
			t.Errorf("entry of the window left = %+v; want it homed on d2, last seen on d1 and awaiting nothing", left)
		}
	})

	run("AnUnknownDesktopNameIsRefusedWithTheNamesThereAre", func(t *testing.T, h *flowHarness) {
		h.seed(homed(1, "d2", 0))
		_, err := h.flow.RetileTo(context.Background(), h.retileRequest(nil), "B9")
		if err == nil || !strings.Contains(err.Error(), `"B0", "B1", "B2"`) {
			t.Errorf("RetileTo() error = %v; want one listing the desktops", err)
		}
		if home := ReadPlaces(h.path)["t1"].Home; home != "d2" || len(h.applies) != 0 {
			t.Errorf("home of t1, applies = %q, %d; want d2 and none", home, len(h.applies))
		}
	})

	run("AWindowGoingHomeTakesTheTileItCoversButNotOneAnotherWindowCovers", func(t *testing.T, h *flowHarness) {
		// Window 1 stands untiled over the second tile of its home d2;
		// window 100 is no window of the hub and stands over the first.
		home, other := planWindow(1, "d2"), planWindow(100, "d2")
		home.Frame = Rect{X: 100, Width: 100, Height: 100}
		other.Frame = Rect{Width: 100, Height: 100}
		h.windows = []Window{home, other}
		h.seed(homed(1, "d2", 0))
		got, err := h.retile(nil)
		h.wantReport(got, err,
			RetileReport{Retiled: []RetiledWindow{{"t1", "B1"}}},
			[]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1"}, Snaps: []Snap{{"w1", 1}}}})
	})

	run("AWindowStandingOnTheOnlyTileOfItsHomeTakesItOverAnEarlierKey", func(t *testing.T, h *flowHarness) {
		// Window 2 stands untiled over the one tile of d2,
		// and window 1, ahead of it in key order, sits on d1.
		standing := planWindow(2, "d2")
		standing.Frame = Rect{Width: 100, Height: 100}
		h.windows = []Window{planWindow(1, "d1"), standing}
		h.tiles["d2"] = tilesHolding("")
		h.seed(homed(1, "d2", 0))
		h.seed(homed(2, "d2", 1))
		got, err := h.retile(nil)
		h.wantReport(got, err,
			RetileReport{
				Seated:    []RetiledWindow{{"t1", "B0"}},
				Retiled:   []RetiledWindow{{"t2", "B1"}},
				NotPlaced: []UnplacedWindow{{"t1", reasonFull}},
			},
			[]ApplyOrder{
				{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w2"}, Snaps: []Snap{{"w2", 0}}},
				{TilingOutput: "DP", Desktop: "d1", Moved: []string{}, Snaps: []Snap{{"w1", 0}}},
			})
	})

	run("AHomeWhoseIDIsGoneIsFoundByNameAndRecordedAnew", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(1, "d1")}
		entry := homed(1, "gone", 0)
		entry.HomeName = "B1"
		h.seed(entry)
		got, err := h.retile(nil)
		h.wantReport(got, err,
			RetileReport{Retiled: []RetiledWindow{{"t1", "B1"}}},
			[]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1"}, Snaps: []Snap{{"w1", 0}}}})
		if entry := ReadPlaces(h.path)["t1"]; entry.Home != "d2" || entry.HomeName != "B1" || entry.HomeNumber != 2 {
			t.Errorf("entry = %+v; want it homed on d2, named B1 at position 2", entry)
		}
	})

	run("AWindowInATileOfItsHomeStaysInIt", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(1, "d2"), planWindow(2, "d2")}
		h.tiles["d2"] = tilesHolding("w2", "w1", "")
		h.seed(homed(1, "d2", 1))
		h.seed(homed(2, "d2", 0))
		got, err := h.retile(nil)
		h.wantReport(got, err, RetileReport{InPlace: []RetiledWindow{{"t1", "B1"}, {"t2", "B1"}}}, nil)
	})

	run("AWindowOnAnotherDesktopThanItsHomeGoesToItsHome", func(t *testing.T, h *flowHarness) {
		// Window 1 sits on d2 but is homed on d3.
		h.windows = []Window{planWindow(1, "d2"), planWindow(2, "d2")}
		h.seed(homed(1, "d3", 0))
		h.seed(homed(2, "d2", 0))
		got, err := h.retile(nil)
		h.wantReport(got, err,
			RetileReport{Retiled: []RetiledWindow{{"t2", "B1"}, {"t1", "B2"}}},
			[]ApplyOrder{
				{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w2"}, Snaps: []Snap{{"w2", 0}}},
				{TilingOutput: "DP", Desktop: "d3", Moved: []string{"w1"}, Snaps: []Snap{{"w1", 0}}},
			})
	})

	run("WindowsLeftWhereTheyAreAreNamedAndTheUntiledOnesSeated", func(t *testing.T, h *flowHarness) {
		minimized := planWindow(3, "d1")
		minimized.Minimized = true
		h.windows = []Window{planWindow(1, "d1"), planWindow(2, "d1"), minimized, planWindow(4, "d1"), planWindow(5, "d1"), planWindow(6, "d3")}
		h.seed(Entry{Worktree: "t1", PID: 1, Title: "T1!", Home: "d2"})
		h.seed(homed(2, "d2", 0))
		h.seed(homed(3, "d2", 1))
		h.seed(homed(4, "", 0))
		h.seed(homed(5, "d9", 0))
		h.seed(homed(6, "d2", 2))
		// Worktree t7's window is not open, so the report leaves it out.
		h.seed(homed(7, "d2", 3))
		got, err := h.retile(func(worktree string) (string, error) {
			switch worktree {
			case "t2":
				return "off", nil
			case "t6":
				return "", errors.New("mode unreadable")
			}
			return "same", nil
		})
		h.wantReport(got, err,
			RetileReport{
				Seated: []RetiledWindow{{"t4", "B0"}, {"t5", "B0"}},
				NotPlaced: []UnplacedWindow{
					{"t1", reasonPlacing},
					{"t2", reasonOff},
					{"t3", reasonMinimized},
					{"t4", reasonNoHome},
					{"t5", reasonHomeGone},
					{"t6", "mode unreadable"},
				},
			},
			[]ApplyOrder{{TilingOutput: "DP", Desktop: "d1", Moved: []string{}, Snaps: []Snap{{"w4", 0}, {"w5", 1}}}})
	})

	run("AHomeWithTooFewFreeTilesTakesTheWindowsThatFitInKeyOrder", func(t *testing.T, h *flowHarness) {
		// Window 100 is no window of the hub,
		// and it holds the first tile of d2.
		h.windows = []Window{planWindow(1, "d1"), planWindow(2, "d1"), planWindow(3, "d1"), planWindow(100, "d2")}
		h.tiles["d2"] = tilesHolding("w100", "", "")
		h.seed(homed(1, "d2", 0))
		h.seed(homed(2, "d2", 1))
		h.seed(homed(3, "d2", 2))
		got, err := h.retile(nil)
		h.wantReport(got, err,
			RetileReport{
				Seated:    []RetiledWindow{{"t3", "B0"}},
				Retiled:   []RetiledWindow{{"t1", "B1"}, {"t2", "B1"}},
				NotPlaced: []UnplacedWindow{{"t3", reasonFull}},
			},
			[]ApplyOrder{
				{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1", "w2"}, Snaps: []Snap{{"w1", 1}, {"w2", 2}}},
				{TilingOutput: "DP", Desktop: "d1", Moved: []string{}, Snaps: []Snap{{"w3", 0}}},
			})
	})

	run("AWindowInATileOfAFullHomeStaysAndTheOneThatDoesNotFitIsNamed", func(t *testing.T, h *flowHarness) {
		// Windows 100 and 101 are of worktrees whose mode is off, so they stay where they sit and hold their tiles.
		h.windows = []Window{planWindow(1, "d1"), planWindow(2, "d2"), planWindow(100, "d2"), planWindow(101, "d2")}
		h.tiles["d2"] = tilesHolding("w2", "w100", "w101")
		h.seed(homed(1, "d2", 0))
		h.seed(homed(2, "d2", 1))
		h.seed(homed(100, "d2", 2))
		h.seed(homed(101, "d2", 3))
		got, err := h.retile(offFor("t100", "t101"))
		h.wantReport(got, err,
			RetileReport{
				Seated:    []RetiledWindow{{"t1", "B0"}},
				InPlace:   []RetiledWindow{{"t2", "B1"}},
				NotPlaced: []UnplacedWindow{{"t100", reasonOff}, {"t101", reasonOff}, {"t1", reasonFull}},
			},
			[]ApplyOrder{{TilingOutput: "DP", Desktop: "d1", Moved: []string{}, Snaps: []Snap{{"w1", 0}}}})
	})

	run("AMemberOnAnotherScreenIsNotInPlace", func(t *testing.T, h *flowHarness) {
		elsewhere := planWindow(1, "d2")
		elsewhere.Output = "HDMI"
		h.windows = []Window{elsewhere, planWindow(2, "d2")}
		h.tiles["d2"] = tilesHolding("w2", "w1", "")
		h.seed(homed(1, "d2", 1))
		h.seed(homed(2, "d2", 0))
		got, err := h.retile(nil)
		h.wantReport(got, err,
			RetileReport{Retiled: []RetiledWindow{{"t1", "B1"}}, InPlace: []RetiledWindow{{"t2", "B1"}}},
			[]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1"}, Snaps: []Snap{{"w1", 2}}}})
	})

	run("AFailedApplyLeavesOnlyItsDesktopsWindows", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(1, "d1"), planWindow(2, "d1")}
		h.seed(homed(1, "d2", 0))
		h.seed(homed(2, "d3", 0))
		h.report = func(order ApplyOrder) (ApplyReport, error) {
			if order.Desktop == "d2" {
				return ApplyReport{}, errors.New("apply broke")
			}
			return h.apply(order)
		}
		got, err := h.retile(nil)
		h.wantReport(got, err,
			RetileReport{
				Seated:    []RetiledWindow{{"t1", "B0"}},
				Retiled:   []RetiledWindow{{"t2", "B2"}},
				NotPlaced: []UnplacedWindow{{"t1", "apply broke"}},
			},
			[]ApplyOrder{
				{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1"}, Snaps: []Snap{{"w1", 0}}},
				{TilingOutput: "DP", Desktop: "d3", Moved: []string{"w2"}, Snaps: []Snap{{"w2", 0}}},
				{TilingOutput: "DP", Desktop: "d1", Moved: []string{}, Snaps: []Snap{{"w1", 0}}},
			})
		places := ReadPlaces(h.path)
		if home, moved := places["t1"].Home, places["t2"].LastDesktop; home != "d2" || moved != "d3" {
			t.Errorf("home of t1, last desktop of t2 = %q, %q; want d2 left alone for the failed apply and d3", home, moved)
		}
	})

	run("AnEndedContextKeepsWhatWasDone", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(1, "d1"), planWindow(2, "d1")}
		h.seed(homed(1, "d2", 0))
		h.seed(homed(2, "d3", 0))
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		h.report = func(order ApplyOrder) (ApplyReport, error) {
			if order.Desktop == "d3" {
				cancel()
				return ApplyReport{}, ctx.Err()
			}
			return h.apply(order)
		}
		got, err := h.retileWithin(ctx, nil)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Retile() error = %v; want %v", err, context.Canceled)
		}
		want := RetileReport{Seated: []RetiledWindow{}, Retiled: []RetiledWindow{{"t1", "B1"}}, InPlace: []RetiledWindow{}, NotPlaced: []UnplacedWindow{}}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("Retile() report mismatch (-want +got):\n%s", diff)
		}
		if last := ReadPlaces(h.path)["t1"].LastDesktop; last != "d2" {
			t.Errorf("last desktop of t1 = %q; want d2", last)
		}
	})

	run("AnEntryThatTookANewerWindowIsNotRecorded", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(1, "d1")}
		h.seed(homed(1, "d2", 0))
		h.report = func(order ApplyOrder) (ApplyReport, error) {
			h.reopen("t1", 50)
			return h.apply(order)
		}
		if _, err := h.retile(nil); err != nil {
			t.Fatalf("Retile() error = %v", err)
		}
		if last := ReadPlaces(h.path)["t1"].LastDesktop; last != "" {
			t.Errorf("last desktop of t1 = %q; want it unchanged", last)
		}
	})

	run("AnApplyThatOmitsAWindowLeavesItUnplaced", func(t *testing.T, h *flowHarness) {
		h.windows = []Window{planWindow(1, "d1"), planWindow(2, "d1")}
		h.seed(homed(1, "d2", 0))
		h.seed(homed(2, "d2", 1))
		// Only the first apply leaves window 2 off its home.
		h.report = func(order ApplyOrder) (ApplyReport, error) {
			if len(h.applies) > 1 {
				return h.apply(order)
			}
			return h.apply(ApplyOrder{TilingOutput: order.TilingOutput, Desktop: order.Desktop, Moved: []string{"w1"}, Snaps: order.Snaps[:1]})
		}
		got, err := h.retile(nil)
		h.wantReport(got, err,
			RetileReport{
				Seated:    []RetiledWindow{{"t2", "B0"}},
				Retiled:   []RetiledWindow{{"t1", "B1"}},
				NotPlaced: []UnplacedWindow{{"t2", reasonNotLanded}},
			},
			[]ApplyOrder{
				{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1", "w2"}, Snaps: []Snap{{"w1", 0}, {"w2", 1}}},
				{TilingOutput: "DP", Desktop: "d1", Moved: []string{}, Snaps: []Snap{{"w2", 0}}},
			})
	})

	run("AHeldLockMovesNothing", func(t *testing.T, h *flowHarness) {
		h.seed(homed(1, "d2", 0))
		holder, err := lock.AcquireWriteLock(h.flow.lockPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = holder.Release() })
		h.flow.lockWait = 50 * time.Millisecond
		// The note ends with this process's command line and take time, so only its start is fixed.
		want := fmt.Sprintf("kwinplace: placement lock %s not free within 50ms of waiting (held by pid %d running `", h.flow.lockPath, os.Getpid())
		if _, err := h.retile(nil); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("Retile() error = %v; want it to start with %q", err, want)
		}
		if len(h.queries) != 0 || len(h.applies) != 0 {
			t.Errorf("queries, applies = %d, %d; want none", len(h.queries), len(h.applies))
		}
	})

	run("NoPerDesktopTilingMovesNothing", func(t *testing.T, h *flowHarness) {
		h.seed(homed(1, "d2", 0))
		h.tiled = false
		want := "kwinplace: retiling is unsupported: KWin does not tile each desktop on its own"
		if _, err := h.retile(nil); err == nil || err.Error() != want {
			t.Errorf("Retile() error = %v; want %q", err, want)
		}
		if len(h.applies) != 0 {
			t.Errorf("applies = %d; want none", len(h.applies))
		}
	})
}
