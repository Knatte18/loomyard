// homereturn.go takes windows that a full home passed on back to that home once it has a free tile.

package kwinplace

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
)

// ReturnToFreedHomes puts each open window of the hub that awaits its home into a free tile there.
// It moves no other window, and it returns the windows it moved.
// It asks KWin nothing while no window awaits its home.
// A window stays where it is, still awaiting its home, while that home is full.
// So does one that is minimized, that holds the focus, or whose worktree's mode is off or cannot be read.
// So does one that is no longer on the desktop it was last placed or seen on, since it was moved by hand.
// So does one on another screen than the tiling one.
// A move that fails to run comes back as an error, with the windows that were moved.
func (f Flow) ReturnToFreedHomes(ctx context.Context, req RetileRequest) ([]RetiledWindow, error) {
	if !anyAwaitsHome(ReadPlaces(PlacesPath(req.BoltDir)), req.Mode) {
		return nil, nil
	}
	run, err := f.beginTiling(ctx, req.BoltDir)
	if err != nil {
		return nil, err
	}
	defer run.release()
	run.keepActive = true

	_, going, _ := planRetile(run.snap, awaitingHome(run.snap, ReadPlaces(run.path), run.tilingOutput), run.tilingOutput, req.Mode)
	returned, left, err := run.takeHome(ctx, going)
	for _, window := range left {
		logger.Debug("kwinplace: a window was not taken back to its home; it is tried again later", "worktree", window.Worktree, "reason", window.Reason)
		// Any other reason is a failed apply.
		if window.Reason != reasonNotLanded && err == nil {
			err = fmt.Errorf("kwinplace: take the window of %s back to its home: %s", window.Worktree, window.Reason)
		}
	}
	return returned, err
}

// anyAwaitsHome reports whether a settled window whose worktree's mode places it awaits its home.
func anyAwaitsHome(places Places, mode func(worktree string) (string, error)) bool {
	for worktree, entry := range places {
		if entry.AwaitsHome && entry.Settled() && modePlaces(mode, worktree) {
			return true
		}
	}
	return false
}

// awaitingHome returns the entries whose open windows await their home on the desktop they were last placed or seen on.
// A window on another screen than tilingOutput is left out.
func awaitingHome(snap Snapshot, places Places, tilingOutput string) Places {
	awaiting := Places{}
	for worktree, entry := range places {
		window, open := windowIn(snap, entry.PID, entry.Title)
		desktop := desktopOf(window)
		if entry.AwaitsHome && open && window.Output == tilingOutput && desktop != "" && desktop == entry.LastDesktop && desktop != snap.homeOf(entry) {
			awaiting[worktree] = entry
		}
	}
	return awaiting
}
