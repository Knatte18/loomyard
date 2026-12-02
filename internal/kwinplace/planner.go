// planner.go plans a placement from a snapshot and the remembered places: target desktop, grid and window order.

package kwinplace

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
)

// frameTolerance is how far, in logical pixels, a frame's corner may be from a zone's inset corner to start at it.
const frameTolerance = 1

// Grid is a tiling grid's size.
type Grid struct {
	Rows int
	Cols int
}

// Capacity returns the largest grid the screen takes with no zone smaller than the smallest tile.
// The grid is at least one by one.
// Both tile sizes are positive.
func Capacity(screen Rect, minTileWidth, minTileHeight int) Grid {
	fit := func(length float64, smallest int) int {
		return max(1, int(length)/smallest)
	}
	return Grid{Rows: fit(screen.Height, minTileHeight), Cols: fit(screen.Width, minTileWidth)}
}

// GridFor returns the grid for a desktop holding windows of them, within room:
// the fewest rows that hold them in no more than the room's columns, the windows spread evenly over them.
// One window takes the whole screen, and two take half of it each.
func GridFor(windows int, room Grid) Grid {
	rows := max(1, (windows+room.Cols-1)/room.Cols)
	return Grid{Rows: rows, Cols: (windows + rows - 1) / rows}
}

// Anchor returns the desktop the parent worktree's window anchors on, and whether its place is known yet.
// The place is known once the parent's entry is settled:
// the desktop its window is on now, or else the one it was last seen on, which may be "".
func Anchor(snap Snapshot, places Places, parent string) (string, bool) {
	entry, found := places[parent]
	if !found || !entry.Settled() {
		return "", false
	}
	for _, window := range snap.Windows {
		if window.Matches(entry.PID, entry.Title) && len(window.Desktops) == 1 {
			return window.Desktops[0], true
		}
	}
	return entry.LastDesktop, true
}

// StandIn is the desktop a window counts from while its parent's place is not known.
type StandIn struct {
	Desktop string
	// Counted reports that Desktop is where the hub's windows already start, so the mode takes no step from it.
	Counted bool
	// From says which rule chose Desktop, for the placement's log.
	From string
}

// StandInAnchor returns the desktop a window counts from while its parent's place is not known.
// It is the one desktop the parent's window sits on when KWin shows it, else the parent's home.
// Failing both it is the first desktop that is home to a counted window of the hub.
// The mode has counted to that desktop already.
// Failing that too it is the current desktop.
// parentTitle is the title the parent's window opened with.
// While places hold no entry of the parent, its window is the one Konsole window whose caption holds that title.
// A caption the window's shell has since retitled holds it no longer.
// A window is counted when countsHome names its worktree and the window is open on its home desktop alone.
// countsHome reports whether a worktree's home lies one step past its parent's desktop.
// That holds only for a window the next mode placed.
func StandInAnchor(snap Snapshot, places Places, parent, parentTitle string, countsHome func(worktree string) bool) StandIn {
	entry, found := places[parent]
	if !found {
		if window, titled := onlyWindowTitled(snap, parentTitle); titled && desktopOf(window) != "" {
			return StandIn{Desktop: desktopOf(window), From: "the parent's window, found by its title"}
		}
	} else {
		if window, open := windowIn(snap, entry.PID, entry.Title); open && desktopOf(window) != "" {
			return StandIn{Desktop: desktopOf(window), From: "the parent's window"}
		}
		if home := snap.homeOf(entry); home != "" {
			return StandIn{Desktop: home, From: "the parent's home"}
		}
	}
	// The current desktop is wherever the operator looks, so the hub's windows place a window better.
	if home := firstHubHome(snap, places, countsHome); home != "" {
		return StandIn{Desktop: home, Counted: true, From: "the first desktop that is home to a window of the hub"}
	}
	return StandIn{Desktop: snap.CurrentDesktop, From: "the current desktop"}
}

// firstHubHome returns the first desktop, in position order, that is home to a counted window, "" when none is.
// A window is counted when countsHome names its worktree and the window is open on that desktop alone.
func firstHubHome(snap Snapshot, places Places, countsHome func(worktree string) bool) string {
	for _, desktop := range snap.orderedDesktops() {
		for worktree, entry := range places {
			if snap.homeOf(entry) != desktop.ID {
				continue
			}
			// countsHome may read the worktree's settings from disk, so it is asked last.
			if window, open := windowIn(snap, entry.PID, entry.Title); open && desktopOf(window) == desktop.ID && countsHome(worktree) {
				return desktop.ID
			}
		}
	}
	return ""
}

// onlyWindowTitled returns the one Konsole window whose caption holds title, and whether exactly one does.
// An empty title names no window.
func onlyWindowTitled(snap Snapshot, title string) (Window, bool) {
	if title == "" {
		return Window{}, false
	}
	titled := slices.DeleteFunc(slices.Clone(snap.Windows), func(w Window) bool {
		return w.ResourceClass != konsoleResourceClass || !strings.Contains(w.Caption, title)
	})
	if len(titled) != 1 {
		return Window{}, false
	}
	return titled[0], true
}

