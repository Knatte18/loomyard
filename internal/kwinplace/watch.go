// watch.go waits for a placed window to close, then builds again the grid of the desktop it left.
// That regrid also moves windows past any desktop's capacity on.

package kwinplace

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/logger"
)

// The wait for a window to close looks at its process from the floor, doubling to the ceiling while it lives.
const (
	closePollFloor   = time.Second
	closePollCeiling = 8 * time.Second
)

// RegridAfterClose waits until the window process pid ends.
// It then moves the windows past any desktop's capacity on.
// It builds again the grid of the desktop that process's window was last on, as the worktree's entry records it.
// worktree names the window's worktree in the hub of req.
// landed is the desktop the window was placed on.
// Its grid is the one built when the entry has since taken a newer window or names no desktop.
// A regrid that fails because a lock stayed taken is tried again a few times.
// It returns ctx's error when ctx ends during a wait.
func (f Flow) RegridAfterClose(ctx context.Context, req RetileRequest, worktree string, pid int, landed string) error {
	for wait := closePollFloor; f.isAlive(pid); wait = min(2*wait, closePollCeiling) {
		f.sleep(ctx, wait)
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	desktop := landed
	if entry := ReadPlaces(PlacesPath(req.BoltDir))[worktree]; entry.PID == pid && entry.LastDesktop != "" {
		desktop = entry.LastDesktop
	}
	for attempt := 1; ; attempt++ {
		err := f.Regrid(ctx, req, desktop)
		if err == nil || attempt >= f.placeAttempts || !worthRetrying(err) {
			return err
		}
		logger.Info("kwinplace: regrid failed, trying again", "worktree", worktree, "attempt", attempt, "reason", err)
		f.sleep(ctx, f.retryPause)
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

// Regrid builds again, under the placement lock, the grid of desktop.
// It first moves the hub's windows past any desktop's capacity on to later desktops, keeping their homes.
// The grid holds the hub's windows on desktop and the other windows there that any hub of the machine remembers.
// It takes as many zones as those windows and no more than the screen takes.
// The windows homed on desktop come first in order-key order, then the hub's other windows there as they stand.
// A window whose placement still runs, or whose worktree's mode is off or cannot be read, keeps its zone after them.
// So does a window another hub of the machine remembers.
// A minimized window and a window no hub remembers get none.
// The grid of a desktop that no longer exists or holds no window of the hub to grid is not built.
// Nor is one that already stands so.
// A move that finds the script lock taken ends the regrid with that failure.
func (f Flow) Regrid(ctx context.Context, req RetileRequest, desktop string) error {
	tilingOutput, err := f.ReadTilingOutput(ctx)
	if err != nil {
		return fmt.Errorf("kwinplace: read the tiling screen: %w", err)
	}
	release, err := f.lockPlacements(ctx)
	if err != nil {
		return err
	}
	defer release()

	snap, capacity, err := f.queryTiling(ctx, tilingOutput, req.MinTileWidth, req.MinTileHeight)
	if err != nil {
		return err
	}
	_, changed, busy := f.spill(ctx, tilingOutput, snap, req, nil)
	if err := cmp.Or(ctx.Err(), busy); err != nil {
		return err
	}
	if changed {
		if snap, capacity, err = f.queryTiling(ctx, tilingOutput, req.MinTileWidth, req.MinTileHeight); err != nil {
			return err
		}
	}
	if !snap.hasDesktop(desktop) {
		return nil
	}
	places := ReadPlaces(PlacesPath(req.BoltDir))
	var members []homedWindow
	for _, worktree := range slices.Sorted(maps.Keys(places)) {
		entry := places[worktree]
		window, open := windowIn(snap, entry.PID, entry.Title)
		if !open || !entry.Settled() || window.Minimized || !sitsOn(window, desktop, tilingOutput) {
			continue
		}
		if mode, err := req.Mode(worktree); err != nil || mode == beamsetting.WindowPlacementOff {
			continue
		}
		members = append(members, homedWindow{worktree: worktree, entry: entry, window: window})
	}
	if len(members) == 0 {
		return nil
	}

	windows := make([]Window, 0, len(members))
	for _, member := range members {
		windows = append(windows, member.window)
	}
	standing := CurrentOrder(snap.Tiles[desktop], windows)
	homedHere := func(member homedWindow) bool { return snap.homeOf(member.entry) == desktop }
	slices.SortStableFunc(members, func(a, b homedWindow) int {
		switch {
		case homedHere(a) && homedHere(b):
			return cmp.Compare(a.entry.OrderKey, b.entry.OrderKey)
		case homedHere(a):
			return -1
		case homedHere(b):
			return 1
		}
		return cmp.Compare(slices.Index(standing, a.window.InternalID), slices.Index(standing, b.window.InternalID))
	})
	moved := make([]string, 0, len(members))
	moving := map[string]bool{}
	for _, member := range members {
		moved = append(moved, member.window.InternalID)
		moving[member.window.InternalID] = true
	}
	order := gridOrder(snap, desktop, tilingOutput, capacity, moved, moving, nil, hubWindowIDs(snap, places, readOtherPlaces(req.OtherBoltDirs)))
	if gridStands(snap.Tiles[desktop], order.Zones, members, desktop, tilingOutput) {
		return nil
	}
	_, err = f.Apply(ctx, order)
	return err
}
