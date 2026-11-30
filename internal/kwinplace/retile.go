// retile.go puts a hub's open windows back on their home desktops and in their zones, run by hand.

package kwinplace

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Why a retile does not place an open window.
const (
	reasonPlacing   = "its placement is still running"
	reasonOff       = "window placement is off for its worktree"
	reasonMinimized = "it is minimized"
	reasonNoHome    = "it has no home desktop"
	reasonHomeGone  = "its home desktop no longer exists"
	reasonFull      = "its home desktop has no zone left for it"
	reasonNotLanded = "KWin did not put it on its home desktop"
)

// RetileRequest is a hub whose open windows go back to their remembered places.
type RetileRequest struct {
	// BoltDir is the hub's Bolt checkout, under which the remembered places are kept.
	BoltDir string
	// OtherBoltDirs are the Bolt checkouts of the machine's other hubs.
	// The windows their remembered places name take up room on a desktop as the hub's own do.
	// They also keep a zone in the grid built there.
	OtherBoltDirs []string
	// MinTileWidth and MinTileHeight are the smallest zone a grid may have, both positive.
	MinTileWidth  int
	MinTileHeight int
	// Mode returns the window placement mode in force for the window of a worktree: off, same or next.
	Mode func(worktree string) (string, error)
}

// RetiledWindow is a window of the hub and the desktop a retile put it on or found it in its zone on.
type RetiledWindow struct {
	Worktree string `json:"worktree"`
	// Desktop is the name of that desktop:
	// the window's home, or for a window moved off a desktop over its capacity the one it went to.
	Desktop string `json:"desktop"`
}

// UnplacedWindow is an open window of the hub that a retile did not place on its home, and why.
type UnplacedWindow struct {
	Worktree string `json:"worktree"`
	Reason   string `json:"reason"`
}

// RetileReport is what a retile did with each open window of the hub.
// A window whose worktree has an entry in the places file but whose window is not open is in none of the lists.
type RetileReport struct {
	// Overflowed holds the windows moved off a desktop over its capacity, each with the desktop it went to.
	// A retile that runs to its end names such a window in one of the other lists too.
	Overflowed []RetiledWindow `json:"overflowed"`
	// Retiled holds the windows put in their zones on desktops whose grid was built anew.
	Retiled []RetiledWindow `json:"retiled"`
	// InPlace holds the windows of desktops whose grid already stood as the retile would build it.
	InPlace []RetiledWindow `json:"in_place"`
	// NotPlaced holds the windows not placed on their homes.
	NotPlaced []UnplacedWindow `json:"not_placed"`
}

// homeGrid is the grid a retile builds on one home desktop.
type homeGrid struct {
	desktop Desktop
	order   ApplyOrder
	// members are the hub's windows the grid holds, in zone order.
	members []homedWindow
	// inPlace reports that the desktop's grid already stands as order would build it.
	inPlace bool
}

// homedWindow is an open window of the hub that goes back to its home desktop.
type homedWindow struct {
	worktree string
	entry    Entry
	window   Window
	// home is the desktop the entry's home is now.
	home Desktop
}

// lockPlacements takes the placement lock within the flow's bound, for a run that holds it throughout.
// The returned release logs a failure to release.
// A lock not free within the bound is a transientError.
func (f Flow) lockPlacements(ctx context.Context) (func(), error) {
	held, taken, err := acquireWithin(ctx, f.lockPath, f.lockWait, f.acquireLock)
	if err != nil {
		return nil, fmt.Errorf("kwinplace: placement lock: %w", err)
	}
	if !taken {
		return nil, transientError{fmt.Errorf("kwinplace: placement lock %s not free within %s of waiting", f.lockPath, f.lockWait)}
	}
	return func() {
		if err := held.Release(); err != nil {
			logger.Warn("kwinplace: placement lock not released", "path", f.lockPath, "error", err)
		}
	}, nil
}

