// arm.go plans, before a window is launched, the desktop it opens on.
// KWin then puts it there as it adds the window, and keeps the focus where it was.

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
// The script also hands the focus back to the window that held it, so the new window opens in the background.
// It is loaded for every window, one with no planned desktop included, which it then leaves where it opens.
// No desktop is planned under the off mode.
// Nor is one planned for a window that counts from its parent orch's window while that window is not found.
// req.PID is 0, since no window process runs yet; the script finds the window by its title.
// It returns the plugin name the script is loaded under, "" when no script was loaded.
// The placement unloads that script should it outlive its use.
// A plan that fails is returned joined with any failure of the load, and the window is then placed once it shows.
// The plan takes no placement lock, so a placement that ends meanwhile may make it stale.
// The placement that follows the launch plans again under that lock and moves the window should the desktop differ.
func (f Flow) ArmDesktop(ctx context.Context, req Request) (string, error) {
	tilingOutput, desktop, planErr := f.planBeforeLaunch(ctx, req)
	plugin, err := f.Arm(ctx, tilingOutput, desktop, req.Title, armScriptLockWait)
	return plugin, errors.Join(planErr, err)
}

// planBeforeLaunch returns the tiling output and the desktop the window of req is to open on.
// Both are "" when no desktop is planned.
func (f Flow) planBeforeLaunch(ctx context.Context, req Request) (tilingOutput, desktop string, err error) {
	if req.Mode == beamsetting.WindowPlacementOff {
		logger.Info("kwinplace: no desktop planned before the window's launch, as the mode is off",
			"worktree", req.Worktree, "mode_from", req.ModeFrom)
		return "", "", nil
	}
	tilingOutput, err = f.ReadTilingOutput(ctx)
	if err != nil {
		return "", "", fmt.Errorf("kwinplace: read the tiling screen: %w", err)
	}
	snap, _, err := f.Query(ctx, tilingOutput, f.now(), armScriptLockWait)
	if err != nil {
		return "", "", fmt.Errorf("kwinplace: query KWin before the launch: %w", err)
	}
	if !snap.PerDesktopTiling {
		return "", "", errors.New("kwinplace: window placement is unsupported: KWin does not tile each desktop on its own")
	}
	places := ReadPlaces(PlacesPath(req.BoltDir))
	anchor, anchorFrom := snap.CurrentDesktop, "the current desktop"
	run := flowRun{req: req}
	if run.needsAnchor(snap, places) {
		orch, why := f.orchAnchor(req, snap)
		if orch == "" {
			logger.Info("kwinplace: no desktop planned before the window's launch, so it opens where KWin puts it",
				"worktree", req.Worktree, "mode", req.Mode, "mode_from", req.ModeFrom, "parent", req.Parent, "reason", why)
			return "", "", nil
		}
		anchor, anchorFrom = orch, "the parent orch's window"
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
		return "", "", fmt.Errorf("kwinplace: no desktop planned before the launch: %s", plan.Warning)
	}
	logger.Info("kwinplace: planned the window's desktop before its launch",
		"worktree", req.Worktree, "mode", req.Mode, "mode_from", req.ModeFrom,
		"anchor", snap.desktopLabel(anchor), "anchor_from", anchorFrom,
		"target", snap.desktopLabel(plan.Target), "reason", plan.Reason)
	return tilingOutput, plan.Target, nil
}
