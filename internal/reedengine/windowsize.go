// windowsize.go pins the geometry options of a reed session: the status bar's lines, window-size latest,
// and the session shell options.
// A failed tmux call here is only logged as a warning.

package reedengine

import (
	"fmt"
	"os/exec"
	"runtime"
	"strconv"

	"github.com/Knatte18/loomyard/internal/logger"
)

// ResolveShellPath returns the absolute path of the configured shell, found through the executable search path.
func ResolveShellPath(shell string) (string, error) {
	path, err := exec.LookPath(shell)
	if err != nil {
		return "", fmt.Errorf("reed: the configured shell %q (key %s) is not an executable on PATH: %w; set %s in reed.yaml to a shell that exists", shell, keyName("shell"), err, keyName("shell"))
	}
	return path, nil
}

// shellOptionArgvs returns the two session-scoped pins that make tmux start a pane's shell without the login flag.
// They set `default-shell` and `default-command` to shellPath.
// They are never global, because one server serves every worktree of the hub.
// An empty shellPath yields no pins.
func shellOptionArgvs(target, shellPath string) [][]string {
	if shellPath == "" {
		return nil
	}
	return [][]string{
		{"set-option", "-t", target, "default-shell", shellPath},
		{"set-option", "-t", target, "default-command", shellPath},
	}
}

// primeGeometry reports whether this engine's geometry is the hub's prime session.
// A pair's session and a standalone session are never the prime.
func (e *Engine) primeGeometry() bool {
	// A standalone geometry leaves DiscoverSignalPath empty, unlike a hub geometry.
	return e.geom.DiscoverSignalPath != "" && e.geom.NameSlug == ""
}

// statusFormats are the status bar's lines from top to bottom, each pinned as the status-format of its index.
// A session's status option draws exactly these lines.
var statusFormats = []string{statusFormatButtons, statusFormatSessions, statusFormatToggles, statusFormatActions}

// statusFormatPinArgvs returns the global pins of every status format, the bar style and the redraw interval, in order.
// The status formats are one tmux array, so each is pinned with -g.
// A per-session index would drop the global lines for that session.
func statusFormatPinArgvs() [][]string {
	argvs := make([][]string, 0, len(statusFormats)+2)
	for i, format := range statusFormats {
		argvs = append(argvs, []string{"set-option", "-g", "status-format[" + strconv.Itoa(i) + "]", format})
	}
	return append(argvs,
		[]string{"set-option", "-g", "status-style", statusBarStyle},
		[]string{"set-option", "-g", "status-interval", statusIntervalSeconds},
	)
}

// tryPinLocked runs one best-effort tmux command and logs its failure at Warn with msg and the key-value attrs.
// It reports whether the pins may go on: false only for a command that got no answer in time.
// Assumes the op lock is already held.
func (e *Engine) tryPinLocked(argv []string, msg string, attrs ...any) bool {
	err := e.tmux.run(argv...)
	if err == nil {
		return true
	}
	fields := append([]any{"socket", e.Socket(), "session", e.SessionName()}, attrs...)
	logger.Warn(msg, append(fields, "err", err)...)
	return !isUnanswered(err)
}

// pinGeometryOptionsLocked pins the status bar's lines and this session's window to "window-size latest".
// It pins the session shell options when shellPath is non-empty.
// It also marks a prime session with "@lym_prime_session", which line 2 of the bar lists first.
// It re-renders the button row.
// A config edit or a pair marked a beam after boot reaches a live session at its next attach.
// It also pins the navigation bindings, so a running server picks up a change to them at the next attach.
// On every platform but Windows it pins the unseen-clear hook on the session.
//
// A step's failure is only logged, as a warning, and the later steps still run.
// A step that got no answer in time ends the pins, since each later one would wait as long.
// On Windows the option pins still run, and some of them may be refused there.
// target is the strands' window;
// the session-wide options ride the window's session.
// Assumes the op lock is already held.
func (e *Engine) pinGeometryOptionsLocked(target, shellPath string) {
	for _, argv := range statusFormatPinArgvs() {
		if !e.tryPinLocked(argv, "reed: failed to pin a status bar option", "option", argv[2]) {
			return
		}
	}

	pins := []struct {
		option string
		argv   []string
	}{
		{"status", []string{"set-option", "-t", target, "status", strconv.Itoa(len(statusFormats))}},
		{"status-position", []string{"set-option", "-t", target, "status-position", "bottom"}},
	}
	if e.primeGeometry() {
		pins = append(pins, struct {
			option string
			argv   []string
		}{primeSessionOption, []string{"set-option", "-t", target, primeSessionOption, "1"}})
	}
	for _, pin := range pins {
		if !e.tryPinLocked(pin.argv, "reed: failed to pin a status bar option", "option", pin.option) {
			return
		}
	}

	if !e.pinButtonRowLocked(target) {
		return
	}

	windowSize := []string{"set-option", "-w", "-t", target, "window-size", "latest"}
	if !e.tryPinLocked(windowSize, "reed: failed to pin window-size latest", "option", "window-size") {
		return
	}

	for _, argv := range shellOptionArgvs(target, shellPath) {
		if !e.tryPinLocked(argv, "reed: failed to pin a session shell option", "option", argv[3]) {
			return
		}
	}

	if !e.pinBindingsLocked() {
		return
	}

	// psmux lacks set-hook, so on Windows no hook is pinned and openOwnWindowLocked never sets @lym_unseen.
	if runtime.GOOS == "windows" {
		return
	}
	if err := e.tmux.run("set-hook", "-t", exactSessionWindowTarget(e.SessionName()), unseenClearHookName, unseenClearHookCommand); err != nil {
		logger.Warn("reed: failed to pin the unseen-clear hook", "socket", e.Socket(), "session", e.SessionName(), "err", err)
	}
}
