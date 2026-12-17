// tentingset.go implements the hidden `tenting-set` verb that a click on reed's tenting switch runs.

package shuttlecli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// tentingSetWhy is the reason the click's config write records in the hub's event record.
const tentingSetWhy = "the tenting switch on reed's status bar"

// tentingButtonValues maps the word of each tenting button on reed's status bar to the switch value a click on it sets.
var tentingButtonValues = map[string]shuttleengine.TentingSwitch{
	reedengine.TentingButtonOn:   shuttleengine.TentingSwitchOn,
	reedengine.TentingButtonShim: shuttleengine.TentingSwitchShim,
	reedengine.TentingButtonOff:  shuttleengine.TentingSwitchOff,
}

// tentingSetCmd returns the hidden `shuttle tenting-set` verb.
func tentingSetCmd() *cobra.Command {
	var socketPath, tmuxPath, client string
	cmd := &cobra.Command{
		Use:         reedengine.TentingSetVerb + " <button> --socket <path> --tmux <path> --client <name>",
		Short:       "set the hub's tenting switch to the value of the clicked tenting button on reed's bar",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `tenting-set is what a click on reed's tenting switch, on, shim or off, runs, from a
worktree of the clicked session's hub. <button> is the clicked button's word, as
the bar names its range. The verb sets ` + tentingName() + ` to that button's value in
the hub's default layer, the one layer the key is taken in, through
"lym config shuttle --layer default --set", the same write the hub view makes.
A click on the value the switch already holds writes nothing. On a machine whose
kernel cannot enforce tenter, where tenting reads n/a, it writes nothing either.

It then asks reed's watchdog to push the switch to the bar at once, and shows the
outcome, or the failure, on the clicking client's status bar on the server at
--socket and redraws it. The click discards what the verb prints, so the bar and
the lym log are the only places the outcome shows.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			message, hubPath, err := setTentingFromClick(args[0])
			if hubPath != "" {
				reedengine.RequestBarRefresh(hubPath)
			}
			if err != nil {
				logger.Warn("shuttle: a click on the tenting switch failed", "err", err)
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

// setTentingFromClick sets the tenting switch of the hub this process's directory lies in to the value of button.
// It answers the message the clicking client's bar shows and the hub's path, empty when no hub resolves.
// A button that is no tenting button's word, a directory in no hub and a failed write are errors with the way forward.
// A click in tenting state n/a writes nothing and answers a message that says so.
func setTentingFromClick(button string) (message, hubPath string, err error) {
	value, known := tentingButtonValues[button]
	if !known {
		return "", "", fmt.Errorf("shuttle: no tenting button %q; way forward: click on, shim or off on reed's bar", button)
	}
	dir, err := lymcwd.Getwd()
	if err != nil {
		return "", "", err
	}
	location, err := lymcwd.ResolveWorktree(dir)
	if err != nil {
		return "", "", fmt.Errorf("shuttle: %s is no lym worktree: %w; way forward: click the tenting switch on the bar of a hub's session", dir, err)
	}
	prime, err := hubgeom.PrimeWithoutGit(location)
	if err != nil {
		return "", location.HubPath, err
	}
	cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(prime), shuttleengine.ConfigSpec().Name)
	if err != nil {
		return "", location.HubPath, shuttleengine.TentingUnreadable(err)
	}
	name := tentingName()
	switch {
	case cfg.TentingState() == shuttleengine.TentingNotApplicable:
		return fmt.Sprintf("lym: tenting is n/a on this machine, whose kernel cannot enforce tenter, so %s was not changed", name), location.HubPath, nil
	case cfg.Tenting == value:
		return fmt.Sprintf("lym: %s is already %s", name, value.ConfigValue()), location.HubPath, nil
	}
	if err := hubgeom.SetTenting(prime, value, tentingSetWhy, selfexec.LymBinary); err != nil {
		return "", location.HubPath, err
	}
	return fmt.Sprintf("lym: %s is now %s", name, value.ConfigValue()), location.HubPath, nil
}
