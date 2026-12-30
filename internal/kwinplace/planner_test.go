// planner_test.go pins the parent anchor, the current order and the planned placement.

package kwinplace

import (
	"cmp"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOrchDesktop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The orch's terminal is process 9, and its tmux client 900 runs under 901, a shell the terminal started.
	// Client 950 runs under 951, a child of init.
	parents := map[int]int{900: 901, 901: 9, 9: 1, 950: 951, 951: 1}
	parentOf := func(pid int) (int, bool) {
		parent, known := parents[pid]
		return parent, known
	}
	terminal := planWindow(9, "d2")
	onEvery := planWindow(9, "d1", "d2", "d3")
	secondWindow := planWindow(9, "d3")
	secondWindow.InternalID = "w9b"
	tests := []struct {
		name    string
		windows []Window
		clients []int
		want    string
		// why is what the reason holds when no desktop is found.
		why string
	}{
		{name: "TheTerminalUpTheClientsChain", windows: []Window{planWindow(1, "d1"), terminal}, clients: []int{900}, want: "d2"},
		{name: "AWindowOfTheClientItself", windows: []Window{terminal}, clients: []int{9}, want: "d2"},
		{name: "TheFirstClientWithAWindowDecides", windows: []Window{terminal}, clients: []int{950, 900}, want: "d2"},
		{name: "NoClient", windows: []Window{terminal}, why: "no terminal client is attached"},
		{name: "NoWindowUpTheChain", windows: []Window{planWindow(1, "d1")}, clients: []int{900}, why: "KWin shows no window"},
		{name: "AnUnknownParentEndsTheWalk", windows: []Window{terminal}, clients: []int{777}, why: "KWin shows no window"},
		{name: "ATerminalOnEveryDesktop", windows: []Window{onEvery}, clients: []int{900}, why: "several desktops or on all"},
		{name: "ATerminalWithWindowsOnTwoDesktops", windows: []Window{terminal, secondWindow}, clients: []int{900}, why: "several desktops or on all"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, why := OrchDesktop(Snapshot{Windows: tt.windows}, tt.clients, parentOf)
			if got != tt.want {
				t.Errorf("OrchDesktop() = %q; want %q", got, tt.want)
			}
			if (tt.why == "") != (why == "") || !strings.Contains(why, tt.why) {
				t.Errorf("OrchDesktop() reason = %q; want one holding %q", why, tt.why)
			}
		})
	}
}

// zone returns a 100 by 100 zone at x holding the named windows, with a padding of 4.
func zone(x float64, windows ...string) Tile {
	return Tile{AbsoluteGeometry: Rect{X: x, Width: 100, Height: 100}, Padding: 4, Windows: windows}
}

// tilesHolding returns one tile per argument, side by side, holding the window of that internal id, none for "".
func tilesHolding(windowIDs ...string) []Tile {
	tiles := make([]Tile, 0, len(windowIDs))
	for i, id := range windowIDs {
		if id == "" {
			tiles = append(tiles, zone(float64(i)*100))
			continue
		}
		tiles = append(tiles, zone(float64(i)*100, id))
	}
	return tiles
}

func TestCurrentOrder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	window := func(id string, stacking int) Window { return Window{InternalID: id, Stacking: stacking} }
	startingAt := func(id string, stacking int, x float64) Window {
		return Window{InternalID: id, Stacking: stacking, Frame: Rect{X: x, Y: 4}}
	}
	tests := []struct {
		name    string
		tiles   []Tile
		windows []Window
		want    []string
	}{
		{"TiledInZoneOrder", []Tile{zone(0, "b"), zone(100, "a")}, []Window{window("a", 0), window("b", 1)}, []string{"b", "a"}},
		{
			"UntiledAtAZoneCornerCountsInThatZone",
			[]Tile{zone(0), zone(100, "b")},
			[]Window{window("b", 0), startingAt("a", 1, 4)},
			[]string{"a", "b"},
		},
		{
			"UntiledInNoZoneGoLastByStacking",
			[]Tile{zone(0, "c")},
			[]Window{startingAt("b", 2, 50), startingAt("a", 1, 60), window("c", 3)},
			[]string{"c", "a", "b"},
		},
		{"NoZonesOrdersByStacking", nil, []Window{window("b", 2), window("a", 1)}, []string{"a", "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := CurrentOrder(tt.tiles, tt.windows); !slices.Equal(got, tt.want) {
				t.Errorf("CurrentOrder() = %q; want %q", got, tt.want)
			}
		})
	}
}

