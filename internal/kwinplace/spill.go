// spill.go moves the windows past a desktop's capacity on to later desktops, so each window there gets a zone.

package kwinplace

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/logger"
)

// spillMove is a window of the hub that leaves a desktop over its capacity for a later one.
type spillMove struct {
	// worktree, pid and id name the window.
	worktree string
	pid      int
	id       string
	from     string
	to       Desktop
}

// settledPlaces returns the entries of places whose placement has finished.
func settledPlaces(places Places) Places {
	settled := maps.Clone(places)
	maps.DeleteFunc(settled, func(_ string, entry Entry) bool { return !entry.Settled() })
	return settled
}

// settledHubWindowIDs returns the internal ids of the open windows that a settled entry of places or of others names.
// A window whose placement still runs sits wherever it opened, so it takes no room yet.
func settledHubWindowIDs(snap Snapshot, places Places, others []Places) map[string]bool {
	settled := make([]Places, 0, len(others))
	for _, other := range others {
		settled = append(settled, settledPlaces(other))
	}
	return hubWindowIDs(snap, settledPlaces(places), settled)
}

// planSpill returns the moves that leave no desktop with more windows than capacity takes.
// It counts the windows the hub of places or another hub of others remembers.
// Only a window of places whose mode is read and is not off moves, to the first later desktop with room.
// A desktop keeps the windows homed on it first, in order-key order, then the others as they stand.
// homing names, by internal id, the desktop each window is about to be brought to by the caller.
// Such a window takes room there and none where it sits, and is not moved.
// short counts the windows that are to move and that no later desktop has room for.
func planSpill(snap Snapshot, places Places, others []Places, tilingOutput string, capacity Grid, mode func(string) (string, error), homing map[string]string) (moves []spillMove, short int) {
	hub := settledHubWindowIDs(snap, places, others)
	own := map[string]string{}
	for worktree, entry := range settledPlaces(places) {
		if window, open := windowIn(snap, entry.PID, entry.Title); open {
			own[window.InternalID] = worktree
		}
	}
	movable := func(id string) bool {
		worktree, found := own[id]
		if !found {
			return false
		}
		inForce, err := mode(worktree)
		return err == nil && inForce != beamsetting.WindowPlacementOff
	}

	leavingForHome := map[string]bool{}
	arrivals := map[string]int{}
	for id, desktop := range homing {
		leavingForHome[id] = true
		arrivals[desktop]++
	}
	desktops := snap.orderedDesktops()
	held := make([][]Window, len(desktops))
	count := make([]int, len(desktops))
	for i, desktop := range desktops {
		held[i] = otherWindows(snap, desktop.ID, tilingOutput, leavingForHome, hub)
		count[i] = len(held[i]) + arrivals[desktop.ID]
	}
	size := capacity.Rows * capacity.Cols
	for i, desktop := range desktops {
		over := len(held[i]) - size
		if over <= 0 {
			continue
		}
		ids := CurrentOrder(snap.Tiles[desktop.ID], held[i])
		keys := map[string]int{}
		for _, id := range ids {
			if entry, found := places[own[id]]; found && snap.homeOf(entry) == desktop.ID {
				keys[id] = entry.OrderKey
			}
		}
		sortHomedFirst(ids, keys)
		var leaving []string
		for _, id := range slices.Backward(ids) {
			if len(leaving) < over && movable(id) {
				leaving = append(leaving, id)
			}
		}
		slices.Reverse(leaving)

		next := i + 1
		for _, id := range leaving {
			for next < len(desktops) && count[next] >= size {
				next++
			}
			if next == len(desktops) {
				short++
				continue
			}
			count[next]++
			worktree := own[id]
			moves = append(moves, spillMove{worktree: worktree, pid: places[worktree].PID, id: id, from: desktop.ID, to: desktops[next]})
		}
	}
	return moves, short
}

// overCapacity reports whether snap shows a window of the hub that is to move off a desktop over its capacity.
func overCapacity(snap Snapshot, tilingOutput string, req RetileRequest) bool {
	screen := slices.IndexFunc(snap.Outputs, func(o Output) bool { return o.Name == tilingOutput })
	if screen < 0 {
		return false
	}
	capacity := Capacity(snap.Outputs[screen].Geometry, req.MinTileWidth, req.MinTileHeight)
	moves, short := planSpill(snap, ReadPlaces(PlacesPath(req.BoltDir)), readOtherPlaces(req.OtherBoltDirs), tilingOutput, capacity, req.Mode, nil)
	return len(moves)+short > 0
}