// queryTiling queries KWin for a run that tiles on tilingOutput.
// It returns the snapshot with the largest grid the screen takes.
func (f Flow) queryTiling(ctx context.Context, tilingOutput string, minTileWidth, minTileHeight int) (Snapshot, Grid, error) {
	snap, _, err := f.Query(ctx, tilingOutput, f.now(), defaultScriptLockWait)
	if err != nil {
		return Snapshot{}, Grid{}, err
	}
	if !snap.PerDesktopTiling {
		return Snapshot{}, Grid{}, errors.New("kwinplace: retiling is unsupported: KWin does not tile each desktop on its own")
	}
	screen := slices.IndexFunc(snap.Outputs, func(o Output) bool { return o.Name == tilingOutput })
	if screen < 0 {
		return Snapshot{}, Grid{}, fmt.Errorf("kwinplace: KWin reports no output %q", tilingOutput)
	}
	return snap, Capacity(snap.Outputs[screen].Geometry, minTileWidth, minTileHeight), nil
}

// Retile puts each open window of the hub back on its home desktop, tiled in its zone in order-key order.
// It holds the placement lock throughout, so no placement runs between its query and its applies.
// It first moves the hub's windows past a desktop's capacity on to later desktops, keeping their homes.
// A window it is about to take home is not moved so, and room is left for it there.
// Each home desktop's grid holds the hub's windows homed there first.
// The other windows there that the hub or another hub of the machine remembers follow them, as they stand.
// A window no hub remembers takes no zone, and only the hub's own windows are moved off their desktop.
// A desktop whose grid already holds its windows so is left untouched.
// A window is not taken home when its placement is still running or its worktree's mode is off or cannot be read.
// Nor is one that is minimized, has no home that is still a desktop, or has a home with no zone left for it.
// Such a window stays where it is unless it is moved off a desktop over its capacity.
// A window already on its home keeps its zone there over one coming from another desktop.
// An error from the screen, the lock or a query means no window was placed on its home.
// Such an error, and a ctx that ends during the applies, is returned with the report of what was done until then.
// An apply that fails leaves that desktop's windows unplaced, naming the failure,
// and the other desktops are still retiled.
// A window that did not get to its home may still sit on a desktop whose grid was built.
// It is put back into that grid after the desktop's other windows.
// Its reason says so when the grid has no zone for it.
// The windows put on their home are recorded as last seen there; no order key changes.
func (f Flow) Retile(ctx context.Context, req RetileRequest) (RetileReport, error) {
	tilingOutput, err := f.ReadTilingOutput(ctx)
	if err != nil {
		return RetileReport{}, fmt.Errorf("kwinplace: read the tiling screen: %w", err)
	}
	release, err := f.lockPlacements(ctx)
	if err != nil {
		return RetileReport{}, err
	}
	defer release()

	snap, capacity, err := f.queryTiling(ctx, tilingOutput, req.MinTileWidth, req.MinTileHeight)
	if err != nil {
		return RetileReport{}, err
	}

	report := RetileReport{Overflowed: []RetiledWindow{}, Retiled: []RetiledWindow{}, InPlace: []RetiledWindow{}, NotPlaced: []UnplacedWindow{}}
	path := PlacesPath(req.BoltDir)
	places := ReadPlaces(path)
	before, _, _ := planRetile(snap, places, tilingOutput, capacity, hubWindowIDs(snap, places, readOtherPlaces(req.OtherBoltDirs)), req.Mode)
	// A move that finds the script lock taken is left for the next run, as the report lists no failed move.
	moved, changed, _ := f.spill(ctx, tilingOutput, snap, req, homingWindows(before, tilingOutput))
	for _, move := range moved {
		report.Overflowed = append(report.Overflowed, RetiledWindow{Worktree: move.worktree, Desktop: move.to.Name})
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if changed {
		if snap, capacity, err = f.queryTiling(ctx, tilingOutput, req.MinTileWidth, req.MinTileHeight); err != nil {
			return report, err
		}
	}

	places = ReadPlaces(path)
	hub := hubWindowIDs(snap, places, readOtherPlaces(req.OtherBoltDirs))
	grids, moving, unplaced := planRetile(snap, places, tilingOutput, capacity, hub, req.Mode)
	report.NotPlaced = unplaced
	var landed []homedWindow
	// Deferred after the lock's release, so it runs before it, however the applies end.
	defer func() {
		if err := recordRetiled(path, landed, tilingOutput); err != nil {
			logger.Warn("kwinplace: retiled windows not recorded", "error", err)
		}
	}()

	// applied holds the grids KWin built, and stranded the windows that did not get to their home.
	var applied []homeGrid
	var stranded []homedWindow
	for _, grid := range grids {
		if grid.inPlace {
			report.InPlace = append(report.InPlace, retiledWindows(grid)...)
			continue
		}
		applyReport, err := f.Apply(ctx, grid.order)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return report, ctxErr
			}
			for _, member := range grid.members {
				report.NotPlaced = append(report.NotPlaced, UnplacedWindow{Worktree: member.worktree, Reason: err.Error()})
			}
			stranded = append(stranded, grid.members...)
			continue
		}
		applied = append(applied, grid)
		for _, member := range grid.members {
			if !landedOn(applyReport, member.window.InternalID, grid.desktop.ID) {
				report.NotPlaced = append(report.NotPlaced, UnplacedWindow{Worktree: member.worktree, Reason: reasonNotLanded})
				stranded = append(stranded, member)
				continue
			}
			report.Retiled = append(report.Retiled, RetiledWindow{Worktree: member.worktree, Desktop: grid.desktop.Name})
			landed = append(landed, member)
		}
	}

	if len(stranded) > 0 && len(applied) > 0 {
		if err := f.putBack(ctx, snap, tilingOutput, capacity, applied, stranded, moving, hub, report.NotPlaced); err != nil {
			return report, err
		}
	}
	return report, nil
}