// CurrentOrder returns the ids of the windows sitting on one desktop in the order they stand in its zones.
// A window counts in the zone that holds it, and an untiled one in the zone whose inset corner its frame starts at.
// Windows in no zone come last, and windows sharing a place keep their stacking order.
func CurrentOrder(tiles []Tile, windows []Window) []string {
	zoneOf := func(window Window) int {
		if zone, ok := zoneHolding(tiles, window.InternalID); ok {
			return zone
		}
		for i, tile := range tiles {
			x, y := tile.AbsoluteGeometry.X+tile.Padding, tile.AbsoluteGeometry.Y+tile.Padding
			if math.Abs(window.Frame.X-x) <= frameTolerance && math.Abs(window.Frame.Y-y) <= frameTolerance {
				return i
			}
		}
		return len(tiles)
	}
	ordered := slices.SortedStableFunc(slices.Values(windows), func(a, b Window) int {
		return cmp.Or(cmp.Compare(zoneOf(a), zoneOf(b)), cmp.Compare(a.Stacking, b.Stacking))
	})
	ids := make([]string, 0, len(ordered))
	for _, window := range ordered {
		ids = append(ids, window.InternalID)
	}
	return ids
}

// PlanInput is what a placement is planned from.
type PlanInput struct {
	Snapshot Snapshot
	Places   Places
	// OtherHubs are the places the machine's other hubs remember.
	// The windows they name take up room on a desktop as the hub's own do.
	OtherHubs []Places
	// Mode is the window placement mode, one that places.
	Mode          string
	MinTileWidth  int
	MinTileHeight int
	TilingOutput  string
	// Worktree, PID and Title name the placed window.
	Worktree string
	PID      int
	Title    string
	// Prime reports that the placed window is the prime worktree's own, which has no parent to start after.
	Prime bool
	// Anchor is the desktop the mode counts from.
	Anchor string
	// AnchorCounted reports that the mode has already counted to Anchor, so it takes no step from it.
	AnchorCounted bool
	// AnchorFallback reports that Anchor stands in for a parent's unknown place.
	AnchorFallback bool
}

// Placement is what a plan decided.
type Placement struct {
	// Target is the desktop to place on, "" when the window is left where it is or desktops are to be created first.
	Target string
	// Placed is the internal id of the placed window.
	Placed string
	Grid   Grid
	// Zones names the window of each zone of Grid in reading order, "" for an empty one.
	Zones []string
	// Overflowed reports that the window's home was full and Target is another desktop.
	Overflowed bool
	// Homeless reports that Target was counted from a fallback anchor, so the window takes no home.
	Homeless bool
	// Create lists the desktops KWin is to create before the window can go where it belongs, in position order.
	Create []NewDesktop
	// Warning says why the window is left where it is, "" when it is placed or desktops are to be created.
	Warning string
	// Reason says, for the placement's log, which desktop the plan started at and which full ones it passed.
	Reason string
}

// Plan returns where the placed window goes.
// The window starts at its home while that desktop exists.
// A home that stood past the last desktop is to be created first.
// Otherwise the window starts at a desktop counted from the anchor by the mode.
// When the mode has already counted to the anchor, the window starts at the anchor itself.
// It passes on to later desktops while one is full, so a full desktop is never the target.
// A desktop after the last one is to be created when no desktop is left:
// the mode counts past the last one, or each desktop from the start on is full.
// Only the windows of the hub's other worktrees and of the machine's other hubs count toward a desktop's grid;
// no other window is named in the result.
func Plan(in PlanInput) Placement {
	var placed Window
	for _, window := range in.Snapshot.Windows {
		if window.Matches(in.PID, in.Title) {
			placed = window
		}
	}
	if placed.InternalID == "" {
		return Placement{Warning: fmt.Sprintf("window %q is not in KWin's report", in.Title)}
	}
	screen := slices.IndexFunc(in.Snapshot.Outputs, func(o Output) bool { return o.Name == in.TilingOutput })
	if screen < 0 {
		return Placement{Warning: fmt.Sprintf("KWin reports no output %q", in.TilingOutput)}
	}
	capacity := Capacity(in.Snapshot.Outputs[screen].Geometry, in.MinTileWidth, in.MinTileHeight)

	desktops := in.Snapshot.orderedDesktops()
	indexOf := func(id string) int {
		return slices.IndexFunc(desktops, func(d Desktop) bool { return d.ID == id })
	}
	entry := in.Places[in.Worktree]
	if in.Snapshot.wantsNewHome(entry) {
		return Placement{
			Placed: placed.InternalID,
			Create: missingDesktops(len(desktops), entry.HomeNumber-1, in.Places),
			Reason: fmt.Sprintf("its home, desktop %d, stood past the last desktop", entry.HomeNumber),
		}
	}
	start := indexOf(in.Snapshot.homeOf(entry))
	fromHome := start >= 0
	var reason string
	if fromHome {
		reason = "starts at its home " + in.Snapshot.desktopLabel(desktops[start].ID)
	} else {
		anchor := in.Anchor
		if indexOf(anchor) < 0 {
			anchor = in.Snapshot.CurrentDesktop
		}
		start = max(0, indexOf(anchor))
		reason = "starts at the anchor " + in.Snapshot.desktopLabel(anchor)
		if !in.Prime && !in.AnchorCounted && in.Mode == beamsetting.WindowPlacementNext {
			start++
			reason = fmt.Sprintf("starts after the anchor %s, the mode being %s", in.Snapshot.desktopLabel(anchor), in.Mode)
		}
	}

	size := capacity.Rows * capacity.Cols
	for i := start; i < len(desktops); i++ {
		target := desktops[i].ID
		windows := hubWindowsOn(in, placed, target)
		if len(windows) >= size {
			reason += fmt.Sprintf("; passed %s, full at %d windows of the hubs", in.Snapshot.desktopLabel(target), len(windows))
			continue
		}
		grid := GridFor(len(windows)+1, capacity)
		zones := targetOrder(in, target, entry, placed, windows)
		for len(zones) < grid.Rows*grid.Cols {
			zones = append(zones, "")
		}
		return Placement{
			Target:     target,
			Placed:     placed.InternalID,
			Grid:       grid,
			Zones:      zones,
			Overflowed: fromHome && i != start,
			Homeless:   !fromHome && in.AnchorFallback,
			Reason:     fmt.Sprintf("%s; %s has room for %d of %d windows", reason, in.Snapshot.desktopLabel(target), len(windows)+1, size),
		}
	}
	return Placement{
		Placed: placed.InternalID,
		Create: missingDesktops(len(desktops), len(desktops), in.Places),
		Reason: reason + "; no desktop from there on has room",
	}
}

