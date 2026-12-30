// retile.go implements the `retile` reed verb.
// It puts a hub's open terminal windows back into tiles of their home desktops, or into tiles of one named desktop.
// The hub is the one holding the cwd.

package reedcli

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/desktophook"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// retileVerbName is the name the retile verb is called by.
const retileVerbName = "retile"

// retileToFlag names the flag that gathers the windows on one desktop.
const retileToFlag = "to"

// retileWindowMode returns the lookup, by worktree name, of the window placement mode in force in prime's hub.
// primeName is the prime worktree's name, and machineMode is the machine's own mode.
func retileWindowMode(prime *lymcwd.Location, primeName, machineMode string) func(string) (string, error) {
	return func(worktree string) (string, error) {
		mode, _, err := windowPlacementMode(prime, retileSlug(worktree, primeName), machineMode)
		return mode, err
	}
}

// retileSlug returns the slug that names the worktree called worktree to the settings chain.
// The worktree called primeName is the prime's, which the empty slug names.
func retileSlug(worktree, primeName string) string {
	if worktree == primeName {
		return ""
	}
	return worktree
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
		BoltDir: fabriclayout.BoltDir(location.HubPath),
		Mode:    retileWindowMode(prime, primeName, desktop.WindowPlacement),
	}, nil
}

// retileCall runs one kind of retile of a hub's windows.
type retileCall func(flow kwinplace.Flow, ctx context.Context, request kwinplace.RetileRequest) (kwinplace.RetileReport, error)

// retileHubWindows runs retile on the open windows of the hub holding location, under the desktop config of its worktree.
func retileHubWindows(ctx context.Context, location *lymcwd.Location, retile retileCall) (kwinplace.RetileReport, error) {
	flow, request, err := retileFlow(location)
	if err != nil {
		return kwinplace.RetileReport{}, err
	}
	return retile(flow, ctx, request)
}

// retileCmd builds the `retile` subcommand.
func (c *reedCLI) retileCmd() *cobra.Command {
	var to string

	cmd := &cobra.Command{
		Use:         retileVerbName,
		Short:       "put the hub's terminal windows back into tiles of their home desktops",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to tidy the hub's terminal windows after they have drifted from their places.

retile puts each open terminal window of this hub that window placement
remembers into a free tile of its home desktop. It changes no tiling and
moves no other window. A window in a tile of its home stays. One that is
minimized, still being placed, or whose worktree has window placement off
is left alone. Last, each window left in no tile goes into the first free
tile of the desktop it is on or a later one.

A window moved by hand into a tile of another desktop has that desktop as
its home within a few minutes. One that a full home passed on to a later
desktop goes home by itself within minutes of a tile being free there,
unless it holds the focus or is on another screen.

--to <desktop name> gathers the windows instead: each one, the prime's
included, goes into a free tile of that desktop, which becomes its home.
One that finds no free tile there gets that home too, but stays where it
is. An unknown name is refused with the names there are. A new window
still counts from its parent orch's window by
` + configengine.KeyName(desktophook.ConfigSpec().Name, desktophook.WindowPlacementKey) + ` or ` + configengine.KeyName(dobbyengine.ConfigSpec().Name, dobbyengine.WindowPlacementKey) + `, so with "next" new
windows open on the desktop after the one named.

The envelope lists the windows "retiled", "in_place", "not_placed" with the
reason for each, and "seated", the untiled ones put into a free tile. It
runs only from a terminal of the KDE Plasma 6 Wayland session the windows
are on.

Example:
  lym reed retile
  lym reed retile --to B3`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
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
			retile := kwinplace.Flow.Retile
			// An empty name is refused as any unknown one, so the flag's presence decides.
			if cmd.Flags().Changed(retileToFlag) {
				retile = func(flow kwinplace.Flow, ctx context.Context, request kwinplace.RetileRequest) (kwinplace.RetileReport, error) {
					return flow.RetileTo(ctx, request, to)
				}
			}
			report, err := retileHubWindows(ctx, location, retile)
			fields := map[string]any{
				"seated":     report.Seated,
				"retiled":    report.Retiled,
				"in_place":   report.InPlace,
				"not_placed": report.NotPlaced,
			}
			if err != nil {
				// A retile cut short has moved windows, so its error envelope keeps the lists.
				if len(report.Seated)+len(report.Retiled)+len(report.InPlace)+len(report.NotPlaced) == 0 {
					fields = nil
				}
				clihelp.SetExit(ctx, output.ErrFields(out, fmt.Sprintf("%s: %v", retileVerbName, err), fields))
				return nil
			}
			clihelp.SetExit(ctx, output.Ok(out, fields))
			return nil
		},
	}

	cmd.Flags().StringVar(&to, retileToFlag, "", "gather the windows on the desktop of this name, which becomes their home")

	return cmd
}
