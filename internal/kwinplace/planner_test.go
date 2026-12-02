// planner_test.go pins the grid sizes, the parent anchor, the current order and the planned placement.

package kwinplace

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCapacityAndGrid(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	screens := []struct {
		width, height float64
		minW, minH    int
		want          Grid
	}{
		{2560, 1440, 500, 600, Grid{Rows: 2, Cols: 5}},
		{1536, 960, 500, 600, Grid{Rows: 1, Cols: 3}},
		{1920, 1080, 500, 600, Grid{Rows: 1, Cols: 3}},
		{3840, 2160, 500, 600, Grid{Rows: 3, Cols: 7}},
		{2560, 1440, 100, 100, Grid{Rows: 14, Cols: 25}},
		{400, 300, 500, 600, Grid{Rows: 1, Cols: 1}},
	}
	for _, s := range screens {
		if got := Capacity(Rect{Width: s.width, Height: s.height}, s.minW, s.minH); got != s.want {
			t.Errorf("Capacity(%vx%v at %dx%d) = %+v; want %+v", s.width, s.height, s.minW, s.minH, got, s.want)
		}
	}
	grids := []struct {
		windows int
		room    Grid
		want    Grid
	}{
		{1, Grid{Rows: 2, Cols: 5}, Grid{Rows: 1, Cols: 1}},
		{2, Grid{Rows: 2, Cols: 5}, Grid{Rows: 1, Cols: 2}},
		{3, Grid{Rows: 2, Cols: 5}, Grid{Rows: 1, Cols: 3}},
		{6, Grid{Rows: 2, Cols: 5}, Grid{Rows: 2, Cols: 3}},
		{7, Grid{Rows: 2, Cols: 5}, Grid{Rows: 2, Cols: 4}},
		{7, Grid{Rows: 3, Cols: 3}, Grid{Rows: 3, Cols: 3}},
		{11, Grid{Rows: 3, Cols: 7}, Grid{Rows: 2, Cols: 6}},
		{15, Grid{Rows: 3, Cols: 7}, Grid{Rows: 3, Cols: 5}},
	}
	for _, g := range grids {
		if got := GridFor(g.windows, g.room); got != g.want {
			t.Errorf("GridFor(%d, %+v) = %+v; want %+v", g.windows, g.room, got, g.want)
		}
	}
}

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

// noHubWindow is the first window number TestPlan gives no entry of the hub, so such a window belongs to no hub.
const noHubWindow = 100

