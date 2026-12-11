// homeread.go records a hub window the operator moved into a tile of another desktop as homed there.

package kwinplace

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/logger"
)

// HomeReadRequest is a hub whose open windows are read for the desktops they now stand on.
type HomeReadRequest struct {
	// BoltDir is the hub's Bolt checkout, under which the remembered places are kept.
	BoltDir string
	// Mode returns the window placement mode in force for the window of a worktree: off, same or next.
	Mode func(worktree string) (string, error)
	// Clients returns the process ids of the terminal clients attached to the session of a worktree.
	Clients func(worktree string) ([]int, error)
}

// RehomedWindow is a window of the hub that a read found in a tile of another desktop than its home.
type RehomedWindow struct {
	Worktree string
	// Desktop is the name of the desktop it is now homed on.
	Desktop string
}

// movedWindow is a remembered window that stands in a tile of a desktop its entry does not record it on.
type movedWindow struct {
	worktree string
	// pid is the window process the entry named when it was read.
	pid    int
	window Window
	to     Desktop
}

// RecordMovedHomes records each open window of the hub that was moved into a tile of another desktop as homed there.
// The next placement or retile then puts it back where it stands now.
// It moves no window, and it holds the placement lock throughout, so no placement runs between its query and its write.
// It queries nothing when no placed window's worktree has a mode that places, and queried reports whether it did.
// A window is found through the process trees of its session's terminal clients, never by its title alone.
// While the window its entry names is open, no other window is taken for it.
// A window keeps its home while its placement runs or it is minimized.
// It keeps it too while its worktree's mode is off or cannot be read.
// So does a window that sits on several desktops or on all, on another screen than the tiling one, or in no tile.
// So does one that stands where it was last placed or seen, as one put past its full home does.
// A window seen back on its home, in a tile or not, is recorded as last seen there.
// The windows sitting on a desktop that took one are ordered as they stand there.
// The write is one locked update of the places file.
// An entry that has since taken a newer window is left unchanged.
// It returns the windows it homed anew.
func (f Flow) RecordMovedHomes(ctx context.Context, req HomeReadRequest) (rehomed []RehomedWindow, queried bool, err error) {
	path := PlacesPath(req.BoltDir)
	remembered := ReadPlaces(path)
	if !slices.ContainsFunc(slices.Collect(maps.Keys(remembered)), func(worktree string) bool {
		return remembered[worktree].Settled() && modePlaces(req.Mode, worktree)
	}) {
		return nil, false, nil
	}
	tilingOutput, err := f.ReadTilingOutput(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("kwinplace: read the tiling screen: %w", err)
	}
	release, err := f.lockPlacements(ctx)
	if err != nil {
		return nil, false, err
	}
	defer release()

	snap, _, err := f.Query(ctx, tilingOutput, f.now(), defaultScriptLockWait)
	if err != nil {
		return nil, false, err
	}
	moved := planMovedWindows(snap, ReadPlaces(path), tilingOutput, req, f.parentPID)
	if len(moved) == 0 {
		return nil, true, nil
	}
	err = writePlaces(path, func(places Places) Places {
		rehomed = nil
		found := map[string]Window{}
		takers := map[string]bool{}
		for _, m := range moved {
			entry, remembers := places[m.worktree]
			if !remembers || entry.PID != m.pid || !entry.Settled() {
				continue
			}
			if snap.homeOf(entry) != m.to.ID {
				rehome(places, &entry, m.to.ID, snap.Desktops)
				entry.Output = tilingOutput
				found[m.worktree], takers[m.to.ID] = m.window, true
				rehomed = append(rehomed, RehomedWindow{Worktree: m.worktree, Desktop: m.to.Name})
			}
			entry.LastDesktop = m.to.ID
			places[m.worktree] = entry
		}
		for desktop := range takers {
			renumber(places, desktop, sittingOn(snap, places, desktop, found))
		}
		return places
	})
	if err != nil {
		return nil, true, err
	}
	return rehomed, true, nil
}

