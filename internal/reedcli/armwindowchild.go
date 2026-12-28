// armwindowchild.go implements the hidden `arm-window` reed verb.
// The verb plans, before a terminal window is launched, the desktop the window opens on,
// and its envelope names the plugin of the KWin script that puts the window there as KWin adds it.

package reedcli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// armWindowCmd builds the hidden `arm-window` subcommand.
// It always exits zero: whatever keeps the desktop from being planned is logged, and the envelope names no script.
func (c *reedCLI) armWindowCmd() *cobra.Command {
	var window handedWindow

	cmd := &cobra.Command{
		Use: fmt.Sprintf("%s --%s <path> --%s <name> --%s <title>",
			kwinplace.ArmVerbName, kwinplace.ChildHubFlag, kwinplace.ChildWorktreeFlag, kwinplace.ChildTitleFlag),
		Short:       "plan a terminal window's desktop before its launch, so it opens there",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `Can be used to have a new terminal window appear on the right desktop, with no jump after it opens.
It succeeds even when it set no desktop, and then names no script.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			armed := armHandedWindow(ctx, window)
			clihelp.SetExit(cmd.Context(), output.Ok(cmd.OutOrStdout(), map[string]any{"worktree": window.worktree, kwinplace.ArmedField: armed}))
			return nil
		},
	}

	cmd.Flags().StringVar(&window.hubPath, kwinplace.ChildHubFlag, "", "hub holding the window's worktree")
	cmd.Flags().StringVar(&window.worktree, kwinplace.ChildWorktreeFlag, "", "name of the window's worktree")
	cmd.Flags().StringVar(&window.title, kwinplace.ChildTitleFlag, "", "title the window opens with")
	cmd.Flags().BoolVar(&window.prime, kwinplace.ChildPrimeFlag, false, "the window is the prime worktree's own")
	for _, name := range []string{kwinplace.ChildHubFlag, kwinplace.ChildWorktreeFlag, kwinplace.ChildTitleFlag} {
		// MarkFlagRequired fails only for a flag the command does not declare.
		if err := cmd.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}

	return cmd
}

// armHandedWindow plans the desktop of the window about to be launched and loads the script that puts it there.
// It returns that script's plugin name, "" when none was loaded.
// Its trace goes among the logs of the window's worktree, else among the hub's.
func armHandedWindow(ctx context.Context, window handedWindow) string {
	location, err := lymcwd.NamedWorktree(window.hubPath, window.worktree)
	if err != nil {
		logger.SetDurableSinkDir(fabriclayout.HubLogsDir(window.hubPath))
		logger.Warn("reed arm-window: the worktree does not resolve; the window is placed once it shows", "worktree", window.worktree, "error", err)
		return ""
	}
	logger.SetDurableSinkDir(logger.LogsDir(location))
	request, err := placementRequest(location, fabricengine.ConfigDirs(location), window)
	var runner *kwinplace.Runner
	if err == nil {
		runner, err = kwinplace.NewRunner()
	}
	var armed string
	if err == nil {
		budgeted, cancel := context.WithTimeout(ctx, kwinplace.ArmVerbBudget)
		defer cancel()
		armed, err = kwinplace.NewFlow(runner, nil).ArmDesktop(budgeted, request)
	}
	if err != nil {
		logger.Warn("reed arm-window: the window's desktop was not set before its launch; the window is placed once it shows", "worktree", window.worktree, "error", err)
	}
	return armed
}