// spill moves the hub's windows past a desktop's capacity on to later desktops, for a caller holding the placement lock.
// It creates desktops after the last one when the later ones have no room.
// It builds the grid of each desktop it moves windows to or from.
// It records where the moved windows are now.
// No home and no order key changes.
// A window whose placement still runs takes no room, but keeps a zone after the others in a grid that has one.
// snap is a query made under the lock, and homing is as planSpill takes it.
// It returns the windows KWin put on their new desktop, and whether it changed anything snap shows.
// Whatever fails is logged, and the windows it keeps from moving stay where they are.
// busy is the failure of an apply that found the script lock taken, which a later run may not meet.
// A caller checks ctx afterwards.
func (f Flow) spill(ctx context.Context, tilingOutput string, snap Snapshot, req RetileRequest, homing map[string]string) (moved []spillMove, changed bool, busy error) {
	screen := slices.IndexFunc(snap.Outputs, func(o Output) bool { return o.Name == tilingOutput })
	if screen < 0 {
		return nil, false, nil
	}
	capacity := Capacity(snap.Outputs[screen].Geometry, req.MinTileWidth, req.MinTileHeight)
	path := PlacesPath(req.BoltDir)
	places := ReadPlaces(path)
	others := readOtherPlaces(req.OtherBoltDirs)

	moves, short := planSpill(snap, places, others, tilingOutput, capacity, req.Mode, homing)
	if short > 0 {
		size := capacity.Rows * capacity.Cols
		count := len(snap.Desktops)
		create := missingDesktops(count, count+(short-1)/size, places)
		logger.Info("kwinplace: creating desktops for the windows past a desktop's capacity", "desktops", create)
		if err := f.CreateDesktops(ctx, create); err != nil {
			logger.Warn("kwinplace: desktops not created, so some windows stay past their desktop's capacity", "error", err)
		} else {
			changed = true
			fresh, _, err := f.Query(ctx, tilingOutput, f.now(), defaultScriptLockWait)
			if err != nil {
				logger.Warn("kwinplace: windows not read again after creating desktops", "error", err)
				return nil, changed, nil
			}
			snap = fresh
			moves, _ = planSpill(snap, places, others, tilingOutput, capacity, req.Mode, homing)
		}
	}
	if len(moves) == 0 {
		return nil, changed, nil
	}

	hub := hubWindowIDs(snap, places, others)
	settled := settledHubWindowIDs(snap, places, others)
	placing := map[string]bool{}
	for id := range hub {
		if !settled[id] {
			placing[id] = true
		}
	}
	build := func(desktop string, arriving []string, moving map[string]bool) (ApplyReport, bool) {
		changed = true
		report, err := f.Apply(ctx, gridOrder(snap, desktop, tilingOutput, capacity, arriving, moving, placing, hub))
		if errors.Is(err, errScriptLockBusy) {
			busy = err
		}
		if err != nil {
			logger.Warn("kwinplace: grid not built while moving windows past a desktop's capacity", "desktop", desktop, "error", err)
			return ApplyReport{}, false
		}
		return report, true
	}
	// The destinations are built first, so a window leaves its desktop's grid only once KWin has moved it.
	gone := map[string]map[string]bool{}
	for _, desktop := range snap.orderedDesktops() {
		var arriving []string
		moving := map[string]bool{}
		for _, move := range moves {
			if move.to.ID == desktop.ID {
				arriving = append(arriving, move.id)
				moving[move.id] = true
			}
		}
		if len(arriving) == 0 || ctx.Err() != nil {
			continue
		}
		report, built := build(desktop.ID, arriving, moving)
		if !built {
			continue
		}
		for _, move := range moves {
			if move.to.ID == desktop.ID && landedOn(report, move.id, desktop.ID) {
				moved = append(moved, move)
				if gone[move.from] == nil {
					gone[move.from] = map[string]bool{}
				}
				gone[move.from][move.id] = true
			}
		}
	}
	for _, desktop := range snap.orderedDesktops() {
		if gone[desktop.ID] != nil && ctx.Err() == nil {
			// Never nil: the apply script reads a list.
			build(desktop.ID, []string{}, gone[desktop.ID])
		}
	}
	if err := recordSpilled(path, moved, tilingOutput); err != nil {
		logger.Warn("kwinplace: moved windows not recorded", "error", err)
	}
	return moved, changed, busy
}

// recordSpilled records each moved window as last seen on its new desktop,
// so a later report does not take it for one moved by hand and rehome it.
// An entry that has since taken a newer window is left unchanged.
func recordSpilled(path string, moved []spillMove, tilingOutput string) error {
	if len(moved) == 0 {
		return nil
	}
	return writePlaces(path, func(places Places) Places {
		for _, move := range moved {
			entry, found := places[move.worktree]
			if !found || entry.PID != move.pid {
				continue
			}
			entry.LastDesktop, entry.Output = move.to.ID, tilingOutput
			places[move.worktree] = entry
		}
		return places
	})
}
