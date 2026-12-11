// tmuxconf.go validates the `reed.tmux_conf` key and runs the boot guard that sources the operator's tmux config.

package reedengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/logger"
)

// tmuxConfEnv is the environment variable the `reed.tmux_conf` template line reads.
const tmuxConfEnv = "LYM_REED_TMUX_CONF"

// tmuxConfForbiddenChars are the non-whitespace characters a tmux config path may not hold.
// source-file treats its argument as a glob,
// and the boot nests the path in a command string that tmux parses a second time.
const tmuxConfForbiddenChars = `*?[\'";#{}$`

// tmuxConfPath validates the `reed.tmux_conf` value and returns the path to source.
// An empty raw returns the empty string.
// A leading `~/` expands to home when home is non-empty.
// With an empty home, the `~/` stays unexpanded and is refused as not absolute.
// The result is an absolute path to an existing regular file.
// It holds no whitespace and none of the characters tmux would reinterpret.
// Every error names the key `reed.tmux_conf`, the variable tmuxConfEnv and the path.
func tmuxConfPath(raw, home string) (string, error) {
	if raw == "" {
		return "", nil
	}
	path := raw
	if home != "" && strings.HasPrefix(path, "~/") {
		path = home + path[1:]
	}
	refuse := func(reason string) (string, error) {
		return "", fmt.Errorf("reed: the configured tmux config %q (key %s, variable %s) %s; set %s in reed.yaml to an absolute path to an existing regular file, or leave it empty", path, keyName("tmux_conf"), tmuxConfEnv, reason, keyName("tmux_conf"))
	}
	if !filepath.IsAbs(path) {
		return refuse("is not an absolute path")
	}
	if strings.ContainsFunc(path, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(tmuxConfForbiddenChars, r) }) {
		return refuse("holds whitespace or one of the characters " + tmuxConfForbiddenChars)
	}
	info, err := os.Stat(path)
	if err != nil {
		return refuse("cannot be found: " + err.Error())
	}
	if !info.Mode().IsRegular() {
		return refuse("is not a regular file")
	}
	return path, nil
}

// tmuxConfClaimedOption is the server option that the boot winning the claim sets.
// Its value is `sourced` when that boot sourced a file, and `empty` when it had none.
const tmuxConfClaimedOption = "@lym_tmux_conf_claimed"

// reedSessionOption is the session option that every reed session carries from its creation, which marks it as reed's.
const reedSessionOption = "@lym_reed_session"

