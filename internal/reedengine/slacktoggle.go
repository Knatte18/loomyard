// slacktoggle.go holds the engine-less redraw a toggle's click asks for once it has changed the state the toggle shows.

package reedengine

import (
	"github.com/Knatte18/loomyard/internal/logger"
)

// ShowToggleOutcome redraws the status bar of the clicking client on the tmux server at socketPath.
// It first shows message on that client, long enough to read, when message is not empty.
// RequestBarRefresh asks for the toggle's new state to reach the bar.
// It reads nothing of reed's, and a failure is only logged.
func ShowToggleOutcome(tmuxPath, socketPath, client, message string) {
	cmd := newTmuxCmdForSocketPath(tmuxPath, socketPath)
	if message != "" {
		if err := showOnClient(cmd, client, message, clientMessageMillis); err != nil {
			logger.Debug("reed: could not show a toggle's message", "client", client, "err", err)
		}
	}
	if err := cmd.run("refresh-client", "-S", "-t", client); err != nil {
		logger.Debug("reed: could not redraw the status bar after a toggle", "client", client, "err", err)
	}
}
