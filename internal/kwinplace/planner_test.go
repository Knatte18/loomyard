// planner_test.go pins the parent anchor, the current order and the planned placement.

package kwinplace

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAnchor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	parent := Entry{Worktree: "parent", PID: 5, Title: "P", SettledBy: 5, LastDesktop: "d2"}
	live := Window{PID: 5, ResourceClass: konsoleResourceClass, Caption: "P — Konsole", Desktops: []string{"d4"}}
	unsettledParent := parent
	unsettledParent.SettledBy = 0
	tests := []struct {
		name    string
		windows []Window
		places  Places
		want    string
		known   bool
	}{
		{"LiveWindow", []Window{live}, Places{"parent": parent}, "d4", true},
		{"NoLiveWindow", nil, Places{"parent": parent}, "d2", true},
		{"Unsettled", []Window{live}, Places{"parent": unsettledParent}, "", false},
		{"NoEntry", []Window{live}, Places{}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, known := Anchor(Snapshot{Windows: tt.windows}, tt.places, "parent")
			if got != tt.want || known != tt.known {
				t.Errorf("Anchor() = %q, %v; want %q, %v", got, known, tt.want, tt.known)
			}
		})
	}
}

func TestStandInAnchor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	unsettled := Entry{Worktree: "parent", PID: 5, Title: "P", Home: "d3"}
	live := Window{PID: 5, ResourceClass: konsoleResourceClass, Caption: "P — Konsole", Desktops: []string{"d2"}}
	onEvery := live
	onEvery.Desktops = []string{"d1", "d2", "d3"}
	homeless := unsettled
	homeless.Home = ""
	orch := Window{PID: 77, ResourceClass: konsoleResourceClass, Caption: "ORCH [ly:P0] root — Konsole", Desktops: []string{"d3"}}
	orchAgain := orch
	orchAgain.PID = 78
	orchOnEvery := orch
	orchOnEvery.Desktops = []string{"d1", "d2", "d3"}
	notKonsole := orch
	notKonsole.ResourceClass = "com.microsoft.VSCode"
	hubHomes := Places{"t2": homed(2, "d3", 0), "t3": homed(3, "d2", 0)}
	parentAndHubHomes := Places{"parent": homeless, "t2": homed(2, "d3", 0)}
	tests := []struct {
		name    string
		windows []Window
		places  Places
		want    string
		counted bool
	}{
		{"TheParentsWindowWhereKWinShowsIt", []Window{live}, Places{"parent": unsettled}, "d2", false},
		{"TheParentsHomeWhileItsWindowIsNotShown", nil, Places{"parent": unsettled}, "d3", false},
		{"TheParentsHomeWhileItsWindowIsOnEveryDesktop", []Window{onEvery}, Places{"parent": unsettled}, "d3", false},
		{"TheCurrentDesktopWithNeither", nil, Places{"parent": homeless}, "d1", false},
		{"TheParentsTitledWindowWithNoEntry", []Window{live, orch}, Places{}, "d3", false},
		{"TheCurrentDesktopWithNoEntryAndNoTitledWindow", []Window{live}, Places{}, "d1", false},
		{"TheCurrentDesktopWithNoEntryAndTwoTitledWindows", []Window{orch, orchAgain}, Places{}, "d1", false},
		{"TheCurrentDesktopWithNoEntryAndTheTitledWindowOnEveryDesktop", []Window{orchOnEvery}, Places{}, "d1", false},
		{"TheCurrentDesktopWithNoEntryAndOnlyANonKonsoleWindowTitled", []Window{notKonsole}, Places{}, "d1", false},
		{"TheHubsFirstHomeWithNoEntryAndNoTitledWindow", []Window{live, planWindow(2, "d3"), planWindow(3, "d2")}, hubHomes, "d2", true},
		{"TheHubsFirstHomeWhenTheParentHasNeitherWindowNorHome", []Window{planWindow(2, "d3")}, parentAndHubHomes, "d3", true},
		{"AHomeWhoseWindowIsClosedIsNotCounted", []Window{planWindow(3, "d3")}, Places{"t2": homed(2, "d2", 0), "t3": homed(3, "d3", 0)}, "d3", true},
		{"AHomeWhoseWindowLeftItIsNotCounted", []Window{planWindow(2, "d3")}, Places{"t2": homed(2, "d2", 0)}, "d1", false},
		{"ThePrimesHomeIsNotCounted", []Window{planWindow(5, "d2")}, Places{"prime": homed(5, "d2", 0)}, "d1", false},
		{"AHomeOfASameModeWorktreeIsNotCounted", []Window{planWindow(5, "d2")}, Places{"same": homed(5, "d2", 0)}, "d1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			snap := Snapshot{
				CurrentDesktop: "d1",
				Desktops:       []Desktop{{ID: "d1", Order: 0}, {ID: "d2", Order: 1}, {ID: "d3", Order: 2}},
				Windows:        tt.windows,
			}
			countsHome := func(worktree string) bool { return worktree != "prime" && worktree != "same" }
			got := StandInAnchor(snap, tt.places, "parent", "ORCH [ly:P0] root", countsHome)
			if got.Desktop != tt.want || got.Counted != tt.counted {
				t.Errorf("StandInAnchor() = %q, counted %v; want %q, counted %v", got.Desktop, got.Counted, tt.want, tt.counted)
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

// planWindow is a window of a planned desktop, its process id being n and its title "T<n>".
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
	// formerHome is the placed window's home on a desktop whose id KWin has since given up.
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
		fallback   bool
		anchor     string
		output     string
		noDesktops bool

		target     string
		tile       int
		overflowed bool
		homeless   bool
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
			name:    "AFullDesktopIsPassed",
			windows: d2Windows,
			tiles:   d2Full,
			mode:    "next", anchor: "d1",
			target: "d3", tile: 0,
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
			target: "d2", tile: 0,
		},
		{
			name:    "EveryDesktopFromTheStartFullGoesUntiledOntoTheLast",
			windows: laterWindows,
			tiles:   laterFull,
			mode:    "same", anchor: "d2",
			target: "d3", tile: -1, overflowed: true,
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
			name:   "AnAnchorNamingNoDesktopStartsAtTheCurrentOne",
			mode:   "same",
			target: "d1", tile: 0,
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
			mode:   "same", anchor: "d2", fallback: true,
			target: "d2", tile: 0, homeless: true,
		},
		{
			name:    "FullHomeOverflows",
			windows: d1Windows,
			tiles:   d1Full,
			places:  []Entry{homed(1, "d1", 0)},
			mode:    "same", anchor: "d3",
			target: "d2", tile: 0, overflowed: true,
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
				Places:         places,
				Mode:           tt.mode,
				TilingOutput:   tilingOutput,
				Worktree:       "t1",
				Prime:          tt.prime,
				Anchor:         tt.anchor,
				AnchorFallback: tt.fallback,
			})

			if tt.warning != "" {
				if got.Target != "" || got.Tile != tt.tile || !strings.Contains(got.Warning, tt.warning) {
					t.Errorf("Plan() = %+v; want no target, tile %d and a warning holding %q", got, tt.tile, tt.warning)
				}
				return
			}
			// Only a person reads the reason, in the placement's log.
			got.Reason = ""
			want := Placement{Target: tt.target, Tile: tt.tile, Overflowed: tt.overflowed, Homeless: tt.homeless}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Plan() = %+v; want %+v", got, want)
			}
		})
	}
}
