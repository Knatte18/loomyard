// bindings.go declares reed's server-wide key and mouse bindings:
// the four Alt keys, the left click on the status bar and the end of a mouse drag.
// It pins them on a running server, with the lines tmux pipes copied text to, and re-pins what another build pinned.

package reedengine

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shell"
)

const (
	// hiddenWindowCondition is true in a window that carries @lym_hidden.
	hiddenWindowCondition = "#{@lym_hidden}"

	// viewWindowID expands, at click time, to the id of the window carrying @lym_strands, and to nothing when no window does.
	viewWindowID = "#{W:#{?#{@lym_strands},#{window_id},}}"

	// selectStrandsWindowCommand selects the strands' window as found at click time,
	// and does nothing when no window carries the marker.
	selectStrandsWindowCommand = "run-shell -C \"#{?" + viewWindowID + ",select-window -t " + viewWindowID + ",}\""

	// shellClickCommand selects the strands' window, the shell window.
	shellClickCommand = selectStrandsWindowCommand
)

// followCommandOption is the server-global user option holding the shell line the follow button runs.
// The composed line is held in an option, which keeps it out of tmux's nested command-string quoting.
const followCommandOption = "@lym_follow_command"

// buttonCommandOption is the server-global user option holding the shell line a click on a button range runs.
const buttonCommandOption = "@lym_button_command"

// slackToggleCommandOption is the server-global user option holding the shell line a click on a Slack toggle runs.
const slackToggleCommandOption = "@lym_slack_toggle_command"

// slackToggleCondition is true for a click on either Slack toggle.
const slackToggleCondition = "#{||:#{==:#{mouse_status_range}," + slackToggleRange + "},#{==:#{mouse_status_range}," + awayToggleRange + "}}"

// remoteControlClickCommandOption is the server-global user option holding the shell line a click on the RC button runs.
const remoteControlClickCommandOption = "@lym_rc_click_command"

// autonomyClickCommandOption is the server-global user option holding the shell line a click on the auto toggle runs.
const autonomyClickCommandOption = "@lym_autonomy_click_command"

// farmClickCommandOption is the server-global user option holding the shell line a click on the farm field runs.
const farmClickCommandOption = "@lym_farm_click_command"

// bindingsBuildOption is the server-global user option naming the build whose bindings the server holds.
// Its value is the build's VCS commit time in RFC 3339 UTC, a space, then its revision label.
// It is unset when no build pinned them, or when the one that did carries no VCS stamp.
const bindingsBuildOption = "@lym_bindings_build"

// bindingsBuildStamp returns the bindingsBuildOption value naming build, and the empty string for a build with no VCS stamp.
func bindingsBuildStamp(build buildvcs.Identity) string {
	if build.Revision == "" {
		return ""
	}
	return build.Time.UTC().Format(time.RFC3339) + " " + build.Label()
}

// bindingsStale reports whether running should re-pin the bindings of a server whose bindingsBuildOption reads stamp.
// A running build with no VCS stamp never re-pins.
// Otherwise an empty or unparseable stamp is stale, and running's own stamp is not.
// Another build's stamp is stale unless its commit time is after running's,
// so an older binary still running reed ops never pins its bindings back over a newer one's.
func bindingsStale(stamp string, running buildvcs.Identity) bool {
	if running.Revision == "" {
		return false
	}
	stamp = strings.TrimSpace(stamp)
	if stamp == bindingsBuildStamp(running) {
		return false
	}
	pinnedTime, _, ok := strings.Cut(stamp, " ")
	if !ok {
		return true
	}
	pinnedAt, err := time.Parse(time.RFC3339, pinnedTime)
	if err != nil {
		return true
	}
	return !pinnedAt.After(running.Time)
}

// followOffCommand writes follow off on the session of the client that pressed the key or clicked.
const followOffCommand = "set-option " + followSessionOption + " off"

// statusClickBranch is one status range type of the left-click dispatch and the tmux command run for it.
type statusClickBranch struct {
	rangeType string
	command   string
}

