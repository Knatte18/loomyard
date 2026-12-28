// window.go opens a detached, named tmux window that runs one `lym` command in this worktree's reed session.
// The window is not a strand, holds no reed state, and is never read as the strands' window.

package reedengine

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shell"
)

// ErrNewWindowFailed marks an error from the multiplexer refusing to open a window.
var ErrNewWindowFailed = errors.New("reed: could not open the window")

// ErrWindowReadBack marks a new window whose remain-on-exit option does not read back as off.
// A read-back mismatch means the multiplexer did not apply it; the new window is killed.
var ErrWindowReadBack = errors.New("reed: the opened window did not read remain-on-exit off")

// temporaryWindowNamePrefix starts the name a new window holds between its creation and its rename to the requested name.
const temporaryWindowNamePrefix = "lym-opening-"

// temporaryWindowCounter numbers the temporary window names so that each one is distinct within the process.
var temporaryWindowCounter atomic.Uint64

// windowReadBackFormat reads back a window's remain-on-exit option: the answering window's id, then the value.
// The id is needed because tmux answers a target window that has already closed from another scope.
// Such an answer exits 0 with an empty id and the global value.
const windowReadBackFormat = "#{window_id} #{remain-on-exit}"

// commandWindow describes a new window that runs one `lym` command and closes when the command exits.
type commandWindow struct {
	name string
	// dir is the directory the command starts in; empty leaves the multiplexer's default.
	dir string
	// marker is the window option set to 1 on the window.
	marker  string
	lymArgs []string
	// placement holds the new-window arguments that place the window.
	placement []string
}

// createCommandWindowLocked opens w detached and unselected, and returns its window id.
func (e *Engine) createCommandWindowLocked(w commandWindow) (string, error) {
	session := e.SessionName()
	command := composeWindowCommand(shell.ForGOOS(), e.executablePath, w.lymArgs)
	// No other window holds the temporary name, so the chained options cannot land on a same-named window.
	temporaryName := fmt.Sprintf("%s%d-%d", temporaryWindowNamePrefix, os.Getpid(), temporaryWindowCounter.Add(1))
	temporaryTarget := exactSessionWindowTarget(session) + "=" + temporaryName
	newWindowArgs := []string{"-P", "-F", "#{window_id}", "-n", temporaryName}
	if w.dir != "" {
		newWindowArgs = append(newWindowArgs, "-c", w.dir)
	}
	newWindowArgs = append(newWindowArgs, command,
		";", "set-option", "-w", "-t", temporaryTarget, "remain-on-exit", "off",
		";", "set-option", "-w", "-t", temporaryTarget, w.marker, "1",
		";", "rename-window", "-t", temporaryTarget, w.name)
	out, err := e.newWindowLocked(w.placement, newWindowArgs)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNewWindowFailed, err)
	}
	windowID := strings.TrimSpace(out)
	logger.Info("reed: opened window", "socket", e.Socket(), "session", session, "window", windowID, "name", w.name, "command", command)

	// A command that exited at once has already closed its window,
	// so a failed read or a reply from another window is not a read-back mismatch.
	reply, err := e.tmux.output("display-message", "-p", "-t", windowID, windowReadBackFormat)
	answeringWindowID, value, _ := strings.Cut(strings.TrimRight(reply, "\r\n"), " ")
	switch {
	case err != nil:
		logger.Debug("reed: opened window is gone before its read-back", "socket", e.Socket(), "session", session, "window", windowID, "err", err)
	case answeringWindowID != windowID:
		logger.Debug("reed: opened window is gone before its read-back", "socket", e.Socket(), "session", session, "window", windowID, "answered_by", answeringWindowID)
	case value != "off":
		if killErr := e.tmux.run("kill-pane", "-t", windowID); killErr != nil {
			logger.Warn("reed: could not kill the window that failed its read-back", "socket", e.Socket(), "session", session, "window", windowID, "err", killErr)
		}
		return "", fmt.Errorf("%w: window %s read %q", ErrWindowReadBack, windowID, value)
	}
	return windowID, nil
}
