// slacktoggle.go holds the engine-less redraw a toggle's click asks for once it has changed the state the toggle shows.
// The Slack toggles and the autonomy buttons end their clicks through it.

package reedengine

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// toggleMessageMillis is how long, in milliseconds, a message ShowToggleOutcome shows stays on the clicking client's bar.
// tmux's default display-time is under a second, too short to read a refusal off the bar.
const toggleMessageMillis = "10000"

// ShowToggleOutcome redraws the status bar of the clicking client on the tmux server at socketPath.
// It first shows message on that client for toggleMessageMillis when message is not empty.
// The toggle's new state reaches the bar when the hub's watchdog pushes it, which RequestBarRefresh asks for.
// It reads nothing of reed's, and a failed tmux call is logged at Debug and never returned.
func ShowToggleOutcome(tmuxPath, socketPath, client, message string) {
	cmd := newTmuxCmdForSocketPath(tmuxPath, socketPath)
	if message != "" {
		// display-message expands formats and strftime fields, so every # and % of the text is doubled to show literally.
		shown := strings.NewReplacer("#", "##", "%", "%%").Replace(message)
		if err := cmd.run("display-message", "-d", toggleMessageMillis, "-c", client, shown); err != nil {
			logger.Debug("reed: could not show a toggle's message", "client", client, "err", err)
		}
	}
	if err := cmd.run("refresh-client", "-S", "-t", client); err != nil {
		logger.Debug("reed: could not redraw the status bar after a toggle", "client", client, "err", err)
	}
}
