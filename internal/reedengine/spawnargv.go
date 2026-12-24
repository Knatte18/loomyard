// spawnargv.go builds the argv of a session boot's tmux invocation.

package reedengine

import (
	"os"
	"strconv"
)

// serverSpawnArgv returns the argv of the invocation that starts this hub's tmux server with its first session,
// whose first pane runs the configured shell.
// The session's default pane cwd is the told pane spawn directory, not the server process's own, the logs directory.
// debugArgs are tmux GLOBAL flags (e.g. -v/-vv) and lead the argv.
// When goos is not "windows", the server reads none of the operator's `~/.tmux.conf`,
// though a server already running ignores the flag that says so,
// and the session is set `destroy-unattached off`, tagged `@lym_reed_session` and set `@lym_follow on`
// before any operator config could act.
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
		e.cfg.Shell,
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