// planWindow is a window of a planned desktop, its process id being n and its title "T<n>!".
func planWindow(n int, desktops ...string) Window {
	return Window{
		InternalID:    "w" + strconv.Itoa(n),
		PID:           n,
		ResourceClass: konsoleResourceClass,
		Caption:       "T" + strconv.Itoa(n) + "!",
		Desktops:      desktops,
		Output:        "DP",
		Stacking:      n,
	}
}

// homed returns an entry for worktree t<n> with PID and SettledBy both n, Home set to home and OrderKey set to key.
func homed(n int, home string, key int) Entry {
	return Entry{Worktree: "t" + strconv.Itoa(n), PID: n, Title: "T" + strconv.Itoa(n) + "!", SettledBy: n, Home: home, OrderKey: key}
}

func TestPlan(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// fullOn returns windows numbered from first, three on each desktop, and the tiles they fill.
	fullOn := func(first int, desktops ...string) ([]Window, map[string][]Tile) {
		var windows []Window
		tiles := map[string][]Tile{}
		for _, desktop := range desktops {
			var ids []string
			for range 3 {
				window := planWindow(first, desktop)
				windows = append(windows, window)
				ids = append(ids, window.InternalID)
				first++
			}
			tiles[desktop] = tilesHolding(ids...)
		}
		return windows, tiles
	}
	d1Windows, d1Full := fullOn(2, "d1")
	d2Windows, d2Full := fullOn(2, "d2")
	d3Windows, d3Full := fullOn(2, "d3")
	laterWindows, laterFull := fullOn(2, "d2", "d3")
	minimized := planWindow(3, "d1")
	minimized.Minimized = true
	// covering returns window n on desktop, in no tile, its frame the size of a tile and starting at x.
	covering := func(n int, desktop string, x float64) Window {
		window := planWindow(n, desktop)
		window.Frame = Rect{X: x, Width: 100, Height: 100}
		return window
	}
	minimizedCovering := covering(2, "d1", 0)
	minimizedCovering.Minimized = true
	onEveryDesktop := covering(2, "d1", 0)
	onEveryDesktop.Desktops = nil
	onAnotherScreen := covering(2, "d1", 0)
	onAnotherScreen.Output = "HDMI"
	// formerHome returns the placed window's home on a desktop whose id is gone, with the given name and number.
	formerHome := func(name string, number int) Entry {
		entry := homed(1, "gone", 0)
		entry.HomeName, entry.HomeNumber = name, number
		return entry
	}

	// Every desktop has three free tiles unless a row sets its own, and the placed window is worktree t1.
	tests := []struct {
		name       string
		windows    []Window
		tiles      map[string][]Tile
		places     []Entry
		mode       string
		prime      bool
		anchor     string
		output     string
		noDesktops bool
		// windowID is the placed window's internal id.
		windowID string

		target string
		tile   int
		// start is the desktop the plan started at, "" for target.
		start      string
		overflowed bool
		warning    string
	}{
		{
			name:    "TheFirstFreeTileIsTaken",
			windows: []Window{planWindow(2, "d1"), planWindow(4, "d1")},
			tiles:   map[string][]Tile{"d1": tilesHolding("w2", "", "w4")},
			mode:    "same", anchor: "d1",
			target: "d1", tile: 1,
		},
		{
			name:    "ATileHoldingAMinimizedWindowIsFree",
			windows: []Window{minimized, planWindow(4, "d1"), planWindow(5, "d1")},
			tiles:   map[string][]Tile{"d1": tilesHolding("w3", "w4", "w5")},
			mode:    "same", anchor: "d1",
			target: "d1", tile: 0,
		},
		{
			name:    "ATileAnUntiledWindowCoversIsTaken",
			windows: []Window{covering(2, "d1", 0)},
			mode:    "same", anchor: "d1",
			target: "d1", tile: 1,
		},
		{
			name:    "AnUntiledWindowOnEveryDesktopCoversATileHere",
			windows: []Window{onEveryDesktop},
			mode:    "same", anchor: "d1",
			target: "d1", tile: 1,
		},
		{
			name:    "AnUntiledWindowOnAnotherScreenCoversNoTile",
			windows: []Window{onAnotherScreen},
			mode:    "same", anchor: "d1",
			target: "d1", tile: 0,
		},
		{
			name:    "AWindowOverHalfOfTwoTilesLeavesBothFree",
			windows: []Window{covering(2, "d1", 50)},
			mode:    "same", anchor: "d1",
			target: "d1", tile: 0,
		},
		{
			name:    "AMinimizedUntiledWindowCoversNoTile",
			windows: []Window{minimizedCovering},
			mode:    "same", anchor: "d1",
			target: "d1", tile: 0,
		},
		{
			name:    "AnUntiledWindowOnAnotherDesktopCoversNoTileHere",
			windows: []Window{covering(2, "d2", 0)},
			mode:    "same", anchor: "d1",
			target: "d1", tile: 0,
		},
		{
			name:    "AWindowATileHoldsCoversNoOtherTile",
			windows: []Window{covering(2, "d1", 0)},
			tiles:   map[string][]Tile{"d1": tilesHolding("", "", "w2")},
			mode:    "same", anchor: "d1",
			target: "d1", tile: 0,
		},
		{
			name:     "ThePlacedWindowCoversNoTile",
			windows:  []Window{covering(1, "d1", 0)},
			windowID: "w1",
			mode:     "same", anchor: "d1",
			target: "d1", tile: 0,
		},
		{
			name:    "AFullDesktopIsPassed",
			windows: d2Windows,
			tiles:   d2Full,
			mode:    "next", anchor: "d1",
			target: "d3", tile: 0, start: "d2", overflowed: true,
		},
		{
			name:  "AnUnsplitDesktopTakesOneWindow",
			tiles: map[string][]Tile{"d1": tilesHolding("")},
			mode:  "same", anchor: "d1",
			target: "d1", tile: 0,
		},
		{
			name:    "AnUnsplitDesktopHoldingAWindowIsPassed",
			windows: []Window{planWindow(2, "d1")},
			tiles:   map[string][]Tile{"d1": tilesHolding("w2")},
			mode:    "same", anchor: "d1",
			target: "d2", tile: 0, start: "d1", overflowed: true,
		},
		{
			name:    "EveryDesktopFromTheStartFullGoesUntiledOntoTheLast",
			windows: laterWindows,
			tiles:   laterFull,
			mode:    "same", anchor: "d2",
			target: "d3", tile: -1, start: "d2", overflowed: true,
		},
		{
			name: "NextFromTheLastDesktopTakesItsFreeTile",
			mode: "next", anchor: "d3",
			target: "d3", tile: 0,
		},
		{
			name:    "NextFromAFullLastDesktopGoesUntiledOntoIt",
			windows: d3Windows,
			tiles:   d3Full,
			mode:    "next", anchor: "d3",
			target: "d3", tile: -1, overflowed: true,
		},
		{
			name: "AnAnchorNamingNoDesktopIsNotPlanned",
			mode: "same",
			tile: -1, warning: "is no desktop KWin reports",
		},
		{
			name:   "HomeWinsOverTheMode",
			places: []Entry{homed(1, "d2", 0)},
			mode:   "next", anchor: "d1",
			target: "d2", tile: 0,
		},
		{
			name:   "AHomeIsFoundByItsNameOnceItsIDIsGone",
			places: []Entry{formerHome("B1", 3)},
			mode:   "next", anchor: "d1",
			target: "d2", tile: 0,
		},
		{
			name:   "AHomeIsFoundByItsPositionOnceItsIDAndNameAreGone",
			places: []Entry{formerHome("Renamed", 3)},
			mode:   "same", anchor: "d1",
			target: "d3", tile: 0,
		},
		{
			name:   "AHomeThatIsNoDesktopStartsAtTheAnchor",
			places: []Entry{formerHome("B9", 9)},
			mode:   "same", anchor: "d2",
			target: "d2", tile: 0,
		},
		{
			name:   "GoneHomeFallsToTheAnchor",
			places: []Entry{homed(1, "d9", 0)},
			mode:   "same", anchor: "d2",
			target: "d2", tile: 0,
		},
		{
			name:    "FullHomeOverflows",
			windows: d1Windows,
			tiles:   d1Full,
			places:  []Entry{homed(1, "d1", 0)},
			mode:    "same", anchor: "d3",
			target: "d2", tile: 0, start: "d1", overflowed: true,
		},
		{
			name:    "AFullLastHomeGoesUntiledThere",
			windows: d3Windows,
			tiles:   d3Full,
			places:  []Entry{homed(1, "d3", 0)},
			mode:    "same", anchor: "d1",
			target: "d3", tile: -1, overflowed: true,
		},
		{
			name:  "PrimeUnderNextStartsAtTheAnchor",
			mode:  "next",
			prime: true, anchor: "d2",
			target: "d2", tile: 0,
		},
		{
			name: "AMissingTilingOutputIsNotPlanned",
			mode: "same", anchor: "d1", output: "HDMI",
			tile: -1, warning: `KWin reports no output "HDMI"`,
		},
		{
			name: "NoDesktopIsNotPlanned",
			mode: "same", noDesktops: true,
			tile: -1, warning: "KWin reports no desktop",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			places := Places{}
			for _, entry := range tt.places {
				places[entry.Worktree] = entry
			}
			tiles := map[string][]Tile{"d1": tilesHolding("", "", ""), "d2": tilesHolding("", "", ""), "d3": tilesHolding("", "", "")}
			maps.Copy(tiles, tt.tiles)
			desktops := []Desktop{{ID: "d1", Name: "B0", Order: 0}, {ID: "d2", Name: "B1", Order: 1}, {ID: "d3", Name: "B2", Order: 2}}
			if tt.noDesktops {
				desktops = nil
			}
			tilingOutput := "DP"
			if tt.output != "" {
				tilingOutput = tt.output
			}
			got := Plan(PlanInput{
				Snapshot: Snapshot{
					CurrentDesktop: "d1",
					Desktops:       desktops,
					Outputs:        []Output{{Name: "DP", Geometry: Rect{Width: 1536, Height: 960}}},
					Windows:        tt.windows,
					Tiles:          tiles,
				},
				Places:       places,
				Mode:         tt.mode,
				TilingOutput: tilingOutput,
				Worktree:     "t1",
				Window:       tt.windowID,
				Prime:        tt.prime,
				Anchor:       tt.anchor,
			})

			if tt.warning != "" {
				if got.Target != "" || got.Tile != tt.tile || !strings.Contains(got.Warning, tt.warning) {
					t.Errorf("Plan() = %+v; want no target, tile %d and a warning holding %q", got, tt.tile, tt.warning)
				}
				return
			}
			// The comparison leaves out the reason, which is free text.
			got.Reason = ""
			want := Placement{Target: tt.target, Tile: tt.tile, Start: cmp.Or(tt.start, tt.target), Overflowed: tt.overflowed}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Plan() = %+v; want %+v", got, want)
			}
		})
	}
}
