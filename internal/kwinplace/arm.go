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

// ArmDesktop plans the desktop the window of req opens on, before the window is launched.
// It then loads the script that puts the window there as KWin adds it, before its first frame shows.
// req.PID is 0, since no window process runs yet; the script finds the window by its title.
// It returns the plugin name the script is loaded under, which the placement unloads should the script outlive its use.
// It returns "" when no script is loaded:
// the mode is off, the planned desktop is the current one, or the window counts from a parent whose place is not known.
// Such a window, and one whose arming fails, is placed once it shows.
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
		return "", err
	}
	if !snap.PerDesktopTiling {
		return "", errors.New("kwinplace: window placement is unsupported: KWin does not tile each desktop on its own")
	}
	places := ReadPlaces(PlacesPath(req.BoltDir))
	anchor, anchorFrom := snap.CurrentDesktop, "the current desktop"
	run := flowRun{req: req}
	if run.needsAnchor(snap, places) {
		parentDesktop, known := Anchor(snap, places, req.Parent)
		if !known || !snap.hasDesktop(parentDesktop) {
			logger.Info("kwinplace: the window's desktop is planned once it shows, as its parent's place is not known yet",
				"worktree", req.Worktree, "parent", req.Parent)
			return "", nil
		}
		anchor, anchorFrom = parentDesktop, "the parent's place"
	}
	plan := Plan(PlanInput{
		Snapshot:     snap,
		Places:       places,
		Mode:         req.Mode,
		TilingOutput: tilingOutput,
		Worktree:     req.Worktree,
		Prime:        req.Prime,
		Anchor:       anchor,
	})
	if plan.Target == "" {
		return "", fmt.Errorf("kwinplace: no desktop planned before the launch: %s", plan.Warning)
	}
	logger.Info("kwinplace: planned the window's desktop before its launch",
		"worktree", req.Worktree, "mode", req.Mode, "mode_from", req.ModeFrom, "anchor_from", anchorFrom,
		"target", snap.desktopLabel(plan.Target), "reason", plan.Reason)
	if plan.Target == snap.CurrentDesktop {
		return "", nil
	}
	return f.Arm(ctx, tilingOutput, plan.Target, req.Title, armScriptLockWait)
}
