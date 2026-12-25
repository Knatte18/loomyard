// autonomytoggle.go implements the hidden `autonomy-set` verb, for a click on the auto toggle of reed's bar.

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
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// autonomySetWhy is the reason the click's config write records in the hub's event record.
const autonomySetWhy = "the auto toggle on reed's status bar"

// autonomyLevelsByName maps the name of each autonomy level a click can ask for to the level.
var autonomyLevelsByName = map[string]dobbyengine.AutonomyLevel{
	string(dobbyengine.AutonomyOff): dobbyengine.AutonomyOff,
	string(dobbyengine.AutonomyOn):  dobbyengine.AutonomyOn,
}

// autonomyLevelNamed returns the autonomy level a click's argument names, and reports whether it names one.
// It also takes a level's former name, which a status bar not yet redrawn still passes.
func autonomyLevelNamed(name string) (dobbyengine.AutonomyLevel, bool) {
	if level, known := autonomyLevelsByName[name]; known {
		return level, true
	}
	return stopclass.RenamedLevel(name)
}

// autonomySetCmd returns the hidden `beam autonomy-set` verb.
func autonomySetCmd() *cobra.Command {
	var socketPath, tmuxPath, client string
	cmd := &cobra.Command{
		Use:         reedengine.AutonomySetVerb + " <level> --socket <path> --tmux <path> --client <name>",
		Short:       "set the autonomy level of this worktree's orch, for a click on the auto toggle of reed's bar",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `autonomy-set is what a click on the auto toggle of reed's bar runs, from the
clicked session's orch worktree, the prime's or a beam's. <level> is off or
on, the one the toggle does not show. The verb sets the orch's level to it
through "lym config beam --set autonomy=<level>", the same write a hand edit
makes, so the change is committed and the orch reads it at its next decision.
A level the orch already runs at writes nothing.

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
			level, known := autonomyLevelNamed(args[0])
			err := fmt.Errorf("beam: no autonomy level %q; way forward: click auto on the bar of the prime's or a beam's session", args[0])
			if known {
				var dir string
				dir, err = lymcwd.Getwd()
				if err == nil {
					location, resolveErr := lymcwd.ResolveWorktree(dir)
					if resolveErr != nil {
						err = fmt.Errorf("beam: %s is no lym worktree: %w; way forward: click auto on the bar of the prime's or a beam's session", dir, resolveErr)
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
				logger.Warn("beam: a click on the auto toggle failed", "err", err)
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