// hubWindowsOn returns the windows on desktop that belong to the hub's other worktrees or to the machine's other hubs.
// The placed window is left out.
// Only a window that takes up room counts: one on the tiling output, on that desktop alone, and not minimized.
func hubWindowsOn(in PlanInput, placed Window, desktop string) []Window {
	var windows []Window
	for _, window := range in.Snapshot.Windows {
		if window.InternalID == placed.InternalID || window.Minimized || window.Output != in.TilingOutput ||
			len(window.Desktops) != 1 || window.Desktops[0] != desktop {
			continue
		}
		if slices.ContainsFunc(slices.Collect(maps.Keys(in.Places)), func(worktree string) bool {
			other := in.Places[worktree]
			return worktree != in.Worktree && window.Matches(other.PID, other.Title)
		}) || rememberedIn(window, in.OtherHubs) {
			windows = append(windows, window)
		}
	}
	return windows
}

// rememberedIn reports whether an entry of any of hubs names the window.
func rememberedIn(window Window, hubs []Places) bool {
	return slices.ContainsFunc(hubs, func(places Places) bool {
		for _, entry := range places {
			if window.Matches(entry.PID, entry.Title) {
				return true
			}
		}
		return false
	})
}

// missingDesktops returns the desktops to create so that one stands at position, there being count of them now:
// one at every position from count up to it, each under the name an entry of places remembers for its position.
func missingDesktops(count, position int, places Places) []NewDesktop {
	worktrees := slices.Sorted(maps.Keys(places))
	var create []NewDesktop
	for at := count; at <= position; at++ {
		desktop := NewDesktop{Position: at}
		for _, worktree := range worktrees {
			if entry := places[worktree]; entry.HomeNumber == at+1 && entry.HomeName != "" {
				desktop.Name = entry.HomeName
				break
			}
		}
		create = append(create, desktop)
	}
	return create
}

// targetOrder returns the ids of the target desktop's windows and the placed one in zone order:
// the windows homed there by order key, then the rest as they stand, the placed one last unless the target is its home.
func targetOrder(in PlanInput, target string, entry Entry, placed Window, windows []Window) []string {
	// keys holds the order key of each window homed on the target.
	keys := map[string]int{}
	for _, window := range windows {
		for worktree, other := range in.Places {
			if worktree != in.Worktree && in.Snapshot.homeOf(other) == target && window.Matches(other.PID, other.Title) {
				keys[window.InternalID] = other.OrderKey
			}
		}
	}
	ids := append(CurrentOrder(in.Snapshot.Tiles[target], windows), placed.InternalID)
	if in.Snapshot.homeOf(entry) == target {
		keys[placed.InternalID] = entry.OrderKey
	}
	sortHomedFirst(ids, keys)
	return ids
}

// sortHomedFirst puts the ids that keys holds first, in key order, and keeps the rest after them as they stand.
func sortHomedFirst(ids []string, keys map[string]int) {
	slices.SortStableFunc(ids, func(a, b string) int {
		keyA, homedA := keys[a]
		keyB, homedB := keys[b]
		switch {
		case homedA && homedB:
			return cmp.Compare(keyA, keyB)
		case homedA:
			return -1
		case homedB:
			return 1
		}
		return 0
	})
}