// statusClickBranches lists the left-click dispatch on `#{mouse_status_range}`, in order.
// The shell and window branches write follow off first, also for a click on the current window;
// the session branch leaves the follow state alone.
var statusClickBranches = []statusClickBranch{
	{"shell", followOffCommand + " ; " + shellClickCommand},
	{"window", followOffCommand + " ; select-window -t="},
	{"session", "switch-client -t="},
}

// followClickCommand returns the command the follow button's click runs.
// From off it writes follow on and, when followJump holds, runs the jump line in the background;
// from on it writes follow off and changes no window.
func followClickCommand(followJump bool) string {
	turnOn := "set-option " + followSessionOption + " on"
	if followJump {
		turnOn += ` ; run-shell -b "#{E:` + followCommandOption + `}"`
	}
	return "if-shell -F '#{==:#{" + followSessionOption + "},off}' '" + turnOn + "' '" + followOffCommand + "'"
}

// bindingArgvs returns the `bind-key -n` argvs, in the root table, of the Alt keys and the left click on the status bar.
// switchPrev and switchNext are the shell lines M-Left and M-Right run in the background;
// an empty one leaves its key unbound.
// M-Up and M-Down write follow off, also when the step wraps onto the current window,
// and step to the previous and next window from every window, wrapping at the ends.
// Hidden windows, those carrying @lym_hidden, sit after the shell window,
// so a step that lands on one goes on to a visible window:
// M-Down to the session's first window, the lowest-index overview, and M-Up to the strands' window, the shell.
// The click always covers the shell, window and session ranges and the follow button.
// followJump, buttonClick, slackClick, remoteControlClick, autonomyClick and farmClick
// each report that a click's shell line is pinned.
// With followJump, a click that turns follow on also runs the follow jump line.
// With buttonClick or slackClick, a click on a button range or a Slack toggle runs its line,
// resolved through the session's own options.
// With remoteControlClick, autonomyClick or farmClick,
// a click on the RC button, the auto toggle or the farm field runs its line.
// Without its flag, a click on a button range, a Slack toggle, the RC button, the auto toggle or the farm field
// is not bound.
func bindingArgvs(switchPrev, switchNext string, followJump, buttonClick, slackClick, remoteControlClick, autonomyClick, farmClick bool) [][]string {
	argvs := [][]string{
		{"bind-key", "-n", "M-Up", "set-option", followSessionOption, "off", `\;`, "previous-window", `\;`, "if-shell", "-F", "-t", ":", hiddenWindowCondition, selectStrandsWindowCommand},
		{"bind-key", "-n", "M-Down", "set-option", followSessionOption, "off", `\;`, "next-window", `\;`, "if-shell", "-F", "-t", ":", hiddenWindowCondition, "select-window -t :^"},
	}
	if switchPrev != "" {
		argvs = append(argvs, []string{"bind-key", "-n", "M-Left", "run-shell", "-b", switchPrev})
	}
	if switchNext != "" {
		argvs = append(argvs, []string{"bind-key", "-n", "M-Right", "run-shell", "-b", switchNext})
	}

	click := []string{"bind-key", "-n", "MouseDown1Status"}
	for i, branch := range statusClickBranches {
		if i > 0 {
			click = append(click, `\;`)
		}
		click = append(click, "if-shell", "-F", "#{==:#{mouse_status_range},"+branch.rangeType+"}", branch.command)
	}
	click = append(click, `\;`, "if-shell", "-F", "#{==:#{mouse_status_range},follow}", followClickCommand(followJump))
	if buttonClick {
		click = append(click, `\;`, "if-shell", "-F", "#{m:"+buttonRangePrefix+"*,#{mouse_status_range}}", `run-shell -b "#{E:`+buttonCommandOption+`}"`)
	}
	if slackClick {
		click = append(click, `\;`, "if-shell", "-F", slackToggleCondition, `run-shell -b "#{E:`+slackToggleCommandOption+`}"`)
	}
	if remoteControlClick {
		click = append(click, `\;`, "if-shell", "-F", "#{==:#{mouse_status_range},"+remoteControlRange+"}", `run-shell -b "#{E:`+remoteControlClickCommandOption+`}"`)
	}
	if autonomyClick {
		click = append(click, `\;`, "if-shell", "-F", "#{==:#{mouse_status_range},"+autonomyToggleRange+"}", `run-shell -b "#{E:`+autonomyClickCommandOption+`}"`)
	}
	if farmClick {
		click = append(click, `\;`, "if-shell", "-F", "#{==:#{mouse_status_range},"+farmFieldRange+"}", `run-shell -b "#{E:`+farmClickCommandOption+`}"`)
	}
	return append(argvs, click)
}

