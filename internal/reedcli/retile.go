// retile.go implements the `retile` reed verb.
// It puts a hub's open terminal windows back on their home desktops and tiling zones through internal/kwinplace.
// The hub is the one holding the cwd.

package reedcli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/desktophook"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/spf13/cobra"
)

// retileVerbName is the name the retile verb is called by.
const retileVerbName = "retile"

// retileWindowMode returns the lookup, by worktree name, of the window placement mode in force in prime's hub.
// primeName is the prime worktree's name, and machineMode is the machine's own mode.
func retileWindowMode(prime *lymcwd.Location, primeName, machineMode string) func(string) (string, error) {
	return func(worktree string) (string, error) {
		// An empty slug names the prime to the settings chain.
		slug := worktree
		if worktree == primeName {
			slug = ""
		}
		return windowPlacementMode(prime, slug, machineMode)
	}
}

// otherHubBoltDirs returns the Bolt checkouts of the machine's live hubs other than the one at hubPath.
// It reads the machine record of hubs in the per-user state directory.
// A record that cannot be found or read is logged and lists none, so the hub's own windows still count.
func otherHubBoltDirs(hubPath string) []string {
	registryDir, err := standalonestate.UserStateDir()
	if err != nil {
		logger.Warn("reed: the machine record of hubs is not found; other hubs' windows take no zone", "error", err)
		return nil
	}
	return otherHubBoltDirsIn(registryDir, hubPath)
}

// otherHubBoltDirsIn returns the Bolt checkouts of the live hubs of the machine record in registryDir.
// It leaves out the hub at hubPath.
// A record that cannot be read is logged and lists none.
func otherHubBoltDirsIn(registryDir, hubPath string) []string {
	records, err := hubregistry.Open(registryDir)
	if err != nil {
		logger.Warn("reed: the records of hubs cannot be opened; other hubs' windows take no zone", "error", err)
		return nil
	}
	entries, err := records.Live()
	if err != nil {
		logger.Warn("reed: the machine record of hubs is unreadable; other hubs' windows take no zone", "error", err)
		return nil
	}
	var boltDirs []string
	for _, entry := range entries {
		if filepath.Clean(entry.HubPath) != filepath.Clean(hubPath) {
			boltDirs = append(boltDirs, fabriclayout.BoltDir(entry.HubPath))
		}
	}
	return boltDirs
}

// retileFlow returns the flow and the request that retile the hub holding location.
// Both follow the desktop config of the worktree at location.
func retileFlow(location *lymcwd.Location) (kwinplace.Flow, kwinplace.RetileRequest, error) {
	dirs := fabricengine.ConfigDirs(location)
	if dirs.Board == "" {
		return kwinplace.Flow{}, kwinplace.RetileRequest{}, errors.New("the working directory belongs to no hub; way forward: run it from a worktree of the hub whose windows are to be retiled")
	}
	// Every window a placement recorded is a Konsole window, so the session alone is checked.
	if err := kwinplace.ThisSession().PreLaunch(true); err != nil {
		return kwinplace.Flow{}, kwinplace.RetileRequest{}, fmt.Errorf("this session cannot move windows: %w; way forward: run it from a terminal of the KDE Plasma 6 Wayland session the windows are on", err)
	}
	// The load's refusals of a desktop key name the command that sets it.
	desktop, err := desktophook.LoadConfig(dirs)
	if err != nil {
		return kwinplace.Flow{}, kwinplace.RetileRequest{}, fmt.Errorf("load the desktop config: %w", err)
	}
	primeName, err := fabricengine.PrimeName(location)
	if err != nil {
		return kwinplace.Flow{}, kwinplace.RetileRequest{}, fmt.Errorf("resolve the prime; way forward: repair the hub's worktrees, then retile again: %w", err)
	}
	prime, err := lymcwd.NamedWorktree(location.HubPath, primeName)
	if err != nil {
		return kwinplace.Flow{}, kwinplace.RetileRequest{}, fmt.Errorf("resolve the prime's worktree; way forward: repair it, then retile again: %w", err)
	}
	runner, err := kwinplace.NewRunner()
	if err != nil {
		return kwinplace.Flow{}, kwinplace.RetileRequest{}, err
	}
	return kwinplace.NewFlow(runner, nil), kwinplace.RetileRequest{
		BoltDir:       fabriclayout.BoltDir(location.HubPath),
		OtherBoltDirs: otherHubBoltDirs(location.HubPath),
		MinTileWidth:  desktop.Tiling.MinTileWidth,
		MinTileHeight: desktop.Tiling.MinTileHeight,
		Mode:          retileWindowMode(prime, primeName, desktop.WindowPlacement),
	}, nil
}

// retileHubWindows retiles the open windows of the hub holding location, under the desktop config of its worktree.
func retileHubWindows(ctx context.Context, location *lymcwd.Location) (kwinplace.RetileReport, error) {
	flow, request, err := retileFlow(location)
	if err != nil {
		return kwinplace.RetileReport{}, err
	}
	return flow.Retile(ctx, request)
}

// retileCmd builds the `retile` subcommand.
func (c *reedCLI) retileCmd() *cobra.Command {
	return &cobra.Command{
		Use:         retileVerbName,
		Short:       "put the hub's terminal windows back on their home desktops and tiling zones",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `retile puts every open terminal window of this hub that window placement
remembers back on its home desktop, tiled in its zone, and returns once
KWin has been told. It takes the lock window placement takes, so it waits
for a placement that is under way, and no window opens into the grid it
builds. A desktop holding more of these windows than its grid takes first
gives this hub's windows past that number to later desktops with room,
creating desktops when none has; they keep their homes. A window whose
placement runs or whose mode is off or cannot be read, another hub's
window, and a window the retile is taking home are not moved so.
Each home desktop's grid holds the hub's windows homed there in
their remembered order, then the other windows there that this hub or
another hub on the machine placed, as they stand, one zone each, spread
over the fewest rows; a window that belongs to no hub takes no zone and
is never moved off its desktop. A desktop whose
grid already stands so is left untouched. A home is found by its
desktop's name, or else its position, once its desktop's id is gone.

A window is not taken home while its placement still runs, when window
placement is off for its worktree, when it is minimized, when it has no
home desktop or its home is no longer a desktop, and when its home has no
zone left for it; it stays where it is unless its desktop is over
capacity. A window moved by hand to another desktop takes that
desktop as its home once another window is placed, and retile then leaves
it there.

The envelope lists the windows "retiled", the windows "in_place" and the
windows "not_placed" with the reason for each, and under "overflowed" the
windows moved off a desktop over its capacity. It runs only from a
terminal of the KDE Plasma 6 Wayland session the windows are on.

Example:
  lym reed retile`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if clihelp.ShouldAbort(ctx) {
				return nil
			}
			out := cmd.OutOrStdout()

			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			report, err := retileHubWindows(ctx, location)
			fields := map[string]any{
				"overflowed": report.Overflowed,
				"retiled":    report.Retiled,
				"in_place":   report.InPlace,
				"not_placed": report.NotPlaced,
			}
			if err != nil {
				// A retile cut short has moved windows, so its error envelope keeps the lists.
				if len(report.Overflowed)+len(report.Retiled)+len(report.InPlace)+len(report.NotPlaced) == 0 {
					fields = nil
				}
				clihelp.SetExit(ctx, output.ErrFields(out, fmt.Sprintf("%s: %v", retileVerbName, err), fields))
				return nil
			}
			clihelp.SetExit(ctx, output.Ok(out, fields))
			return nil
		},
	}
}
