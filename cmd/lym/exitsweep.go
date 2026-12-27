// exitsweep.go holds the exit hook of the log sink:
// it arms the sink on a non-zero exit code, sweeps its directory and shares the trace file of a repeated command.

package main

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loggerconfig"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// notifyExitAndSweep force-arms the sink on a non-zero code for post-mortem inspection.
// It sweeps the sink directory when the sink armed and a sweep is due.
// On a zero code it moves the trace file into the shared file of sharedName; an empty name shares nothing.
// It never changes the exit code.
func notifyExitAndSweep(code int, sharedName string) {
	logger.NotifyExit(code)

	// Keep the config load behind the arm check: a degrading load logs at Info, and an Info record arms the sink,
	// so loading first would arm a sink on every zero-exit run that logged nothing else.
	state := logger.CurrentSinkArmState()
	if !state.Armed {
		return
	}
	_ = logger.SweepIfDue(state.Dir, func() logger.RetentionBounds { return exitSweepBounds(state) })

	// Sharing comes last, since a record logged after it would open a new trace file.
	if code != 0 || sharedName == "" {
		return
	}
	if err := logger.ShareTraceFile(sharedName); err != nil {
		logger.Info("lym: the trace file stays on its own, since it could not be shared", "name", sharedName, "cause", err)
	}
}

// sharedTraceName returns the name of the shared trace file for the command of root that args ran.
// It returns "" for a command that shares none.
// The command must have parsed its flags.
func sharedTraceName(root *cobra.Command, args []string) string {
	cmd, _, err := root.Find(args)
	if err != nil {
		return ""
	}
	sharing := cmd.Annotations[clihelp.SharedTraceAnnotation]
	if sharing == "" {
		return ""
	}
	parts := strings.Fields(cmd.CommandPath())[1:]
	if positional := cmd.Flags().Args(); sharing == clihelp.SharedTracePerArgument && len(positional) > 0 {
		parts = append(parts, positional[0])
	}
	return strings.Join(parts, "-")
}

// exitSweepBounds picks the bounds the exit sweep runs with.
// A redirected sink gets the defaults without a config load;
// its directory belongs to a caller other than the worktree the config describes.
// Otherwise logger.yaml's layer stack under the anchor decides,
// and an unusable one gives the defaults, with one Warn naming the file.
func exitSweepBounds(state logger.SinkArmState) logger.RetentionBounds {
	if state.Redirected {
		return logger.DefaultRetentionBounds()
	}
	// The sink holds only its anchor, so the hub geometry comes from resolving that anchor's location;
	// when resolution fails, the anchor's own layers stack alone.
	dirs := configengine.Dirs{Anchor: state.AnchorPath}
	if location, err := lymcwd.ResolveWorktree(state.AnchorPath); err == nil {
		dirs = fabricengine.ConfigDirs(location)
	}
	return loggerconfig.LoadOrDefault(dirs)
}