// serverIdentityLocked returns what the server prints for `#{pid} #{start_time}`, which names one server incarnation.
// It returns the empty string when the round trip fails or prints nothing, as for a socket with no server.
func (e *Engine) serverIdentityLocked() string {
	out, err := e.tmux.output("display-message", "-p", "#{pid} #{start_time}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// bootGuardArgv builds the one chained tmux invocation of the boot guard.
// A candidate boot opens with an `if-shell` that claims the server's one-time source.
// Candidates race for the claim on the server option, and the winner sources confPath when it is non-empty.
// Every guard ends by pinning `destroy-unattached` and `exit-unattached` off, so the operator file cannot end the server.
func bootGuardArgv(candidate bool, confPath string) []string {
	var argv []string
	if candidate {
		claim := "set-option -s " + tmuxConfClaimedOption + " empty"
		if confPath != "" {
			claim = "set-option -s " + tmuxConfClaimedOption + " sourced ; source-file " + confPath
		}
		argv = append(argv, "if-shell", "-F", "#{"+tmuxConfClaimedOption+"}", "", claim, ";")
	}
	return append(argv,
		"set-option", "-g", "destroy-unattached", "off", ";",
		"set-option", "-s", "exit-unattached", "off",
	)
}

// guardBootSessionLocked runs the boot guard on the server the boot just reached.
// Then it reads back that the session and both pins survived the operator file.
// The boot is a candidate for the source when the server's identity now differs from identityBefore.
// identityBefore is the identity read before the spawn.
// The guard's exit status is only ever a warning, since one status carries the claim, the source and both pins;
// the read-back decides.
// It fails when the session is gone, after ending the server if no reed session remains on it.
// The error names the key, the variable and confPath.
// It also fails when either pin does not read `off`.
func (e *Engine) guardBootSessionLocked(identityBefore, confPath string) error {
	candidate := e.serverIdentityLocked() != identityBefore
	logger.Info("reed: tmux config claim", "socket", e.Socket(), "session", e.SessionName(), "candidate", candidate, "path", confPath)

	if err := e.tmux.run(bootGuardArgv(candidate, confPath)...); err != nil {
		if candidate && confPath != "" {
			logger.Warn("reed: the tmux config did not source cleanly", "socket", e.Socket(), "path", confPath, "err", err)
			fmt.Fprintf(e.warnOut, "reed: warning: sourcing %s %s failed: %v\n", keyName("tmux_conf"), confPath, err)
		} else {
			logger.Warn("reed: the boot guard did not run cleanly", "socket", e.Socket(), "err", err)
		}
	}

	up, err := e.tmux.hasSession(e.SessionName())
	if err != nil {
		return fmt.Errorf("check session after the boot guard: %w", err)
	}
	if !up {
		e.endServerWithoutReedSessionLocked()
		return fmt.Errorf("reed: session %q ended while the tmux config %q (key %s, variable %s) was sourced; remove from the file the command that ends the session, such as an untargeted `set destroy-unattached on` or a `kill-session`", e.SessionName(), confPath, keyName("tmux_conf"), tmuxConfEnv)
	}

	out, err := e.tmux.output("show-options", "-gv", "destroy-unattached", ";", "show-options", "-sv", "exit-unattached")
	if err != nil {
		return fmt.Errorf("read back the boot guard pins: %w", err)
	}
	if lines := strings.Fields(out); len(lines) != 2 || lines[0] != "off" || lines[1] != "off" {
		return fmt.Errorf("reed: destroy-unattached and exit-unattached must read off after the boot guard, got %q (key %s, variable %s, path %q)", strings.TrimSpace(out), keyName("tmux_conf"), tmuxConfEnv, confPath)
	}
	return nil
}

// endServerWithoutReedSessionLocked ends the server and removes its socket file.
// It does so on an empty listing of the sessions that count as reed's, on one no server answers, or on one that fails.
// A listing that fails while a process holds the socket, or while the process table cannot be read, leaves the server up.
// A boot refused because the operator file ended its session calls it,
// so a server holding only sessions the file created does not outlive the refusal.
// It is best-effort: a failure is logged and never replaces the refusal.
// The caller holds the server lock across the call.
func (e *Engine) endServerWithoutReedSessionLocked() {
	if !noReedSessionLeftLocked(e.tmux, e.socketScan(), e.Socket(), e.SessionName()) {
		return
	}
	serverPID := 0
	if out, err := e.tmux.output("display-message", "-p", "#{pid}"); err == nil {
		serverPID, _ = strconv.Atoi(strings.TrimSpace(out))
	}
	logger.Info("reed: tearing down the tmux server the refused boot leaves without a reed session", "socket", e.Socket(), "serverPID", serverPID)
	if err := e.tmux.run("kill-server"); err != nil {
		logger.Debug("reed: best-effort kill-server failed", "socket", e.Socket(), "err", err)
	}
	if err := e.ensureServerGoneLocked(serverPID); err != nil {
		logger.Warn("reed: server did not confirm gone after kill-server", "socket", e.Socket(), "serverPID", serverPID, "err", err)
	}
}

// reedSessionFilter is the tmux format that is true for a session that counts as reed's.
// On a server whose starter sourced an operator file (claim `sourced`), only a session carrying the reed tag counts;
// on any other server every session does,
// so a server that sourced nothing, or started before the claim existed, keeps listing everything.
const reedSessionFilter = "#{||:#{!=:#{" + tmuxConfClaimedOption + "},sourced},#{" + reedSessionOption + "}}"

// listSessionsArgv is the list-sessions invocation that prints format once per session that counts as reed's.
// Off Windows it filters with reedSessionFilter;
// on Windows it lists every session, since no Windows boot claims a server.
// The multiplexer's support for the filter flag there is unverified.
func listSessionsArgv(goos, format string) []string {
	if goos == "windows" {
		return []string{"list-sessions", "-F", format}
	}
	return []string{"list-sessions", "-f", reedSessionFilter, "-F", format}
}