// homingWindows returns, by internal id, the desktop of each window grids bring to a desktop it does not sit on.
func homingWindows(grids []homeGrid, tilingOutput string) map[string]string {
	homing := map[string]string{}
	for _, grid := range grids {
		for _, member := range grid.members {
			if !sitsOn(member.window, grid.desktop.ID, tilingOutput) {
				homing[member.window.InternalID] = grid.desktop.ID
			}
		}
	}
	return homing
}

// putBack builds again each applied grid whose desktop a stranded window still sits on, with that window in it.
// It adds to the window's reason in unplaced when the window gets no zone back.
// The only error it returns is that of an ended ctx.
// snap is the one the grids were planned from.
// moving holds the internal ids of the windows they hold.
// hub holds those of the open windows the hub or another hub of the machine remembers.
func (f Flow) putBack(ctx context.Context, snap Snapshot, tilingOutput string, capacity Grid, applied []homeGrid, stranded []homedWindow, moving, hub map[string]bool, unplaced []UnplacedWindow) error {
	// A failed apply may have moved its windows all the same, so where they sit is read again.
	fresh, _, err := f.Query(ctx, tilingOutput, f.now(), defaultScriptLockWait)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		logger.Warn("kwinplace: windows not read again, taking them to sit where they did", "error", err)
	default:
		snap = fresh
	}

	givenBack := map[string]bool{}
	for _, window := range stranded {
		delete(moving, window.window.InternalID)
		givenBack[window.window.InternalID] = true
	}
	for _, grid := range applied {
		var back []homedWindow
		for _, window := range stranded {
			if slices.ContainsFunc(snap.Windows, func(w Window) bool {
				return w.InternalID == window.window.InternalID && sitsOn(w, grid.desktop.ID, tilingOutput)
			}) {
				back = append(back, window)
			}
		}
		if len(back) == 0 {
			continue
		}
		// Never nil: the apply script reads a list.
		moved := []string{}
		for _, member := range grid.members {
			if moving[member.window.InternalID] {
				moved = append(moved, member.window.InternalID)
			}
		}
		order := gridOrder(snap, grid.desktop.ID, tilingOutput, capacity, moved, moving, givenBack, hub)
		applyReport, err := f.Apply(ctx, order)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for _, window := range back {
			id := window.window.InternalID
			var more string
			switch {
			case err != nil:
				more = "; the grid of the desktop it sits on was not built again around it: " + err.Error()
			case !slices.Contains(order.Zones, id):
				more = "; the desktop it sits on has no zone left for it"
			case !slices.ContainsFunc(applyReport.Windows, func(w AppliedWindow) bool { return w.InternalID == id && w.Tiled }):
				more = "; KWin did not tile it again where it sits"
			default:
				continue
			}
			i := slices.IndexFunc(unplaced, func(u UnplacedWindow) bool { return u.Worktree == window.worktree })
			unplaced[i].Reason += more
		}
	}
	return nil
}

// landedOn reports whether the apply report shows the window id on desktop alone.
func landedOn(report ApplyReport, id, desktop string) bool {
	return slices.ContainsFunc(report.Windows, func(w AppliedWindow) bool {
		return w.InternalID == id && slices.Equal(w.Desktops, []string{desktop})
	})
}

