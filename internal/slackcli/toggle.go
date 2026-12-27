// toggle.go implements the status bar's Slack state line, with its two Slack toggles,
// and the hidden `toggle` verb a click on one of them runs.

package slackcli

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

const (
	// toggleVerb is the name of the hidden verb a click on one of the Slack toggles runs.
	toggleVerb = "toggle"
	// toggleSocketFlag, toggleTmuxFlag and toggleClientFlag name the flags of `toggle` that name the clicked bar:
	// the tmux server's socket path, the tmux binary and the clicking client.
	toggleSocketFlag = "socket"
	toggleTmuxFlag   = "tmux"
	toggleClientFlag = "client"
	// toggleSlack and toggleAway are the toggles `toggle` takes, named as the status bar's ranges are.
	toggleSlack = "slack"
	toggleAway  = "away"
)

// BarLine returns the status bar's Slack state line for the session whose orch runs in the worktree at dir.
// It holds the slack word, lit while the orch's slack button is on.
// It also holds the away word, lit while the operator is away from that orch, and says when that state is inherited.
// An empty dir or a directory that runs no orch with these toggles gives the empty line.
// A state that cannot be read reads as off.
func BarLine(dir string) string {
	return productionCLI().barLine(dir)
}

// barLine returns the state line of the session whose orch runs in dir, empty when dir runs no orch with toggles.
// A state that cannot be read prints as off.
func (c *slackCLI) barLine(dir string) string {
	if dir == "" {
		return ""
	}
	location, err := c.resolveLocation(dir)
	if err != nil {
		return ""
	}
	if err := c.wire(c, location); err != nil {
		return ""
	}
	orch, err := c.worktreeOrch()
	if err != nil || orch == "" {
		return ""
	}
	slackWord, awayWord := reedengine.SlackToggleUnlit, reedengine.AwayToggleUnlit
	if on, err := slackengine.ForwardingOn(c.geom.ForwardingPath, orch); err == nil && on {
		slackWord = reedengine.SlackToggleLit
	}
	away, err := c.geom.Away.Read(orch)
	if err == nil && away.On {
		awayWord = reedengine.AwayToggleLit
	}
	if err == nil && away.Inherited {
		awayWord += " " + reedengine.AwayInheritedWord
	}
	return slackWord + " " + awayWord
}

