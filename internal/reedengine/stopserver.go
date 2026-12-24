// stopserver.go stops the whole tmux server of a hub by its path, whether or not the hub's directory still exists.

package reedengine

import (
	"errors"
	"fmt"
	"os/exec"
)

// StopServer kills the tmux server of the hub at hubPath and removes its socket file.
// The hub's directory need not exist.
// It reports whether a live server answered and was stopped.
// A server that outlives its kill past the bounded wait leaves its socket file, with no error.
func StopServer(tmuxPath, hubPath string) (bool, error) {
	key := ServerName(hubPath)
	socketDir := socketDirFromEnv()
	cmd := NewTmuxCmd(tmuxPath, key)

	// Any command that needs a server tells a live one from none: tmux exits non-zero when no server answers.
	if _, err := cmd.output("display-message", "-p", "#{pid}"); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return false, fmt.Errorf("probe the tmux server %s: %w", key, err)
		}
		return false, removeStaleSocket(socketDir, key)
	}
	if err := cmd.run("kill-server"); err != nil {
		return false, fmt.Errorf("kill the tmux server %s: %w", key, err)
	}
	if err := removeSocketFileOnceGone(socketDir, key, socketGoneWait); err != nil {
		return true, fmt.Errorf("remove the socket file of the stopped tmux server %s: %w", key, err)
	}
	return true, nil
}