// hubWindowIDs returns the internal ids of the open windows that entries of places or of others name.
// places are the hub's own, and others those of the machine's other hubs.
func hubWindowIDs(snap Snapshot, places Places, others []Places) map[string]bool {
	hub := map[string]bool{}
	for _, remembered := range append([]Places{places}, others...) {
		for _, entry := range remembered {
			if window, open := windowIn(snap, entry.PID, entry.Title); open {
				hub[window.InternalID] = true
			}
		}
	}
	return hub
}

// planRetile returns, in desktop order, the grid of each home desktop that has a window of the hub to hold.
// It also returns the internal ids of the windows those grids hold.
// Its last result lists the open windows of the hub that are left where they are.
// hub holds the internal ids of the open windows the hub or another hub of the machine remembers.
func planRetile(snap Snapshot, places Places, tilingOutput string, capacity Grid, hub map[string]bool, mode func(string) (string, error)) ([]homeGrid, map[string]bool, []UnplacedWindow) {
	unplaced := []UnplacedWindow{}
	byHome := map[string][]homedWindow{}
	// moving holds the internal id of every window of the hub that a grid holds.
	moving := map[string]bool{}
	desktops := snap.orderedDesktops()
	for _, worktree := range slices.Sorted(maps.Keys(places)) {
		entry := places[worktree]
		window, open := windowIn(snap, entry.PID, entry.Title)
		if !open {
			continue
		}
		if reason := leftReason(snap, entry, window, mode); reason != "" {
			unplaced = append(unplaced, UnplacedWindow{Worktree: worktree, Reason: reason})
			continue
		}
		home := snap.homeOf(entry)
		desktop := desktops[slices.IndexFunc(desktops, func(d Desktop) bool { return d.ID == home })]
		byHome[home] = append(byHome[home], homedWindow{worktree: worktree, entry: entry, window: window, home: desktop})
		moving[window.InternalID] = true
	}

	for _, members := range byHome {
		slices.SortFunc(members, func(a, b homedWindow) int {
			return cmp.Or(cmp.Compare(a.entry.OrderKey, b.entry.OrderKey), cmp.Compare(a.worktree, b.worktree))
		})
	}
	// A window that its full home leaves out stays where it sits and takes room there,
	// so the homes are trimmed until none changes.
	for trimmed := true; trimmed; {
		trimmed = false
		for _, desktop := range desktops {
			members := byHome[desktop.ID]
			room := max(0, capacity.Rows*capacity.Cols-len(otherWindows(snap, desktop.ID, tilingOutput, moving, hub)))
			if len(members) <= room {
				continue
			}
			kept, left := trimToRoom(members, room, desktop.ID, tilingOutput)
			byHome[desktop.ID] = kept
			for _, member := range left {
				delete(moving, member.window.InternalID)
				unplaced = append(unplaced, UnplacedWindow{Worktree: member.worktree, Reason: reasonFull})
			}
			trimmed = true
		}
	}

	var grids []homeGrid
	for _, desktop := range desktops {
		members := byHome[desktop.ID]
		if len(members) == 0 {
			continue
		}
		var moved []string
		for _, member := range members {
			moved = append(moved, member.window.InternalID)
		}
		order := gridOrder(snap, desktop.ID, tilingOutput, capacity, moved, moving, nil, hub)
		grids = append(grids, homeGrid{
			desktop: desktop,
			order:   order,
			members: members,
			inPlace: gridStands(snap.Tiles[desktop.ID], order.Zones, members, desktop.ID, tilingOutput),
		})
	}
	return grids, moving, unplaced
}

// trimToRoom splits the members of a home, in zone order, into the room of them it keeps and the rest.
// Members already on the home are kept first, and the kept ones stay in zone order.
func trimToRoom(members []homedWindow, room int, desktop, tilingOutput string) (kept, left []homedWindow) {
	var sitting, coming []homedWindow
	for _, member := range members {
		if sitsOn(member.window, desktop, tilingOutput) {
			sitting = append(sitting, member)
		} else {
			coming = append(coming, member)
		}
	}
	left = append(sitting, coming...)[room:]
	for _, member := range members {
		if !slices.ContainsFunc(left, func(l homedWindow) bool { return l.worktree == member.worktree }) {
			kept = append(kept, member)
		}
	}
	return kept, left
}

