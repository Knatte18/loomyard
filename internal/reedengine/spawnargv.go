// spawnargv.go builds the argv of a session boot's tmux invocation and tells whether a server answers before it.

package reedengine

import (
	"os"
	"runtime"
	"strconv"
)

// serverSpawnArgv is the argv of the invocation that starts this hub's tmux server with its first session.
// debugArgs are tmux GLOBAL flags (e.g. -v/-vv) and lead the argv.
// Everywhere but Windows, `-f /dev/null` follows them, so the server reads none of the operator's `~/.tmux.conf`;
// a running server ignores the flag.
// `-c` pins new-session's pane default cwd to the told pane spawn directory;
// the server process's own cwd has moved to the logs directory.
// The configured shell is the first pane's trailing command, started in a closed area as a later pane's shell is.
// Off Windows, three `set-option` commands chain after it in the same invocation.
// They pin the new session `destroy-unattached off`, tag it `@lym_reed_session`, and set `@lym_follow on`,
// so all of this happens before any operator config could act.
// On Windows the follow option stays unset, which reads on.
func (e *Engine) serverSpawnArgv(goos string, debugArgs []string) []string {
	argv := append([]string{}, debugArgs...)
	if goos != "windows" {
		argv = append(argv, "-f", os.DevNull)
	}
	argv = append(argv,
		"-L", e.Socket(),
		"new-session", "-d", "-s", e.SessionName(),
		"-c", e.geom.PaneCwd,
		"-x", strconv.Itoa(e.cfg.Width),
		"-y", strconv.Itoa(e.cfg.Height),
		e.paneShellLine(e.cfg.Shell),
	)
	if goos == "windows" {
		return argv
	}
	target := exactSessionWindowTarget(e.SessionName())
	return append(argv,
		";", "set-option", "-t", target, "destroy-unattached", "off",
		";", "set-option", "-t", target, reedSessionOption, "on",
		";", "set-option", "-t", target, followSessionOption, "on",
	)
}

// serverAnswersLocked reports whether a tmux server answers on this engine's socket, with or without a session.
func (e *Engine) serverAnswersLocked() bool {
	_, err := e.tmux.output(listSessionsArgv(runtime.GOOS, "#{session_name}")...)
	return err == nil
}
