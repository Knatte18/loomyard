// watchwindowchild.go implements the hidden `watch-window` reed verb.
// The verb is the detached process that waits for a placed terminal window to close.
// It then builds again, through internal/kwinplace, the grid of the desktop the window left.
// That regrid also moves windows past any desktop's capacity on.
// Told --fork, it is instead the intermediate that starts that process and exits.

package reedcli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/spf13/cobra"
)

// watchWindowCmd builds the hidden `watch-window` subcommand.
// The watch always exits zero: whatever keeps the desktop from being retiled is logged.
// The intermediate exits non-zero when it cannot start the watch.
func (c *reedCLI) watchWindowCmd() *cobra.Command {
	var watch kwinplace.WindowWatch
	var fork bool

	cmd := &cobra.Command{
		Use: fmt.Sprintf("%s --%s <path> --%s <name> --%s <name> --%s <n> --%s <id>",
			kwinplace.WatchVerbName, kwinplace.ChildHubFlag, kwinplace.WatchPrimeFlag, kwinplace.ChildWorktreeFlag, kwinplace.ChildPIDFlag, kwinplace.WatchDesktopFlag),
		Short:       "wait for a placed terminal window to close, then retile the desktop it left",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			logger.SetDurableSinkDir(fabriclayout.HubLogsDir(watch.HubPath))
			if fork {
				lymPath, err := selfexec.LymBinary()
				if err == nil {
					err = kwinplace.StartWatchFromIntermediate(lymPath, watch)
				}
				if err != nil {
					logger.Warn("reed watch-window: the watch did not start", "worktree", watch.Worktree, "error", err)
					clihelp.SetExit(cmd.Context(), output.Err(cmd.OutOrStdout(),
						fmt.Sprintf("%s: %v; way forward: repair what the error names, then open the window again", kwinplace.WatchVerbName, err)))
					return nil
				}
				clihelp.SetExit(cmd.Context(), output.Ok(cmd.OutOrStdout(), map[string]any{"worktree": watch.Worktree}))
				return nil
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if err := regridAfterWindowCloses(ctx, watch); err != nil && ctx.Err() == nil {
				logger.Warn("reed watch-window: the desktop the window left was not retiled", "worktree", watch.Worktree, "error", err)
			}
			clihelp.SetExit(cmd.Context(), output.Ok(cmd.OutOrStdout(), map[string]any{"worktree": watch.Worktree}))
			return nil
		},
	}

	cmd.Flags().StringVar(&watch.HubPath, kwinplace.ChildHubFlag, "", "hub holding the window's worktree")
	cmd.Flags().StringVar(&watch.PrimeWorktree, kwinplace.WatchPrimeFlag, "", "name of the hub's prime worktree, whose desktop config is read")
	cmd.Flags().StringVar(&watch.Worktree, kwinplace.ChildWorktreeFlag, "", "name of the window's worktree")
	cmd.Flags().IntVar(&watch.PID, kwinplace.ChildPIDFlag, 0, "process id of the window")
	cmd.Flags().StringVar(&watch.Desktop, kwinplace.WatchDesktopFlag, "", "id of the desktop the window was placed on")
	cmd.Flags().BoolVar(&fork, kwinplace.WatchForkFlag, false, "start the watch detached and exit, as its intermediate")
	for _, name := range []string{kwinplace.ChildHubFlag, kwinplace.WatchPrimeFlag, kwinplace.ChildWorktreeFlag, kwinplace.ChildPIDFlag, kwinplace.WatchDesktopFlag} {
		// MarkFlagRequired fails only for a flag the command does not declare.
		if err := cmd.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}

	return cmd
}

// regridAfterWindowCloses waits for the window of watch to close.
// It then retiles the desktop the window left, under the desktop config of the hub's prime worktree.
// That retile first moves the windows past any desktop's capacity on.
func regridAfterWindowCloses(ctx context.Context, watch kwinplace.WindowWatch) error {
	prime, err := lymcwd.NamedWorktree(watch.HubPath, watch.PrimeWorktree)
	if err != nil {
		return fmt.Errorf("resolve the prime's worktree: %w", err)
	}
	flow, request, err := retileFlow(prime)
	if err != nil {
		return err
	}
	return flow.RegridAfterClose(ctx, request, watch.Worktree, watch.PID, watch.Desktop)
}
