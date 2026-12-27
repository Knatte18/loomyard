// clipboard.go puts text copied in a pane into the copying client's clipboard:
// its terminal's, and that of the desktop it runs on.
// It reads no working directory, reed config or reed state.

package reedengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// copyCommandOption is tmux's server option holding the shell line that gets copied text on standard input.
const copyCommandOption = "copy-command"

// clientActivityFormat is the list-clients row the copying client is picked from:
// its last activity, its process id, then its name.
const clientActivityFormat = "#{client_activity} #{client_pid} #{client_name}"

// clipboardBufferName is the tmux paste buffer that holds the text sent to a client's terminal.
const clipboardBufferName = "lym-copy"

// clipboardToolTimeout bounds one run of a desktop clipboard tool, which hangs on an unresponsive display server.
const clipboardToolTimeout = 5 * time.Second

// CopyToClipboard puts text into the clipboard of one client of the server on socketPath:
// the client named clientName, or the most recently active one when clientName is empty.
// The client's terminal is sent the text, and its desktop's clipboard is written too.
// A client that came in over SSH, or whose desktop has no known clipboard tool, gets the terminal's only, with no error.
// Empty text leaves the clipboard as it is.
func CopyToClipboard(tmuxPath, socketPath, clientName string, text []byte) error {
	if len(text) == 0 {
		return nil
	}
	tmux := newTmuxCmdForSocketPath(tmuxPath, socketPath)
	listing, err := tmux.output("list-clients", "-F", clientActivityFormat)
	if err != nil {
		return fmt.Errorf("list clients: %w", err)
	}
	pid, client, ok := copyingClient(listing, clientName)
	if !ok {
		if clientName != "" {
			return fmt.Errorf("no client %q is attached to the server on %s", clientName, socketPath)
		}
		return fmt.Errorf("no client is attached to the server on %s", socketPath)
	}
	var terminalErr error
	if err := tmux.runStdin(text, "load-buffer", "-w", "-b", clipboardBufferName, "-t", client, "-"); err != nil {
		terminalErr = fmt.Errorf("send the text to the terminal of client %s: %w", client, err)
	}
	return errors.Join(terminalErr, writeDesktopClipboard(pid, text))
}

// writeDesktopClipboard puts text into the clipboard of the desktop that the client process pid runs on.
// It does nothing for a client with no desktop clipboard this machine can write.
func writeDesktopClipboard(pid int, text []byte) error {
	environ, err := processEnviron(pid)
	if err != nil {
		return fmt.Errorf("read the environment of client process %d: %w", pid, err)
	}
	argv := clipboardArgv(environ, executableOnPath)
	if argv == nil {
		logger.Info("reed: no desktop clipboard to write for this client, leaving the copy to its terminal", "clientPID", pid)
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), clipboardToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = environ
	// The tool leaves a process behind that serves the clipboard, which must not hold a worktree directory.
	cmd.Dir = string(filepath.Separator)
	cmd.Stdin = bytes.NewReader(text)
	logger.Info("reed: spawning the clipboard tool", "tool", argv[0], "clientPID", pid)
	err = cmd.Run()
	logger.Info("reed: the clipboard tool exited", "tool", argv[0], "err", err)
	if err != nil {
		return fmt.Errorf("run %s: %w", argv[0], err)
	}
	return nil
}

// copyingClient returns the process id and name of one client in a clientActivityFormat listing:
// the one named clientName, or the most recently active one when clientName is empty.
// It returns false when no line names such a client.
func copyingClient(listing, clientName string) (pid int, client string, ok bool) {
	newestActivity := int64(-1)
	for _, line := range strings.Split(listing, "\n") {
		fields := strings.SplitN(strings.TrimRight(line, "\r"), " ", 3)
		if len(fields) != 3 {
			continue
		}
		activity, activityErr := strconv.ParseInt(fields[0], 10, 64)
		linePID, pidErr := strconv.Atoi(fields[1])
		if activityErr != nil || pidErr != nil {
			continue
		}
		if clientName != "" {
			if fields[2] == clientName {
				return linePID, fields[2], true
			}
			continue
		}
		if activity > newestActivity {
			pid, client, newestActivity = linePID, fields[2], activity
		}
	}
	return pid, client, newestActivity >= 0
}

// clipboardArgv returns the command that puts its standard input into the clipboard of the desktop environ belongs to.
// It returns nil for an environment that came in over SSH, that names no display, or that has no known tool.
// find returns the full path of a tool on a PATH value, or the empty string.
func clipboardArgv(environ []string, find func(tool, path string) string) []string {
	vars := map[string]string{}
	for _, entry := range environ {
		if name, value, ok := strings.Cut(entry, "="); ok {
			vars[name] = value
		}
	}
	if vars["SSH_CONNECTION"] != "" || vars["SSH_TTY"] != "" {
		return nil
	}
	tools := []struct {
		displayVar string
		argv       []string
	}{
		{"WAYLAND_DISPLAY", []string{"wl-copy", "--type", "text/plain"}},
		{"DISPLAY", []string{"xclip", "-selection", "clipboard", "-in"}},
		{"DISPLAY", []string{"xsel", "--clipboard", "--input"}},
	}
	for _, tool := range tools {
		if vars[tool.displayVar] == "" {
			continue
		}
		if path := find(tool.argv[0], vars["PATH"]); path != "" {
			return append([]string{path}, tool.argv[1:]...)
		}
	}
	return nil
}

// executableOnPath returns the full path of the executable named tool in the directories of path,
// or the empty string when none holds it.
func executableOnPath(tool, path string) string {
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if found, err := exec.LookPath(filepath.Join(dir, tool)); err == nil {
			return found
		}
	}
	return ""
}
