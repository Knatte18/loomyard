// planner.go plans a placement from a snapshot and the remembered places: the target desktop and the tile there.

package kwinplace

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/Knatte18/loomyard/internal/beamsetting"
)

// frameTolerance is how far, in logical pixels, a frame's corner may be from a tile's inset corner to start at it.
const frameTolerance = 1

// maxAncestorSteps bounds the walk up the process tree from a terminal client to the window that shows it.
const maxAncestorSteps = 32

// OrchDesktop returns the desktop the parent orch's window sits on, and "" with the reason when it is not found.
// clients are the process ids of the terminal clients attached to the parent orch's session.
// A client's window is the one KWin reports for the nearest process up its ancestor chain, the client itself included,
// so it is found whoever opened the window and whatever its title reads.
// parentOf returns the parent process of a process, and false when it is not known.
// The first client, in the order given, whose window sits on one desktop decides.
// A window on several desktops or on all, or a process with windows on several desktops, decides nothing.
func OrchDesktop(snap Snapshot, clients []int, parentOf func(pid int) (int, bool)) (desktop, why string) {
	if len(clients) == 0 {
		return "", "no terminal client is attached to the parent orch's session"
	}
	why = fmt.Sprintf("KWin shows no window of the processes up the chains of the parent orch's terminal clients %v", clients)
	for _, client := range clients {
		pid, windows := windowsUpFrom(snap, client, parentOf)
		if len(windows) == 0 {
			continue
		}
		desktops := map[string]bool{}
		for _, window := range windows {
			desktops[desktopOf(window)] = true
		}
		if len(desktops) == 1 && !desktops[""] {
			return desktopOf(windows[0]), ""
		}
		why = fmt.Sprintf("the windows of process %d, which shows the parent orch's session, sit on several desktops or on all", pid)
	}
	return "", why
}

// windowsUpFrom returns the nearest process up the ancestor chain of pid that KWin shows windows of, and those windows.
// The chain starts at pid itself, and it returns none when no process within maxAncestorSteps has a window.
func windowsUpFrom(snap Snapshot, pid int, parentOf func(pid int) (int, bool)) (int, []Window) {
	for range maxAncestorSteps {
		windows := slices.DeleteFunc(slices.Clone(snap.Windows), func(w Window) bool { return w.PID != pid })
		if len(windows) > 0 {
			return pid, windows
		}
		parent, known := parentOf(pid)
		if !known || parent <= 1 {
			return 0, nil
		}
		pid = parent
	}
	return 0, nil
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
	// Window is the placed window's internal id, "" before it shows; it takes up no tile it covers.
	Window string
	// Prime reports that the placed window is the prime worktree's own, which has no parent to start after.
	Prime bool
	// Anchor is the desktop the mode counts from, read only for a window with no home among the desktops.
	Anchor string
}

// Placement is what a plan decided.
type Placement struct {
	// Target is the desktop to place on, "" when the window is left where it is.
	Target string
	// Tile indexes the tile of Target the window goes into, in reading order, -1 when it goes there untiled.
	Tile int
	// Overflowed reports that the window does not land in a tile of its home, so it takes Target as no home.
	Overflowed bool
	// Warning says why the window is left where it is, "" when it is placed.
	Warning string
	// Reason says, for the placement's log, which desktop the plan started at and which full ones it passed.
	Reason string
}

// Plan returns where the placed window goes: the first free tile of the tiling that stands on a desktop.
// The window starts at its home while that desktop exists.
// Otherwise the window starts at a desktop counted from the anchor by the mode, never past the last desktop.
// An anchor that is no desktop leaves the window where it is.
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
		start = indexOf(in.Anchor)
		if start < 0 {
			return Placement{Tile: -1, Warning: fmt.Sprintf("the anchor %q is no desktop KWin reports", in.Anchor)}
		}
		reason = "starts at the anchor " + in.Snapshot.desktopLabel(in.Anchor)
		if !in.Prime && in.Mode == beamsetting.WindowPlacementNext {
			// A window counted past the last desktop starts there, so it takes a tile that desktop has free.
			start = min(start+1, len(desktops)-1)
			reason = fmt.Sprintf("starts after the anchor %s, up to the last desktop, the mode being %s", in.Snapshot.desktopLabel(in.Anchor), in.Mode)
		}
	}

	moving := map[string]bool{in.Window: true}
	for i := start; i < len(desktops); i++ {
		target := desktops[i].ID
		free := in.Snapshot.freeTiles(target, in.TilingOutput, nil, moving)
		if len(free) == 0 {
			reason += fmt.Sprintf("; passed %s, whose %d tiles are full", in.Snapshot.desktopLabel(target), len(in.Snapshot.Tiles[target]))
			continue
		}
		return Placement{
			Target:     target,
			Tile:       free[0],
			Overflowed: fromHome && i != start,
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
