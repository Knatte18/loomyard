// planner.go plans a placement from a snapshot and the remembered places: the target desktop and the tile there.

package kwinplace

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
)

// frameTolerance is how far, in logical pixels, a frame's corner may be from a tile's inset corner to start at it.
const frameTolerance = 1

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
// countsHome reports whether the next mode counted a worktree's home from its parent's desktop.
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

// CurrentOrder returns the ids of the windows sitting on one desktop in the order they stand in its tiles.
// A window counts in the tile that holds it, and an untiled one in the tile whose inset corner its frame starts at.
// Windows in no tile come last, and windows sharing a place keep their stacking order.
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
	// Mode is the window placement mode, one that places.
	Mode         string
	TilingOutput string
	// Worktree names the placed window's worktree.
	Worktree string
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
	// Target is the desktop to place on, "" when the window is left where it is.
	Target string
	// Tile indexes the tile of Target the window goes into, in reading order, -1 when it goes there untiled.
	Tile int
	// Overflowed reports that the window does not land in a tile of its home, so it takes Target as no home.
	Overflowed bool
	// Homeless reports that Target was counted from a fallback anchor, so the window takes no home.
	Homeless bool
	// Warning says why the window is left where it is, "" when it is placed.
	Warning string
	// Reason says, for the placement's log, which desktop the plan started at and which full ones it passed.
	Reason string
}

// Plan returns where the placed window goes: the first free tile of the tiling that stands on a desktop.
// The window starts at its home while that desktop exists.
// Otherwise the window starts at a desktop counted from the anchor by the mode, never past the last desktop.
// When the mode has already counted to the anchor, the window starts at the anchor itself.
// It passes on to later desktops while one has no free tile, so a full desktop is never where it is tiled.
// When no desktop from the start on has a free tile, the window goes untiled onto the last desktop.
// No desktop is created and no tiling is changed.
func Plan(in PlanInput) Placement {
	if !slices.ContainsFunc(in.Snapshot.Outputs, func(o Output) bool { return o.Name == in.TilingOutput }) {
		return Placement{Tile: -1, Warning: fmt.Sprintf("KWin reports no output %q", in.TilingOutput)}
	}
	desktops := in.Snapshot.orderedDesktops()
	if len(desktops) == 0 {
		return Placement{Tile: -1, Warning: "KWin reports no desktop"}
	}
	indexOf := func(id string) int {
		return slices.IndexFunc(desktops, func(d Desktop) bool { return d.ID == id })
	}
	entry := in.Places[in.Worktree]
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
			// A window counted past the last desktop starts there, so it takes a tile that desktop has free.
			start = min(start+1, len(desktops)-1)
			reason = fmt.Sprintf("starts after the anchor %s, up to the last desktop, the mode being %s", in.Snapshot.desktopLabel(anchor), in.Mode)
		}
	}

	for i := start; i < len(desktops); i++ {
		target := desktops[i].ID
		free := in.Snapshot.freeTiles(target, nil)
		if len(free) == 0 {
			reason += fmt.Sprintf("; passed %s, whose %d tiles are full", in.Snapshot.desktopLabel(target), len(in.Snapshot.Tiles[target]))
			continue
		}
		return Placement{
			Target:     target,
			Tile:       free[0],
			Overflowed: fromHome && i != start,
			Homeless:   !fromHome && in.AnchorFallback,
			Reason: fmt.Sprintf("%s; tile %d of the %d of %s is free",
				reason, free[0]+1, len(in.Snapshot.Tiles[target]), in.Snapshot.desktopLabel(target)),
		}
	}
	last := desktops[len(desktops)-1].ID
	return Placement{
		Target:     last,
		Tile:       -1,
		Overflowed: true,
		Reason:     fmt.Sprintf("%s; no desktop from there on has a free tile, so it goes untiled onto %s", reason, in.Snapshot.desktopLabel(last)),
	}
}
