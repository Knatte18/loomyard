// retile.go puts a hub's open windows back into free tiles of their home desktops.

package kwinplace

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Why a retile does not place an open window.
const (
	reasonPlacing   = "its placement is still running"
	reasonOff       = "window placement is off for its worktree"
	reasonMinimized = "it is minimized"
	reasonNoHome    = "it has no home desktop"
	reasonHomeGone  = "its home desktop no longer exists"
	reasonFull      = "its home desktop has no free tile for it"
	reasonNotLanded = "KWin did not put it on its home desktop"
)

// RetileRequest is a hub whose open windows go back to their remembered places.
type RetileRequest struct {
	// BoltDir is the hub's checkout directory, under which the remembered places are kept.
	BoltDir string
	// Mode returns the window placement mode in force for the window of a worktree: off, same or next.
	Mode func(worktree string) (string, error)
}

// RetiledWindow is a window of the hub and the desktop a retile put it on or found it in a tile of.
type RetiledWindow struct {
	Worktree string `json:"worktree"`
	// Desktop is the name of that desktop.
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
	// Seated holds the untiled windows put into a free tile, each with the desktop of that tile.
	// The tile is on the desktop the window sat on or a later one.
	// A window not taken home may be named in NotPlaced too.
	Seated []RetiledWindow `json:"seated"`
	// Retiled holds the windows put into a free tile of their home.
	Retiled []RetiledWindow `json:"retiled"`
	// InPlace holds the windows already in a tile of their home.
	InPlace []RetiledWindow `json:"in_place"`
	// NotPlaced holds the windows not placed on their homes.
	NotPlaced []UnplacedWindow `json:"not_placed"`
}

// homeGoing is an open window of the hub that goes into a free tile of its home desktop.
type homeGoing struct {
	worktree string
	entry    Entry
	window   Window
	// home is the desktop the entry's home is now.
	home Desktop
	// tile indexes the free tile of home the window goes into.
	tile int
}

// lockPlacements takes the placement lock within the flow's bound, for a run that holds it throughout.
// The returned release logs a failure to release.
func (f Flow) lockPlacements(ctx context.Context) (func(), error) {
	held, taken, err := acquireWithin(ctx, f.lockPath, f.lockWait, f.acquireLock)
	if err != nil {
		return nil, fmt.Errorf("kwinplace: placement lock: %w", err)
	}
	if !taken {
		return nil, fmt.Errorf("kwinplace: placement lock %s not free within %s of waiting (%s)", f.lockPath, f.lockWait, lock.HolderNote(f.lockPath))
	}
	return func() {
		if err := held.Release(); err != nil {
			logger.Warn("kwinplace: placement lock not released", "path", f.lockPath, "error", err)
		}
	}, nil
}

// queryTiling returns KWin's snapshot for a run that tiles on tilingOutput.
func (f Flow) queryTiling(ctx context.Context, tilingOutput string) (Snapshot, error) {
	snap, _, err := f.Query(ctx, tilingOutput, f.now(), defaultScriptLockWait)
	if err != nil {
		return Snapshot{}, err
	}
	if !snap.PerDesktopTiling {
		return Snapshot{}, errors.New("kwinplace: retiling is unsupported: KWin does not tile each desktop on its own")
	}
	if !slices.ContainsFunc(snap.Outputs, func(o Output) bool { return o.Name == tilingOutput }) {
		return Snapshot{}, fmt.Errorf("kwinplace: KWin reports no output %q", tilingOutput)
	}
	return snap, nil
}

// tilingRun is one run that puts the hub's windows into tiles.
// It holds the placement lock until release is called.
type tilingRun struct {
	flow         Flow
	release      func()
	path         string
	tilingOutput string
	// snap is KWin's state as queried under the lock.
	snap Snapshot
	// keepActive leaves a window that holds the focus where it is.
	keepActive bool
}