// modePlaces reports whether the worktree's mode can be read and is one that places its window.
func modePlaces(mode func(string) (string, error), worktree string) bool {
	inForce, err := mode(worktree)
	return err == nil && inForce != beamsetting.WindowPlacementOff
}

// planMovedWindows returns the remembered windows whose desktop is to be recorded.
// Such a window stands in a tile of a desktop it was not last recorded on.
// A window back on its home counts in a tile or not, and one with no home among the desktops counts wherever it is tiled.
// They come in worktree order.
// parentOf returns the parent process of a process, and false when it is not known.
func planMovedWindows(snap Snapshot, places Places, tilingOutput string, req HomeReadRequest, parentOf func(pid int) (int, bool)) []movedWindow {
	var moved []movedWindow
	for _, worktree := range slices.Sorted(maps.Keys(places)) {
		entry := places[worktree]
		if !entry.Settled() {
			continue
		}
		clients, err := req.Clients(worktree)
		if err != nil {
			logger.Debug("kwinplace: the session's terminal clients were not listed, so its window keeps its home", "worktree", worktree, "error", err)
			continue
		}
		window, found := sessionWindow(snap, clients, entry, parentOf)
		desktop := desktopOf(window)
		if !found || window.Minimized || window.Output != tilingOutput || desktop == "" {
			continue
		}
		home := snap.homeOf(entry)
		if desktop == entry.LastDesktop && home != "" {
			continue
		}
		to := slices.IndexFunc(snap.Desktops, func(d Desktop) bool { return d.ID == desktop })
		if _, tiled := zoneHolding(snap.Tiles[desktop], window.InternalID); to < 0 || !tiled && desktop != home {
			continue
		}
		// The mode may be read from the worktree's settings on disk, so it is asked last.
		if !modePlaces(req.Mode, worktree) {
			continue
		}
		moved = append(moved, movedWindow{worktree: worktree, pid: entry.PID, window: window, to: snap.Desktops[to]})
	}
	return moved
}

// sessionWindow returns the window that shows a session whose terminal clients are clients.
// A client's window is the one KWin reports for the nearest process up its ancestor chain, the client itself included.
// The window of entry's process is taken when it is the only window of some client's process.
// Otherwise none is found while the window entry names is open, since a retile would move that window.
// Once it is closed, the first client, in the order given, whose chain reaches a process with windows decides.
// A deciding process with several windows finds none, since which of them shows the session is not known.
func sessionWindow(snap Snapshot, clients []int, entry Entry, parentOf func(pid int) (int, bool)) (Window, bool) {
	var first []Window
	for _, client := range clients {
		_, windows := windowsUpFrom(snap, client, parentOf)
		if len(windows) == 1 && windows[0].PID == entry.PID {
			return windows[0], true
		}
		if len(first) == 0 {
			first = windows
		}
	}
	if _, open := windowIn(snap, entry.PID, entry.Title); open || len(first) != 1 {
		return Window{}, false
	}
	return first[0], true
}

// sittingOn returns the worktrees whose placed windows sit on desktop and are homed there, in the order they stand.
// found holds the windows already known for their worktrees; any other worktree's window is the one its entry names.
// A minimized window is left out, so it keeps its position as an absent one does.
func sittingOn(snap Snapshot, places Places, desktop string, found map[string]Window) []string {
	var windows []Window
	owner := map[string]string{}
	for worktree, entry := range places {
		if !entry.Settled() || entry.Home != desktop {
			continue
		}
		window, open := found[worktree]
		if !open {
			window, open = windowIn(snap, entry.PID, entry.Title)
		}
		if !open || window.Minimized || desktopOf(window) != desktop {
			continue
		}
		windows = append(windows, window)
		owner[window.InternalID] = worktree
	}
	var sitting []string
	for _, id := range CurrentOrder(snap.Tiles[desktop], windows) {
		sitting = append(sitting, owner[id])
	}
	return sitting
}
