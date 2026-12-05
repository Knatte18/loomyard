// arm.go plans, before a window is launched, the desktop it opens on, and has KWin put it there as it adds the window.

package kwinplace

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/logger"
)

// armScriptLockWait bounds each wait for the script lock before a launch, which holds the window back while it lasts.
const armScriptLockWait = 5 * time.Second

// The bounds of the wait before a launch for the parent window's place, which holds the window back while it lasts.
// A parent with no entry in the places file is waited for only briefly, since a parent never placed never gets one.
const (
	armParentWait       = 3 * time.Second
	armParentAbsentWait = time.Second
)

// armRequeryWait bounds the wait for the script lock of the query that follows the parent wait.
// The plan can do without that query's snapshot, so it never holds the launch back for long.
const armRequeryWait = time.Second

// ArmDesktop plans the desktop the window of req opens on, before the window is launched.
// It then loads the script that puts the window there as KWin adds it, before its first frame shows.
// req.PID is 0, since no window process runs yet; the script finds the window by its title.
// It returns the plugin name the script is loaded under, which the placement unloads should the script outlive its use.
// It returns "" when no script is loaded: the mode is off, or the planned desktop is the current one.
// A window that counts from its parent waits briefly for the parent's place.
// When that place is still not known, the window counts from the stand-in anchor the placement would fall back to.
// A window whose arming fails is placed once it shows, and the error says why.
// The plan takes no placement lock, so a placement that ends meanwhile may make it stale.
// The placement that follows the launch plans again under that lock and moves the window should the desktop differ.
func (f Flow) ArmDesktop(ctx context.Context, req Request) (string, error) {
	if req.Mode == beamsetting.WindowPlacementOff {
		logger.Info("kwinplace: no desktop planned before the window's launch, as the mode is off",
			"worktree", req.Worktree, "mode_from", req.ModeFrom)
		return "", nil
	}
	tilingOutput, err := f.ReadTilingOutput(ctx)
	if err != nil {
		return "", fmt.Errorf("kwinplace: read the tiling screen: %w", err)
	}
	snap, _, err := f.Query(ctx, tilingOutput, f.now(), armScriptLockWait)
	if err != nil {
		return "", fmt.Errorf("kwinplace: query KWin before the launch: %w", err)
	}
	if !snap.PerDesktopTiling {
		return "", errors.New("kwinplace: window placement is unsupported: KWin does not tile each desktop on its own")
	}
	placesPath := PlacesPath(req.BoltDir)
	places := ReadPlaces(placesPath)
	anchor, anchorFrom, counted, fallback := snap.CurrentDesktop, "the current desktop", false, false
	run := flowRun{req: req}
	if run.needsAnchor(snap, places) {
		parentDesktop, known := Anchor(snap, places, req.Parent)
		if !known {
			snap, places, err = f.awaitParentBeforeLaunch(ctx, req, placesPath, tilingOutput, snap)
			if err != nil {
				return "", err
			}
			parentDesktop, known = Anchor(snap, places, req.Parent)
		}
		if known && snap.hasDesktop(parentDesktop) {
			anchor, anchorFrom = parentDesktop, "the parent's place"
		} else {
			standIn := StandInAnchor(snap, places, req.Parent, req.ParentTitle, req.homeIsCounted)
			anchor, anchorFrom, counted, fallback = standIn.Desktop, standIn.From, standIn.Counted, true
		}
	}
	plan := Plan(PlanInput{
		Snapshot:       snap,
		Places:         places,
		Mode:           req.Mode,
		TilingOutput:   tilingOutput,
		Worktree:       req.Worktree,
		Prime:          req.Prime,
		Anchor:         anchor,
		AnchorCounted:  counted,
		AnchorFallback: fallback,
	})
	if plan.Target == "" {
		return "", fmt.Errorf("kwinplace: no desktop planned before the launch: %s", plan.Warning)
	}
	logger.Info("kwinplace: planned the window's desktop before its launch",
		"worktree", req.Worktree, "mode", req.Mode, "mode_from", req.ModeFrom,
		"anchor", snap.desktopLabel(anchor), "anchor_from", anchorFrom,
		"target", snap.desktopLabel(plan.Target), "reason", plan.Reason)
	if plan.Target == snap.CurrentDesktop {
		return "", nil
	}
	return f.Arm(ctx, tilingOutput, plan.Target, req.Title, armScriptLockWait)
}

// awaitParentBeforeLaunch waits, within the bounds a launch is held back for, until the parent's place is settled.
// The wait ends early enough that the query after it and the arm that follows still fit the time ctx has left.
// It returns the snapshot and places the plan reads next.
// KWin is queried again once the wait has ended, whether the place settled or the wait gave up.
// The parent's window may have shown or moved meanwhile.
// A query that fails while ctx lasts leaves the snapshot from before the wait.
// A wait that gives up, or that no time is left for, logs why, and the window then counts from a stand-in.
func (f Flow) awaitParentBeforeLaunch(ctx context.Context, req Request, placesPath, tilingOutput string, snap Snapshot) (Snapshot, Places, error) {
	const giveUpLog = "kwinplace: the parent window's place is not known before the launch, so the window counts from a stand-in"
	deadline := f.now().Add(armParentWait)
	if limit, bounded := ctx.Deadline(); bounded {
		if room := limit.Add(-armRequeryWait - armScriptLockWait); room.Before(deadline) {
			deadline = room
		}
	}
	if !deadline.After(f.now()) {
		logger.Info(giveUpLog, "worktree", req.Worktree, "parent", req.Parent, "reason", "too little time is left to wait for it")
		return snap, ReadPlaces(placesPath), nil
	}

	waiter := f
	waiter.parentWait, waiter.parentAbsentWait = deadline.Sub(f.now()), armParentAbsentWait
	if err := waiter.awaitParent(ctx, placesPath, req.Parent, deadline); err != nil {
		if ctx.Err() != nil {
			return Snapshot{}, nil, fmt.Errorf("kwinplace: wait for the parent window's place before the launch: %w", err)
		}
		logger.Info(giveUpLog, "worktree", req.Worktree, "parent", req.Parent, "reason", err)
	}
	fresh, _, err := f.Query(ctx, tilingOutput, f.now(), armRequeryWait)
	if err != nil {
		if ctx.Err() != nil {
			return Snapshot{}, nil, fmt.Errorf("kwinplace: query KWin again after the wait for the parent's place: %w", err)
		}
		logger.Warn("kwinplace: KWin not queried again after the wait for the parent's place, so the plan reads the earlier snapshot",
			"worktree", req.Worktree, "parent", req.Parent, "error", err)
		return snap, ReadPlaces(placesPath), nil
	}
	return fresh, ReadPlaces(placesPath), nil
}
