// `arm.go` plans, before a window is launched, the desktop it opens on.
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
// It loads a script that places the window on that desktop before the window first shows.
// The focus stays on the window that held it.
// The script is loaded for every window.
// A window with no planned desktop is left where it opens.
// No desktop is planned under the off mode.
// Nor is one planned for a window that counts from its parent orch's window while that window is not found.
// The window is identified by its title, since no window process runs yet.
// It returns the name of the plugin the script is loaded under, or "" when no script was loaded.
// The error joins the planning error and the loading error, and is nil when both succeed.
// The plan takes no placement lock, so it may be stale by the time the window is launched.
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