// markingCopyCommandOption is the server-global user option holding the shell line a mouse marking is piped to.
const markingCopyCommandOption = "@lym_marking_command"

// dragEndKeys are the keys a mouse drag ends with, one for each place the button can be let go.
var dragEndKeys = []string{
	"MouseDragEnd1Pane",
	"MouseDragEnd1Border",
	"MouseDragEnd1Status",
	"MouseDragEnd1StatusLeft",
	"MouseDragEnd1StatusRight",
	"MouseDragEnd1StatusDefault",
}

// markingEndArgvs returns the `bind-key` argvs of the end of a mouse drag in the root table and the two copy-mode tables.
// Each copies the marking of the active pane in the client's current window, wherever the button is let go.
// The text is piped to the shell line a server option holds for a mouse marking when pipeToLine holds.
// Without pipeToLine it goes to tmux's `copy-command`.
// With no marking, a release over a pane outside copy mode goes on to that pane's program.
func markingEndArgvs(pipeToLine bool) [][]string {
	copyMarking := "send-keys -t " + markedPaneID + " -X copy-pipe-and-cancel"
	if pipeToLine {
		// The doubled # leaves the option to be expanded by the copy itself, which knows the marking client.
		copyMarking += " '##{E:" + markingCopyCommandOption + "}'"
	}
	var argvs [][]string
	for _, table := range []string{"root", "copy-mode", "copy-mode-vi"} {
		for _, key := range dragEndKeys {
			argv := []string{"bind-key", "-T", table, key, "if-shell", "-F", markedPaneID, `run-shell -C "` + copyMarking + `"`}
			if table == "root" && key == "MouseDragEnd1Pane" {
				argv = append(argv, "send-keys -M")
			}
			argvs = append(argvs, argv)
		}
	}
	return argvs
}

// pinGlobalLineLocked sets the server-global option to line, or unsets it when line is empty,
// so a stale line never outlives the binary that pinned it.
// A failure is only logged, and the log names what the line is for.
// Assumes the op lock is already held.
func (e *Engine) pinGlobalLineLocked(option, line, what string) {
	if line != "" {
		if err := e.tmux.run("set-option", "-g", option, line); err != nil {
			logger.Warn("reed: failed to pin "+what, "socket", e.Socket(), "session", e.SessionName(), "err", err)
		}
		return
	}
	if err := e.tmux.run("set-option", "-gu", option); err != nil {
		logger.Warn("reed: failed to unset "+what, "socket", e.Socket(), "session", e.SessionName(), "err", err)
	}
}

