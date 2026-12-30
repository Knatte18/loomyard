// seat_test.go pins which untiled windows of the hub a seating puts into which free tiles.

package kwinplace

import (
	"context"
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// hubWindow adds the settled window n of the hub on desktop, homed and last seen there.
func (h *flowHarness) hubWindow(n int, desktop string) {
	h.t.Helper()
	h.windows = append(h.windows, planWindow(n, desktop))
	entry := homed(n, desktop, n)
	entry.LastDesktop = desktop
	h.seed(entry)
}

// seat seats the hub's untiled windows on the harness's screen, with mode answering each worktree's mode;
// nil answers same for all.
func (h *flowHarness) seat(mode func(worktree string) (string, error)) {
	h.t.Helper()
	tilingOutput, err := h.flow.ReadTilingOutput(context.Background())
	if err != nil {
		h.t.Fatalf("ReadTilingOutput() error = %v", err)
	}
	snap, err := h.flow.queryTiling(context.Background(), tilingOutput)
	if err != nil {
		h.t.Fatalf("queryTiling() error = %v", err)
	}
	h.flow.seatUntiled(context.Background(), tilingOutput, snap, h.retileRequest(mode))
}

func TestFlow_SeatUntiled(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	modes := func(worktree string) (string, error) {
		switch worktree {
		case "t3":
			return "off", nil
		case "t8":
			return "", errors.New("mode unreadable")
		}
		return "same", nil
	}
	tests := []struct {
		name  string
		setup func(h *flowHarness)
		want  []ApplyOrder
		// lastDesktop is the last desktop each named worktree is recorded on afterwards.
		// Each window is homed on the desktop it started on, and awaits that home once it is recorded elsewhere.
		lastDesktop map[string]string
	}{
		{
			name: "AnUntiledWindowTakesTheFirstFreeTileOfItsDesktop",
			setup: func(h *flowHarness) {
				h.hubWindow(2, "d2")
				h.hubWindow(3, "d2")
				h.tiles["d2"] = tilesHolding("w3", "", "")
			},
			want:        []ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{}, Snaps: []Snap{{"w2", 1}}}},
			lastDesktop: map[string]string{"t2": "d2"},
		},
		{
			name: "AnUntiledWindowTakesTheTileItCoversButNotOneAnotherWindowCovers",
			setup: func(h *flowHarness) {
				h.hubWindow(2, "d2")
				h.windows[0].Frame = Rect{X: 100, Width: 100, Height: 100}
				// Window 7 is no window of the hub, and it stands over the first tile of d2.
				other := planWindow(7, "d2")
				other.Frame = Rect{Width: 100, Height: 100}
				h.windows = append(h.windows, other)
			},
			want:        []ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{}, Snaps: []Snap{{"w2", 1}}}},
			lastDesktop: map[string]string{"t2": "d2"},
		},
		{
			name: "NoWindowFromAFullDesktopIsPutOverOneThatStandsOnTheOnlyFreeTile",
			setup: func(h *flowHarness) {
				h.hubWindow(2, "d1")
				h.hubWindow(4, "d2")
				h.windows[1].Frame = Rect{Width: 100, Height: 100}
				h.hubWindow(10, "d1")
				h.hubWindow(11, "d3")
				h.tiles["d1"] = tilesHolding("w10")
				h.tiles["d2"] = tilesHolding("")
				h.tiles["d3"] = tilesHolding("w11")
			},
			want:        []ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{}, Snaps: []Snap{{"w4", 0}}}},
			lastDesktop: map[string]string{"t2": "d1", "t4": "d2"},
		},
		{
			name: "AnUntiledWindowOnAFullDesktopGoesToALaterDesktopsFreeTile",
			setup: func(h *flowHarness) {
				for n := 2; n <= 5; n++ {
					h.hubWindow(n, "d2")
				}
				h.tiles["d2"] = tilesHolding("w3", "w4", "w5")
			},
			want:        []ApplyOrder{{TilingOutput: "DP", Desktop: "d3", Moved: []string{"w2"}, Snaps: []Snap{{"w2", 0}}}},
			lastDesktop: map[string]string{"t2": "d3"},
		},
		{
			name: "NoFreeTileFromItsDesktopOnLeavesTheWindowAndTheTiledOnesStay",
			setup: func(h *flowHarness) {
				for n := 2; n <= 8; n++ {
					desktop := "d2"
					if n > 5 {
						desktop = "d3"
					}
					h.hubWindow(n, desktop)
				}
				h.tiles["d2"] = tilesHolding("w3", "w4", "w5")
				h.tiles["d3"] = tilesHolding("w6", "w7", "w8")
			},
			lastDesktop: map[string]string{"t2": "d2", "t3": "d2", "t6": "d3"},
		},
		{
			name: "EachDestinationDesktopGetsOneApplyInDesktopOrder",
			setup: func(h *flowHarness) {
				for _, n := range []int{2, 4, 10, 11} {
					h.hubWindow(n, "d1")
				}
				h.tiles["d1"] = tilesHolding("w10", "w11", "")
			},
			want: []ApplyOrder{
				{TilingOutput: "DP", Desktop: "d1", Moved: []string{}, Snaps: []Snap{{"w2", 2}}},
				{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w4"}, Snaps: []Snap{{"w4", 0}}},
			},
			lastDesktop: map[string]string{"t2": "d1", "t4": "d2"},
		},
		{
			name: "WindowsThatAreNotToBeSeatedStay",
			setup: func(h *flowHarness) {
				for n := 2; n <= 6; n++ {
					h.hubWindow(n, "d1")
				}
				// Window 2's placement is still running, window 3's mode is off and window 8's mode cannot be read.
				unsettled := homed(2, "d1", 2)
				unsettled.SettledBy = 0
				h.seed(unsettled)
				h.windows[2].Minimized = true
				h.windows[3].Output = "HDMI"
				h.windows[4].Desktops = []string{"d1", "d2"}
				// Window 7 is no window of the hub, as no entry names it.
				h.windows = append(h.windows, planWindow(7, "d1"))
				h.hubWindow(8, "d1")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newFlowHarness(t)
			h.windows = nil
			tt.setup(h)
			h.seat(modes)
			h.wantApplies(tt.want)
			places := ReadPlaces(h.path)
			for worktree, want := range tt.lastDesktop {
				entry := places[worktree]
				if entry.LastDesktop != want {
					t.Errorf("last desktop of %s = %q; want %q", worktree, entry.LastDesktop, want)
				}
				if wantAwaits := want != entry.Home; entry.AwaitsHome != wantAwaits {
					t.Errorf("%s awaits its home %s = %v; want %v", worktree, entry.Home, entry.AwaitsHome, wantAwaits)
				}
			}
		})
	}
}