// toggleCmd returns the hidden `slack toggle` verb.
func (c *slackCLI) toggleCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:         toggleVerb + " <toggle> --socket <path> --tmux <path> --client <name>",
		Short:       "flip an orch's slack button or its away state, as a click on reed's toggle asks",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `toggle is what a click on one of reed's Slack toggles runs, from the clicked
session's worktree.

toggle slack flips the slack button of the orch that runs in that worktree, the
prime's or a beam's. Switched on, it needs login and setup, and it starts the
hub's relay, which makes the orch's channel. Switched off, it leaves the
channel in place and ends the hub's relay once no orch of the hub has its
button on. A worktree whose orch has no button, a pair's, refuses. It never
changes the away state.

toggle away steps that same orch's away on by one value: from inherited to off,
from off to on, and from on to inherited in a beam and to off in the prime. Off
is what back does, on what away does, and inherited what inherit does. It needs
no Slack setup.

It then asks reed's watchdog to push the new state into the bars at once,
and redraws the clicking client's status bar on the server at --socket.
The click discards what the verb prints, so a toggle that failed, or a refusal
before it started such as a directory that is no worktree, is shown on that bar
first. A click run in a lym worktree also writes the refusal to that worktree's
trace log.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.runVerb(cmd, func() (map[string]any, error) {
				fields, err := c.toggle(args[0])
				c.reportToggle(cmd, args[0], err)
				return fields, err
			})
		},
	}
	cmd.Flags().String(toggleSocketFlag, "", "socket path of the tmux server whose bar was clicked")
	cmd.Flags().String(toggleTmuxFlag, "", "path of the tmux binary")
	cmd.Flags().String(toggleClientFlag, "", "the clicking tmux client")
	for _, flag := range []string{toggleSocketFlag, toggleTmuxFlag, toggleClientFlag} {
		_ = cmd.MarkFlagRequired(flag)
	}
	return cmd
}

// reportToggle ends a click on the named Slack toggle.
// When the hub is known, it has the new state pushed into the bars.
// It redraws the status bar of the client that cmd's flags name.
// When err is not nil it shows err on that bar and logs it at Warn.
func (c *slackCLI) reportToggle(cmd *cobra.Command, toggle string, err error) {
	message := ""
	if err != nil {
		message = "lym: " + err.Error()
		logger.Warn("slack: a click on a Slack toggle failed", "toggle", toggle, "err", err)
	}
	if c.geom.HubPath != "" {
		c.requestBarRefresh(c.geom.HubPath)
	}
	// Each flag is declared as a string on the toggle verb, so reading it cannot fail.
	tmuxPath, _ := cmd.Flags().GetString(toggleTmuxFlag)
	socketPath, _ := cmd.Flags().GetString(toggleSocketFlag)
	client, _ := cmd.Flags().GetString(toggleClientFlag)
	c.showToggle(tmuxPath, socketPath, client, message)
}

// toggle flips the slack button of the worktree's orch, or steps its away on by one value, as name says.
func (c *slackCLI) toggle(name string) (map[string]any, error) {
	switch name {
	case toggleSlack:
		return c.toggleForwarding()
	case toggleAway:
		orch, err := c.awayOrch()
		if err != nil {
			return nil, err
		}
		away, err := c.geom.Away.Read(orch)
		if err != nil {
			return nil, err
		}
		inBeam := agentname.TaskSlug(orch) != ""
		switch {
		case away.On && !away.Inherited && inBeam:
			return c.inherit()
		case away.On || away.Inherited:
			return c.back()
		}
		return c.away()
	}
	return nil, fmt.Errorf("slack: no toggle %q; way forward: click the slack or the away toggle on reed's status bar", name)
}

// toggleForwarding flips the slack button of the orch that runs in the verb's worktree.
func (c *slackCLI) toggleForwarding() (map[string]any, error) {
	if err := paneRefusal(c.pane(), true, orchWayForward("toggle slack", "")); err != nil {
		return nil, err
	}
	orch, err := c.worktreeOrch()
	if err != nil {
		return nil, err
	}
	if orch == "" {
		return nil, errors.New("slack: this worktree runs no orch with a slack button, and a pair's orch has none; way forward: click the slack button on the status bar of the prime's or a beam's session")
	}
	on, err := slackengine.ForwardingOn(c.geom.ForwardingPath, orch)
	if err != nil {
		return nil, err
	}
	if on {
		return c.forwardingOff(orch)
	}
	return c.forwardingOn(orch)
}

// forwardingOn switches the orch's button on once login and setup are done, and starts the hub's relay.
// It does not make the orch's channel itself.
func (c *slackCLI) forwardingOn(orch string) (map[string]any, error) {
	if err := c.requireConfigured(); err != nil {
		return nil, err
	}
	if _, err := slackengine.WriteForwarding(c.geom.ForwardingPath, orch, true, c.clock.Now()); err != nil {
		return nil, err
	}
	outcome, err := c.ensure(c.geom)
	if err != nil {
		return nil, fmt.Errorf("slack: the slack button of %s is on, but the hub's relay did not start: %w; way forward: run `lym slack start`", orch, err)
	}
	return map[string]any{"orch": orch, "forwarding": "on", "relay": string(outcome)}, nil
}

// forwardingOff switches the orch's button off and leaves its channel in place.
// Once no orch of the hub has its button on, it ends the hub's relay.
func (c *slackCLI) forwardingOff(orch string) (map[string]any, error) {
	if _, err := slackengine.WriteForwarding(c.geom.ForwardingPath, orch, false, c.clock.Now()); err != nil {
		return nil, err
	}
	fields := map[string]any{"orch": orch, "forwarding": "off"}
	remaining, err := slackengine.ReadForwarding(c.geom.ForwardingPath)
	if err != nil {
		return nil, err
	}
	if len(remaining) > 0 {
		return fields, nil
	}
	ended, err := c.stop(c.geom, os.Getpid())
	if err != nil {
		return nil, fmt.Errorf("slack: the slack button of %s is off, but the hub's relay was not ended: %w; way forward: run `lym slack stop`", orch, err)
	}
	fields["relay_ended"] = len(ended)
	return fields, nil
}