// pinBindingsLocked pins the navigation bindings on the server, on every OS,
// although psmux may refuse some or all of them.
// It also sets the server options holding the shell lines of the follow jump and of the clicks on a button range,
// a Slack toggle, the RC button, the auto toggle and the farm field, and the lines tmux pipes copied text to.
// A line that cannot be built is unset, so a stale line never outlives the binary that pinned it.
// Off Windows it also binds the end of a mouse drag.
// The bindings pipe the marked text to a line naming the marking client.
// They pipe it to tmux's `copy-command` when that line cannot be built.
// The RC button is not drawn while its click line is unset.
// It stamps the server with this binary's build, and unsets the stamp for a binary with no VCS stamp.
// A failure is only logged.
// Assumes the op lock is already held.
func (e *Engine) pinBindingsLocked() {
	lines := e.bindingLinesLocked()
	e.pinGlobalLineLocked(followCommandOption, lines.follow, "the follow jump line")
	e.pinGlobalLineLocked(buttonCommandOption, lines.button, "the button click line")
	e.pinGlobalLineLocked(slackToggleCommandOption, lines.slackToggle, "the Slack toggle click line")
	e.pinGlobalLineLocked(remoteControlClickCommandOption, lines.remoteControlClick, "the RC click line")
	e.pinGlobalLineLocked(autonomyClickCommandOption, lines.autonomyClick, "the autonomy click line")
	e.pinGlobalLineLocked(farmClickCommandOption, lines.farmClick, "the farm field's click line")
	e.pinGlobalLineLocked(copyCommandOption, lines.clipboard, "the copy line")
	e.pinGlobalLineLocked(markingCopyCommandOption, lines.markingCopy, "the copy line of a mouse marking")
	if stamp := bindingsBuildStamp(e.build); stamp != "" {
		if err := e.tmux.run("set-option", "-g", bindingsBuildOption, stamp); err != nil {
			logger.Warn("reed: failed to stamp the bindings' build", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		}
	} else if err := e.tmux.run("set-option", "-gu", bindingsBuildOption); err != nil {
		logger.Warn("reed: failed to unset the bindings' build stamp", "socket", e.Socket(), "session", e.SessionName(), "err", err)
	}
	for _, argv := range bindingArgvs(lines.switchPrev, lines.switchNext, lines.follow != "", lines.button != "", lines.slackToggle != "", lines.remoteControlClick != "", lines.autonomyClick != "", lines.farmClick != "") {
		if err := e.tmux.run(argv...); err != nil {
			logger.Warn("reed: failed to pin a key binding", "socket", e.Socket(), "session", e.SessionName(), "binding", argv[2], "err", err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	for _, argv := range markingEndArgvs(lines.markingCopy != "") {
		if err := e.tmux.run(argv...); err != nil {
			logger.Warn("reed: failed to pin the end of a mouse marking", "socket", e.Socket(), "session", e.SessionName(), "table", argv[2], "key", argv[3], "err", err)
		}
	}
}

// repinStaleBindingsLocked re-pins the global status formats and the navigation bindings another build pinned.
// It also re-pins the status line count of every session another build pinned to a different count.
// The formats are server-wide, but each session draws only as many lines as its own count.
// It acts only when the server's build stamp is stale against this binary, and never for a binary with no VCS stamp.
// A failure is only logged.
// Assumes the op lock is already held.
func (e *Engine) repinStaleBindingsLocked() {
	if e.build.Revision == "" {
		return
	}
	stamp, err := e.tmux.output("display-message", "-p", "#{"+bindingsBuildOption+"}")
	if err != nil {
		logger.Debug("reed: could not read the bindings' build stamp, leaving the bindings as they are", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return
	}
	if !bindingsStale(stamp, e.build) {
		return
	}
	logger.Info("reed: re-pinning the navigation bindings another build pinned", "socket", e.Socket(), "session", e.SessionName(), "pinned", strings.TrimSpace(stamp), "running", bindingsBuildStamp(e.build))
	for _, argv := range statusFormatPinArgvs() {
		if err := e.tmux.run(argv...); err != nil {
			logger.Warn("reed: failed to re-pin a status bar option another build pinned", "socket", e.Socket(), "session", e.SessionName(), "option", argv[2], "err", err)
		}
	}
	e.repinSessionLineCountsLocked()
	e.pinBindingsLocked()
}

// repinSessionLineCountsLocked gives one status line per status format to every reed session pinned to another count.
// A session whose status is not a number, such as `on` or `off`, is left as it is:
// no build gave it a multi-line bar.
// Off Windows it leaves alone the bar of a session an operator tmux config created.
// A failure is only logged.
// Assumes the op lock is already held.
func (e *Engine) repinSessionLineCountsLocked() {
	lineCount := strconv.Itoa(len(statusFormats))
	listing, err := e.tmux.output(listSessionsArgv(runtime.GOOS, "#{status}\t#{session_name}")...)
	if err != nil {
		logger.Warn("reed: could not list the sessions to re-pin their status line count", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return
	}
	for _, line := range strings.Split(strings.TrimRight(listing, "\r\n"), "\n") {
		status, name, ok := strings.Cut(strings.TrimRight(line, "\r"), "\t")
		if !ok || status == lineCount {
			continue
		}
		if _, err := strconv.Atoi(status); err != nil {
			continue
		}
		if err := e.tmux.run("set-option", "-t", exactSessionWindowTarget(name), "status", lineCount); err != nil {
			logger.Warn("reed: failed to re-pin a session's status line count another build pinned", "socket", e.Socket(), "session", e.SessionName(), "target", name, "err", err)
		}
	}
}

// bindingLines holds the shell lines the bindings and tmux's `copy-command` run; an empty one is not pinned.
type bindingLines struct {
	// switchPrev and switchNext are the lines of M-Left and M-Right, and follow the follow button's jump.
	switchPrev, switchNext, follow string
	// button is the line of a click on a button range.
	button string
	// slackToggle is the line of a click on a Slack toggle.
	slackToggle string
	// remoteControlClick is the line of a click on the RC button.
	remoteControlClick string
	// autonomyClick is the line of a click on the auto toggle.
	autonomyClick string
	// farmClick is the line of a click on the farm field.
	farmClick string
	// clipboard is the line that gets copied text on standard input; it is empty on Windows.
	clipboard string
	// markingCopy is the line that gets the text of a mouse marking and names the marking client;
	// it is empty on Windows.
	markingCopy string
}

// bindingLinesLocked returns the shell lines of the bindings and of `copy-command`.
// A line that cannot be built is empty, and the switch, follow and button lines are empty together.
func (e *Engine) bindingLinesLocked() bindingLines {
	socketPath, err := e.tmux.output("display-message", "-p", "#{socket_path}")
	socketPath = strings.TrimSpace(socketPath)
	if err != nil || socketPath == "" {
		logger.Warn("reed: could not read the server's socket path, pinning no session-switch binding", "socket", e.Socket(), "err", err)
		return bindingLines{}
	}
	tmuxPath, err := exec.LookPath(e.cfg.Tmux)
	if err == nil {
		tmuxPath, err = filepath.Abs(tmuxPath)
	}
	if err != nil {
		logger.Warn("reed: could not resolve the tmux binary, pinning no session-switch binding", "tmux", e.cfg.Tmux, "err", err)
		return bindingLines{}
	}
	sh := shell.ForGOOS()
	var lines bindingLines
	if slackToggle, ok := composeSlackToggleCommand(sh, e.executablePath, socketPath, tmuxPath); ok {
		lines.slackToggle = slackToggle
	}
	if remoteControlClick, ok := composeRemoteControlClickCommand(sh, e.executablePath, socketPath, tmuxPath); ok {
		lines.remoteControlClick = remoteControlClick
	}
	if autonomyClick, ok := composeAutonomyClickCommand(sh, e.executablePath, socketPath, tmuxPath); ok {
		lines.autonomyClick = autonomyClick
	}
	if farmClick, ok := composeFarmClickCommand(sh, e.executablePath, socketPath, tmuxPath); ok {
		lines.farmClick = farmClick
	}
	if runtime.GOOS != "windows" {
		if clipboard, ok := composeCopyCommand(sh, e.executablePath, socketPath, tmuxPath); ok {
			lines.clipboard = clipboard
		}
		if markingCopy, ok := composeMarkingCopyCommand(sh, e.executablePath, socketPath, tmuxPath); ok {
			lines.markingCopy = markingCopy
		}
	}
	prev, prevOK := composeSwitchCommand(sh, e.executablePath, false, socketPath, tmuxPath)
	next, nextOK := composeSwitchCommand(sh, e.executablePath, true, socketPath, tmuxPath)
	follow, followOK := composeFollowCommand(sh, e.executablePath, socketPath, tmuxPath)
	button, buttonOK := composeButtonCommand(sh, e.executablePath, socketPath, tmuxPath)
	if prevOK && nextOK && followOK && buttonOK {
		lines.switchPrev, lines.switchNext, lines.follow, lines.button = prev, next, follow, button
	}
	return lines
}