// beginTiling returns a run over the hub whose checkout is at boltDir.
// The caller releases the run, unless there is an error.
func (f Flow) beginTiling(ctx context.Context, boltDir string) (tilingRun, error) {
	tilingOutput, err := f.ReadTilingOutput(ctx)
	if err != nil {
		return tilingRun{}, fmt.Errorf("kwinplace: read the tiling screen: %w", err)
	}
	release, err := f.lockPlacements(ctx)
	if err != nil {
		return tilingRun{}, err
	}
	snap, err := f.queryTiling(ctx, tilingOutput)
	if err != nil {
		release()
		return tilingRun{}, err
	}
	return tilingRun{flow: f, release: release, path: PlacesPath(boltDir), tilingOutput: tilingOutput, snap: snap}, nil
}

// newRetileReport returns the report of a retile that has moved nothing yet.
func newRetileReport(inPlace []RetiledWindow, unplaced []UnplacedWindow) RetileReport {
	return RetileReport{
		Seated:    []RetiledWindow{},
		Retiled:   []RetiledWindow{},
		InPlace:   append([]RetiledWindow{}, inPlace...),
		NotPlaced: unplaced,
	}
}

// takeHome puts each window of going into its tile, one desktop at a time, and records the ones KWin put there.
// It returns those windows, and the ones left where they were with why.
// A failed apply leaves its desktop's windows, and the other desktops still get theirs.
// The error is ctx's once it ends, and the windows moved before that are still recorded and returned.
func (r tilingRun) takeHome(ctx context.Context, going []homeGoing) (taken []RetiledWindow, left []UnplacedWindow, err error) {
	taken = []RetiledWindow{}
	var landed []homeGoing
	defer func() {
		if err := recordRetiled(r.path, landed, r.tilingOutput); err != nil {
			logger.Warn("kwinplace: retiled windows not recorded", "error", err)
		}
	}()

	for _, desktop := range r.snap.orderedDesktops() {
		// Never nil: the apply script reads lists.
		order := ApplyOrder{TilingOutput: r.tilingOutput, Desktop: desktop.ID, Moved: []string{}, Snaps: []Snap{}, KeepActive: r.keepActive}
		var members []homeGoing
		for _, member := range going {
			if member.home.ID == desktop.ID {
				members = append(members, member)
				order.Moved = append(order.Moved, member.window.InternalID)
				order.Snaps = append(order.Snaps, Snap{Window: member.window.InternalID, Tile: member.tile})
			}
		}
		if len(members) == 0 {
			continue
		}
		applyReport, err := r.flow.Apply(ctx, order)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return taken, left, ctxErr
			}
			for _, member := range members {
				left = append(left, UnplacedWindow{Worktree: member.worktree, Reason: err.Error()})
			}
			continue
		}
		for _, member := range members {
			if !landedOn(applyReport, member.window.InternalID, desktop.ID) {
				left = append(left, UnplacedWindow{Worktree: member.worktree, Reason: reasonNotLanded})
				continue
			}
			taken = append(taken, RetiledWindow{Worktree: member.worktree, Desktop: desktop.Name})
			landed = append(landed, member)
		}
	}
	return taken, left, ctx.Err()
}

// Retile puts the open windows of the hub back into free tiles of their home desktops, and moves no other window.
// No placement runs from the query of the windows until it returns, and no tiling changes.
// A window already in a tile of its home stays in it.
// The other windows homed on a desktop take its free tiles in reading order, in order-key order, while free tiles remain.
// A window stays where it is while its placement is still running, when its worktree's mode is off or cannot be read,
// when it is minimized, when it has no home that is still a desktop, or when its home has no free tile left for it.
// Windows of the hub that sit in no tile go into the first free tile of the desktop they sit on or a later one.
// The windows put on their home are recorded as last seen there; no order key changes.
// A failed apply lists its desktop's windows as not placed, naming the failure, and the other desktops are still retiled.
// An error from the screen, the lock or the first query means no window was placed on its home.
// The report comes back with the error, holding what was done before it, also when a ctx ends during the applies.
func (f Flow) Retile(ctx context.Context, req RetileRequest) (RetileReport, error) {
	run, err := f.beginTiling(ctx, req.BoltDir)
	if err != nil {
		return RetileReport{}, err
	}
	defer run.release()

	inPlace, going, unplaced := planRetile(run.snap, ReadPlaces(run.path), run.tilingOutput, req.Mode)
	report := newRetileReport(inPlace, unplaced)
	retiled, left, err := run.takeHome(ctx, going)
	report.Retiled = retiled
	report.NotPlaced = append(report.NotPlaced, left...)
	if err != nil {
		return report, err
	}

	snap := run.snap
	if len(going) > 0 {
		if snap, err = f.queryTiling(ctx, run.tilingOutput); err != nil {
			return report, err
		}
	}
	// A move that finds the script lock taken is left for the next run, as the report lists no failed move.
	for _, s := range f.seatUntiled(ctx, run.tilingOutput, snap, req) {
		report.Seated = append(report.Seated, RetiledWindow{Worktree: s.worktree, Desktop: s.to.Name})
	}
	return report, ctx.Err()
}

