// autonomytoggle.go implements the hidden `autonomy-set` verb that a click on one of reed's autonomy buttons runs.

package beamcli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// autonomySetWhy is the reason the click's config write records in the hub's event record.
const autonomySetWhy = "an autonomy button on reed's status bar"

// autonomyButtonLevels maps the word of each autonomy button on reed's status bar to the level a click on it sets.
var autonomyButtonLevels = map[string]dobbyengine.AutonomyLevel{
	reedengine.AutonomyButtonOff:   dobbyengine.AutonomyOff,
	reedengine.AutonomyButtonHalts: dobbyengine.AutonomyHalts,
	reedengine.AutonomyButtonFull:  dobbyengine.AutonomyFull,
}

// autonomySetCmd returns the hidden `beam autonomy-set` verb.
func autonomySetCmd() *cobra.Command {
	var socketPath, tmuxPath, client string
	cmd := &cobra.Command{
		Use:         reedengine.AutonomySetVerb + " <button> --socket <path> --tmux <path> --client <name>",
		Short:       "set the autonomy level of this worktree's orch to the level of the clicked autonomy button on reed's bar",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `autonomy-set is what a click on one of reed's autonomy buttons, off, halts or
full, runs, from the clicked session's orch worktree, the prime's or a beam's.
<button> is the clicked button's word, as the bar names its range. The verb sets
the orch's level to that button's level through
"lym config beam --set autonomy=<level>", the same write a hand edit makes, so
the change is committed and the orch reads it at its next decision. A click on
the level the orch already runs at writes nothing.

It then asks reed's watchdog to push the level to the bar at once, and shows the
level, or the failure, on the clicking client's status bar on the server at
--socket and redraws it. The click discards what the verb prints, so the bar and
the lym log are the only places the outcome shows.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			var worktree, hubPath string
			level, known := autonomyButtonLevels[args[0]]
			err := fmt.Errorf("beam: no autonomy button %q; way forward: click off, halts or full on the bar of the prime's or a beam's session", args[0])
			if known {
				var dir string
				dir, err = lymcwd.Getwd()
				if err == nil {
					location, resolveErr := lymcwd.ResolveWorktree(dir)
					if resolveErr != nil {
						err = fmt.Errorf("beam: %s is no lym worktree: %w; way forward: click an autonomy button on the bar of the prime's or a beam's session", dir, resolveErr)
					} else {
						worktree, hubPath = location.WorktreeName, location.HubPath
						err = hubgeom.SetAutonomy(location, level, autonomySetWhy, selfexec.LymBinary, nil, nil)
					}
				}
			}
			if hubPath != "" {
				reedengine.RequestBarRefresh(hubPath)
			}
			message := "lym: " + autonomyName() + " of " + worktree + " is now " + string(level)
			if err != nil {
				logger.Warn("beam: a click on an autonomy button failed", "err", err)
				message = "lym: " + err.Error()
			}
			reedengine.ShowToggleOutcome(tmuxPath, socketPath, client, message)
			return nil
		},
	}
	cmd.Flags().StringVar(&socketPath, "socket", "", "socket path of the tmux server whose bar was clicked")
	cmd.Flags().StringVar(&tmuxPath, "tmux", "", "path of the tmux binary")
	cmd.Flags().StringVar(&client, "client", "", "the clicking tmux client")
	for _, flag := range []string{"socket", "tmux", "client"} {
		_ = cmd.MarkFlagRequired(flag)
	}
	return cmd
}