func TestPlan(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// fill returns windows numbered from first on one desktop.
	fill := func(desktop string, first, count int) []Window {
		var windows []Window
		for n := first; n < first+count; n++ {
			windows = append(windows, planWindow(n, desktop))
		}
		return windows
	}
	otherOutput := planWindow(2, "d1")
	otherOutput.Output = "HDMI"
	minimized := planWindow(3, "d1")
	minimized.Minimized = true
	// formerHome is the placed window's home on a desktop whose id KWin has since given up.
	formerHome := func(name string, number int) Entry {
		entry := homed(1, "gone", 0)
		entry.HomeName, entry.HomeNumber = name, number
		return entry
	}
	rememberedName := homed(50, "gone-too", 0)
	rememberedName.HomeName, rememberedName.HomeNumber = "B3", 4

	// The screen takes one row of three, and the placed window is number 1, still on d3.
	// Every other window numbered below noHubWindow has an entry of the hub unless the row gives it one.
	tests := []struct {
		name     string
		windows  []Window
		places   []Entry
		mode     string
		prime    bool
		fallback bool
		anchor   string
		gone     bool

		target     string
		zones      []string
		overflowed bool
		homeless   bool
		create     []NewDesktop
		warning    string
	}{
		{
			name:    "UncountedWindowsTakeNoRoom",
			windows: []Window{otherOutput, minimized, planWindow(4, "d1", "d2"), planWindow(5, "d1")},
			mode:    "same", anchor: "d1",
			target: "d1", zones: []string{"w5", "w1"},
		},
		{
			name:    "WindowsOfNoHubTakeNoRoom",
			windows: append(fill("d1", noHubWindow, 3), planWindow(5, "d1")),
			mode:    "same", anchor: "d1",
			target: "d1", zones: []string{"w5", "w1"},
		},
		{
			name:    "OneBelowCapacityIsNotFull",
			windows: fill("d1", 2, 2),
			mode:    "same", anchor: "d1",
			target: "d1", zones: []string{"w2", "w3", "w1"},
		},
		{
			name:    "KeyedWindowsEndInKeyOrder",
			windows: []Window{planWindow(2, "d1"), planWindow(3, "d1")},
			places:  []Entry{homed(1, "d1", 1), homed(2, "d1", 2), homed(3, "d1", 0)},
			mode:    "next", anchor: "d2",
			target: "d1", zones: []string{"w3", "w1", "w2"},
		},
		{
			name:    "UnhomedWindowsFollowInCurrentOrder",
			windows: []Window{planWindow(3, "d1"), planWindow(2, "d1")},
			places:  []Entry{homed(2, "d2", 0), homed(3, "d1", 5)},
			mode:    "same", anchor: "d1",
			target: "d1", zones: []string{"w3", "w2", "w1"},
		},
		{
			name:    "EqualKeysKeepTheCurrentOrder",
			windows: []Window{planWindow(3, "d1"), planWindow(2, "d1")},
			places:  []Entry{homed(2, "d1", 0), homed(3, "d1", 0)},
			mode:    "same", anchor: "d1",
			target: "d1", zones: []string{"w2", "w3", "w1"},
		},
		{
			name:    "NextPassesAFullDesktop",
			windows: fill("d2", 2, 3),
			mode:    "next", anchor: "d1",
			target: "d3", zones: []string{"w1"},
		},
		{
			name:    "EveryDesktopFromTheStartFullCreatesOneAfterTheLast",
			windows: append(fill("d2", 2, 3), fill("d3", 5, 3)...),
			mode:    "same", anchor: "d2",
			create: []NewDesktop{{Position: 3}},
		},
		{
			name: "NextFromTheLastDesktopCreatesTheNextOne",
			mode: "next", anchor: "d3",
			create: []NewDesktop{{Position: 3}},
		},
		{
			name:   "AnAnchorNamingNoDesktopStartsAtTheCurrentOne",
			mode:   "same",
			target: "d1", zones: []string{"w1"},
		},
		{
			name:   "HomeWinsOverTheMode",
			places: []Entry{homed(1, "d2", 0)},
			mode:   "next", anchor: "d1",
			target: "d2", zones: []string{"w1"},
		},
		{
			name:   "AHomeIsFoundByItsNameOnceItsIDIsGone",
			places: []Entry{formerHome("B1", 3)},
			mode:   "next", anchor: "d1",
			target: "d2", zones: []string{"w1"},
		},
		{
			name:   "AHomeIsFoundByItsPositionOnceItsIDAndNameAreGone",
			places: []Entry{formerHome("Renamed", 3)},
			mode:   "same", anchor: "d1",
			target: "d3", zones: []string{"w1"},
		},
		{
			name:   "AHomePastTheLastDesktopIsCreatedUnderTheRememberedNames",
			places: []Entry{formerHome("B4", 5), rememberedName},
			mode:   "same", anchor: "d1",
			create: []NewDesktop{{Position: 3, Name: "B3"}, {Position: 4, Name: "B4"}},
		},
		{
			name:   "GoneHomeFallsToTheAnchor",
			places: []Entry{homed(1, "d9", 0)},
			mode:   "same", anchor: "d2", fallback: true,
			target: "d2", zones: []string{"w1"}, homeless: true,
		},
		{
			name:    "FullHomeOverflows",
			windows: fill("d1", 2, 3),
			places:  []Entry{homed(1, "d1", 0)},
			mode:    "same", anchor: "d3",
			target: "d2", zones: []string{"w1"}, overflowed: true,
		},
		{
			name:    "AHomeFullOfWindowsOfNoHubDoesNotOverflow",
			windows: fill("d1", noHubWindow, 3),
			places:  []Entry{homed(1, "d1", 0)},
			mode:    "same", anchor: "d3",
			target: "d1", zones: []string{"w1"},
		},
		{
			name:  "PrimeUnderNextStartsAtTheAnchor",
			mode:  "next",
			prime: true, anchor: "d2",
			target: "d2", zones: []string{"w1"},
		},
		{
			name:    "OtherDesktopsAreNotInTheOrder",
			windows: []Window{planWindow(2, "d1"), planWindow(3, "d2")},
			mode:    "same", anchor: "d2",
			target: "d2", zones: []string{"w3", "w1"},
		},
		{
			name: "AWindowKWinDoesNotReportIsNotPlanned",
			mode: "same", anchor: "d1", gone: true,
			warning: "not in KWin's report",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			places := Places{}
			for _, window := range tt.windows {
				if window.PID != 1 && window.PID < noHubWindow {
					entry := homed(window.PID, "", 0)
					places[entry.Worktree] = entry
				}
			}
			for _, entry := range tt.places {
				places[entry.Worktree] = entry
			}
			windows := slices.Clone(tt.windows)
			if !tt.gone {
				windows = append(windows, planWindow(1, "d3"))
			}
			got := Plan(PlanInput{
				Snapshot: Snapshot{
					CurrentDesktop: "d1",
					Desktops:       []Desktop{{ID: "d1", Name: "B0", Order: 0}, {ID: "d2", Name: "B1", Order: 1}, {ID: "d3", Name: "B2", Order: 2}},
					Outputs:        []Output{{Name: "DP", Geometry: Rect{Width: 1536, Height: 960}}},
					Windows:        windows,
				},
				Places:         places,
				Mode:           tt.mode,
				MinTileWidth:   500,
				MinTileHeight:  600,
				TilingOutput:   "DP",
				Worktree:       "t1",
				PID:            1,
				Title:          "T1!",
				Prime:          tt.prime,
				Anchor:         tt.anchor,
				AnchorFallback: tt.fallback,
			})

			if tt.warning != "" {
				if got.Target != "" || !strings.Contains(got.Warning, tt.warning) {
					t.Errorf("Plan() = %+v; want no target and a warning holding %q", got, tt.warning)
				}
				return
			}
			// Only a person reads the reason, in the placement's log.
			got.Reason = ""
			want := Placement{Placed: "w1", Create: tt.create}
			if tt.create == nil {
				want = Placement{
					Target:     tt.target,
					Placed:     "w1",
					Grid:       Grid{Rows: 1, Cols: len(tt.zones)},
					Zones:      tt.zones,
					Overflowed: tt.overflowed,
					Homeless:   tt.homeless,
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Plan() = %+v; want %+v", got, want)
			}
		})
	}
}