// sitsOn reports whether the window is on the tiling output and on desktop alone.
func sitsOn(window Window, desktop, tilingOutput string) bool {
	return window.Output == tilingOutput && slices.Equal(window.Desktops, []string{desktop})
}

// otherWindows returns the windows hub names that take up room on desktop beside the ones moving names.
// hub holds the internal ids of the open windows the hub or another hub of the machine remembers.
func otherWindows(snap Snapshot, desktop, tilingOutput string, moving, hub map[string]bool) []Window {
	var others []Window
	for _, window := range snap.Windows {
		if hub[window.InternalID] && !moving[window.InternalID] && !window.Minimized && sitsOn(window, desktop, tilingOutput) {
			others = append(others, window)
		}
	}
	return others
}

// gridOrder returns the apply of desktop's grid.
// The moved windows come first, then the other windows there that hub names, as they stand.
// The other windows givenBack names come last.
// The grid has no more zones than capacity, so windows past it get none.
func gridOrder(snap Snapshot, desktop, tilingOutput string, capacity Grid, moved []string, moving, givenBack, hub map[string]bool) ApplyOrder {
	zones := slices.Clone(moved)
	var last []string
	for _, id := range CurrentOrder(snap.Tiles[desktop], otherWindows(snap, desktop, tilingOutput, moving, hub)) {
		if givenBack[id] {
			last = append(last, id)
			continue
		}
		zones = append(zones, id)
	}
	zones = append(zones, last...)
	zones = zones[:min(len(zones), capacity.Rows*capacity.Cols)]
	grid := GridFor(len(zones), capacity)
	for len(zones) < grid.Rows*grid.Cols {
		zones = append(zones, "")
	}
	return ApplyOrder{
		TilingOutput: tilingOutput,
		Desktop:      desktop,
		Rows:         grid.Rows,
		Cols:         grid.Cols,
		Zones:        zones,
		Moved:        moved,
	}
}

// leftReason returns why the open window of entry stays where it is, "" when it goes back to its home.
func leftReason(snap Snapshot, entry Entry, window Window, mode func(string) (string, error)) string {
	if !entry.Settled() {
		return reasonPlacing
	}
	inForce, err := mode(entry.Worktree)
	switch {
	case err != nil:
		return err.Error()
	case inForce == beamsetting.WindowPlacementOff:
		return reasonOff
	case window.Minimized:
		return reasonMinimized
	case entry.Home == "":
		return reasonNoHome
	case snap.homeOf(entry) == "":
		return reasonHomeGone
	}
	return ""
}

// gridStands reports whether tiles already hold zones one window to a zone, with every member on desktop alone.
// A one by one grid has no leaf zone to read, so it never stands.
func gridStands(tiles []Tile, zones []string, members []homedWindow, desktop, tilingOutput string) bool {
	if len(zones) < 2 || len(tiles) != len(zones) {
		return false
	}
	for _, member := range members {
		if !sitsOn(member.window, desktop, tilingOutput) {
			return false
		}
	}
	for i, id := range zones {
		if id == "" {
			if len(tiles[i].Windows) != 0 {
				return false
			}
			continue
		}
		if !slices.Equal(tiles[i].Windows, []string{id}) {
			return false
		}
	}
	return true
}

func retiledWindows(grid homeGrid) []RetiledWindow {
	windows := make([]RetiledWindow, 0, len(grid.members))
	for _, member := range grid.members {
		windows = append(windows, RetiledWindow{Worktree: member.worktree, Desktop: grid.desktop.Name})
	}
	return windows
}

// recordRetiled records each window put on its home as last seen there, on the tiling output,
// and its home as that desktop's id, name and position now.
// An entry that has since taken a newer window is left unchanged.
func recordRetiled(path string, landed []homedWindow, tilingOutput string) error {
	if len(landed) == 0 {
		return nil
	}
	return writePlaces(path, func(places Places) Places {
		for _, member := range landed {
			entry, found := places[member.worktree]
			if !found || entry.PID != member.entry.PID {
				continue
			}
			setHome(&entry, member.home.ID, []Desktop{member.home})
			entry.LastDesktop, entry.Output = member.home.ID, tilingOutput
			places[member.worktree] = entry
		}
		return places
	})
}