// landedOn reports whether the apply report shows the window id on desktop alone.
func landedOn(report ApplyReport, id, desktop string) bool {
	return slices.ContainsFunc(report.Windows, func(w AppliedWindow) bool {
		return w.InternalID == id && slices.Equal(w.Desktops, []string{desktop})
	})
}

// planRetile sorts the hub's open windows by what a retile does with them.
// It returns the windows already in a tile of their home, the windows that go into a free tile of their home,
// and the windows left where they are, with why.
func planRetile(snap Snapshot, places Places, tilingOutput string, mode func(string) (string, error)) (inPlace []RetiledWindow, going []homeGoing, unplaced []UnplacedWindow) {
	unplaced = []UnplacedWindow{}
	desktops := snap.orderedDesktops()
	byHome := map[string][]homeGoing{}
	moving := map[string]bool{}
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
		if _, tiled := zoneHolding(snap.Tiles[home], window.InternalID); tiled && sitsOn(window, home, tilingOutput) {
			inPlace = append(inPlace, RetiledWindow{Worktree: worktree, Desktop: desktop.Name})
			continue
		}
		byHome[home] = append(byHome[home], homeGoing{worktree: worktree, entry: entry, window: window, home: desktop})
		moving[window.InternalID] = true
	}

	for {
		going = nil
		var full []homeGoing
		// A window without a free tile still covers the tiles where it stands, so it stops counting as moving.
		// moving only shrinks, so the planning terminates.
		replan := false
		for _, desktop := range desktops {
			members := byHome[desktop.ID]
			slices.SortFunc(members, func(a, b homeGoing) int {
				return cmp.Or(cmp.Compare(a.entry.OrderKey, b.entry.OrderKey), cmp.Compare(a.worktree, b.worktree))
			})
			taken := map[int]bool{}
			for _, member := range members {
				id := member.window.InternalID
				tile, free := snap.firstFreeTileFor(id, desktop.ID, tilingOutput, taken, moving)
				if !free {
					full = append(full, member)
					if moving[id] {
						delete(moving, id)
						replan = true
					}
					continue
				}
				taken[tile] = true
				member.tile = tile
				going = append(going, member)
			}
		}
		if replan {
			continue
		}
		for _, member := range full {
			unplaced = append(unplaced, UnplacedWindow{Worktree: member.worktree, Reason: reasonFull})
		}
		return inPlace, going, unplaced
	}
}

// sitsOn reports whether the window is on the tiling output and on desktop alone.
func sitsOn(window Window, desktop, tilingOutput string) bool {
	return window.Output == tilingOutput && slices.Equal(window.Desktops, []string{desktop})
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

// recordRetiled records each window put on its home as last seen there, on the tiling output,
// and its home as that desktop's id, name and position now.
// An entry that has since taken a newer window is left unchanged.
func recordRetiled(path string, landed []homeGoing, tilingOutput string) error {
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
			entry.LastDesktop, entry.Output, entry.AwaitsHome = member.home.ID, tilingOutput, false
			places[member.worktree] = entry
		}
		return places
	})
}
