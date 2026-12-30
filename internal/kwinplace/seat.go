// seat.go puts the hub's untiled windows into free tiles of the desktop they sit on or a later one.

package kwinplace

import (
	"context"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/logger"
)

// seat is an untiled window of the hub and the free tile it goes into.
type seat struct {
	// worktree, pid and id name the window.
	worktree string
	pid      int
	id       string
	from     string
	to       Desktop
	tile     int
}

// planSeats returns where the hub's untiled windows go.
// Each goes into the first free tile of the desktop it sits on or a later one.
// A window counts when a settled entry of places names it and its worktree's mode is read and is not off.
// It must sit on the tiling output, on one desktop alone, not minimized and in no tile of that desktop.
// Windows on an earlier desktop are seated first.
// On one desktop, they are seated in the order they stand.
// A window that no desktop from its own on has a free tile for stays where it is,
// and no other window is put into a tile it covers.
func planSeats(snap Snapshot, places Places, tilingOutput string, mode func(string) (string, error)) []seat {
	untiled := map[string][]Window{}
	owner := map[string]string{}
	moving := map[string]bool{}
	for worktree, entry := range places {
		window, open := windowIn(snap, entry.PID, entry.Title)
		desktop := desktopOf(window)
		if !open || !entry.Settled() || window.Minimized || window.Output != tilingOutput || desktop == "" {
			continue
		}
		if _, tiled := zoneHolding(snap.Tiles[desktop], window.InternalID); tiled {
			continue
		}
		// mode may read the worktree's settings from disk, so it is asked last.
		if inForce, err := mode(worktree); err != nil || inForce == beamsetting.WindowPlacementOff {
			continue
		}
		untiled[desktop] = append(untiled[desktop], window)
		owner[window.InternalID] = worktree
		moving[window.InternalID] = true
	}

	desktops := snap.orderedDesktops()
	for {
		taken := map[string]map[int]bool{}
		var seats []seat
		// A window with no seat covers tiles where it stands, so the seats are planned again with it out of moving.
		// moving only shrinks, so the replanning ends.
		replan := false
		for i, desktop := range desktops {
			for _, id := range CurrentOrder(snap.Tiles[desktop.ID], untiled[desktop.ID]) {
				seated := false
				for _, to := range desktops[i:] {
					if taken[to.ID] == nil {
						taken[to.ID] = map[int]bool{}
					}
					tile, free := snap.firstFreeTileFor(id, to.ID, tilingOutput, taken[to.ID], moving)
					if !free {
						continue
					}
					taken[to.ID][tile] = true
					worktree := owner[id]
					seats = append(seats, seat{worktree: worktree, pid: places[worktree].PID, id: id, from: desktop.ID, to: to, tile: tile})
					seated = true
					break
				}
				if !seated && moving[id] {
					delete(moving, id)
					replan = true
				}
			}
		}
		if !replan {
			return seats
		}
	}
}

// seatUntiled puts the hub's untiled windows into free tiles, for a caller holding the placement lock.
// snap is a query made under the lock.
// A window goes to a later desktop only into a free tile there,
// and no tiled window moves.
// It records where the moved windows are now, and that one taken off its full home awaits a free tile there.
// No home and no order key changes.
// It returns the windows KWin put in their tile's desktop.
// A failure is only logged,
// and the windows it would have put into their tiles stay where they are.
// When ctx is done, only the windows seated before then are returned.
func (f Flow) seatUntiled(ctx context.Context, tilingOutput string, snap Snapshot, req RetileRequest) []seat {
	path := PlacesPath(req.BoltDir)
	var seated []seat
	seats := planSeats(snap, ReadPlaces(path), tilingOutput, req.Mode)
	for _, desktop := range snap.orderedDesktops() {
		// Never nil: the apply script reads lists.
		order := ApplyOrder{TilingOutput: tilingOutput, Desktop: desktop.ID, Moved: []string{}, Snaps: []Snap{}}
		var these []seat
		for _, s := range seats {
			if s.to.ID != desktop.ID {
				continue
			}
			these = append(these, s)
			if s.from != desktop.ID {
				order.Moved = append(order.Moved, s.id)
			}
			order.Snaps = append(order.Snaps, Snap{Window: s.id, Tile: s.tile})
		}
		if len(these) == 0 || ctx.Err() != nil {
			continue
		}
		report, err := f.Apply(ctx, order)
		if err != nil {
			logger.Warn("kwinplace: untiled windows not put into the free tiles of a desktop", "desktop", desktop.ID, "error", err)
			continue
		}
		for _, s := range these {
			if landedOn(report, s.id, desktop.ID) {
				seated = append(seated, s)
			}
		}
	}
	if err := recordSeated(path, snap, seated, tilingOutput); err != nil {
		logger.Warn("kwinplace: seated windows not recorded", "error", err)
	}
	return seated
}

// recordSeated records each seated window as last seen on the desktop of its tile, on tilingOutput,
// so a later report does not take a window moved to a later desktop for one moved by hand.
// A window moved off its home awaits a free tile there, and one that awaited its home still does until it is on it.
// An entry whose process ID differs from the window's, or that is missing, is left unchanged.
func recordSeated(path string, snap Snapshot, seated []seat, tilingOutput string) error {
	if len(seated) == 0 {
		return nil
	}
	return writePlaces(path, func(places Places) Places {
		for _, s := range seated {
			entry, found := places[s.worktree]
			if !found || entry.PID != s.pid {
				continue
			}
			entry.LastDesktop, entry.Output = s.to.ID, tilingOutput
			home := snap.homeOf(entry)
			entry.AwaitsHome = home != s.to.ID && (entry.AwaitsHome || home == s.from)
			places[s.worktree] = entry
		}
		return places
	})
}
