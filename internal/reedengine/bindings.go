// bindings.go declares the server-wide key and mouse bindings of reed's navigation.
// They are the four Alt keys and the left click on the status bar.
// Alt+Up and Alt+Down step across windows in index order,
// and a left click on the shell button returns to the strands' window.
// The click dispatches on the shell, window and session ranges.
// It also dispatches on the follow button, the Slack toggles, the RC button and the autonomy buttons.
// So it does on the farm field, the tenting buttons and the button ranges.
// The builder is pure.
// pinBindingsLocked issues its argvs, each non-fatal.
// Its caller is the geometry pin path that boot and the attach pre-flight run.
// The pin stamps the server with the build that made it.
// Every op under the blocking op lock re-pins when the stamp is absent or unparseable.
// It also re-pins when another build's stamp has a commit time not after the running build's,
// so a deploy reaches a running server at its first reed op.
// That re-pin also gives every session pinned to another count of status lines this build's count.
// Alt+Up, Alt+Down and the shell and window clicks write the follow state off.
// The follow button toggles it.
// @lym_follow is the one option these bindings write that a Go decision reads.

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
	// hiddenWindowCondition is true in a window a step landed on that carries @lym_hidden.
	hiddenWindowCondition = "#{@lym_hidden}"

	// viewWindowID expands, at click time, to the id of the window carrying @lym_strands, and to nothing when no window does.
	viewWindowID = "#{W:#{?#{@lym_strands},#{window_id},}}"

	// selectStrandsWindowCommand selects the strands' window, and does nothing when no window carries the marker.
	// It is expanded by run-shell -C at click time.
	selectStrandsWindowCommand = "run-shell -C \"#{?" + viewWindowID + ",select-window -t " + viewWindowID + ",}\""

	// shellClickCommand selects the strands' window, the shell window.
	shellClickCommand = selectStrandsWindowCommand
)

// followCommandOption is the server-global user option holding the shell line the follow button runs.
// The button reads it through `#{E:...}` inside run-shell, which keeps the composed line out of tmux's nested command-string quoting.
const followCommandOption = "@lym_follow_command"

// buttonCommandOption is the server-global user option holding the shell line a click on a button range runs.
// The click reads it through `#{E:...}` inside run-shell, like followCommandOption.
const buttonCommandOption = "@lym_button_command"

// slackToggleCommandOption is the server-global user option holding the shell line a click on a Slack toggle runs.
// The click reads it through `#{E:...}` inside run-shell, like followCommandOption.
const slackToggleCommandOption = "@lym_slack_toggle_command"

// slackToggleCondition is true for a click on either Slack toggle.
const slackToggleCondition = "#{||:#{==:#{mouse_status_range}," + slackToggleRange + "},#{==:#{mouse_status_range}," + awayToggleRange + "}}"

// remoteControlClickCommandOption is the server-global user option holding the shell line a click on the RC button runs.
// The click reads it through `#{E:...}` inside run-shell, like followCommandOption.
const remoteControlClickCommandOption = "@lym_rc_click_command"

// autonomyClickCommandOption is the server-global user option holding the shell line a click on an autonomy button runs.
// The click reads it through `#{E:...}` inside run-shell, like followCommandOption.
const autonomyClickCommandOption = "@lym_autonomy_click_command"

// autonomyButtonCondition is true for a click on any autonomy button.
const autonomyButtonCondition = "#{m:" + autonomyButtonPrefix + "*,#{mouse_status_range}}"

// farmClickCommandOption is the server-global user option holding the shell line a click on the farm field runs.
// The click reads it through `#{E:...}` inside run-shell, like followCommandOption.
const farmClickCommandOption = "@lym_farm_click_command"

// tentingClickCommandOption is the server-global user option holding the shell line a click on a tenting button runs.
// The click reads it through `#{E:...}` inside run-shell, like followCommandOption.
const tentingClickCommandOption = "@lym_tenting_click_command"

// tentingButtonCondition is true for a click on any tenting button, and false for one on the n/a word.
const tentingButtonCondition = "#{||:#{==:#{mouse_status_range}," + TentingButtonOn + "},#{||:#{==:#{mouse_status_range}," +
	TentingButtonShim + "},#{==:#{mouse_status_range}," + TentingButtonOff + "}}}"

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

// bindingArgvs returns the argvs of the Alt keys and the status click, each in the root table.
// Every argv is a `bind-key -n`.
// switchPrev and switchNext are the shell lines run-shell runs for M-Left and M-Right;
// an empty one leaves its key unbound.
// followJump reports that the follow button's jump line is pinned in followCommandOption.
// A click that turns follow on then runs it.
// M-Down and M-Up write follow off, then step to the next and previous window with tmux's own wrap, in every window,
// and the step then goes on if it landed on a window carrying @lym_hidden.
// The write comes first so it lands also when the step wraps onto the current window.
// Hidden windows sit after the shell window, so one conditional step reaches a visible window.
// Forward, the step lands on the session's first window, the lowest-index overview;
// back, it lands on the strands' window, the shell.
// The status click and each step are dispatched by chained commands, joined by tmux's escaped `\;` separator argument;
// only one range type matches a click.
// The click dispatch ends in the follow button's branch.
// When buttonClick holds, a click on a range named by buttonRangePrefix runs the button branch.
// That branch runs the line pinned in buttonCommandOption, resolved through the session's own options.
// When slackClick holds, a click on a Slack toggle then runs the line pinned in slackToggleCommandOption the same way.
// When remoteControlClick holds, a click on the RC button then runs the line pinned in remoteControlClickCommandOption.
// When autonomyClick holds, a click on an autonomy button then runs the line pinned in autonomyClickCommandOption.
// When farmClick holds, a click on the farm field then runs the line pinned in farmClickCommandOption.
// When tentingClick holds, a click on any tenting button then runs the line pinned in tentingClickCommandOption.
// Each reports that its line is pinned; when false its branch is not bound.
func bindingArgvs(switchPrev, switchNext string, followJump, buttonClick, slackClick, remoteControlClick, autonomyClick, farmClick, tentingClick bool) [][]string {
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
		click = append(click, `\;`, "if-shell", "-F", autonomyButtonCondition, `run-shell -b "#{E:`+autonomyClickCommandOption+`}"`)
	}
	if farmClick {
		click = append(click, `\;`, "if-shell", "-F", "#{==:#{mouse_status_range},"+farmFieldRange+"}", `run-shell -b "#{E:`+farmClickCommandOption+`}"`)
	}
	if tentingClick {
		click = append(click, `\;`, "if-shell", "-F", tentingButtonCondition, `run-shell -b "#{E:`+tentingClickCommandOption+`}"`)
	}
	return append(argvs, click)
}

// pinGlobalLineLocked sets the server-global option to line, or unsets it when line is empty,
// so a stale line never outlives the binary that pinned it.
// A failure is logged via logger.Warn naming what the line is for.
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

// pinBindingsLocked issues the navigation bindings on the server.
// Each call's failure is logged via logger.Warn and ignored.
// No GOOS branch guards it, since psmux may refuse some or all of them.
// An unresolvable executable, socket path or tmux path logs a named warning.
// Then M-Left and M-Right stay unbound and the follow button goes without its jump; the other bindings are still pinned.
// The follow jump line is set in followCommandOption when it resolves and unset otherwise,
// so a stale line never outlives the binary that pinned it.
// The button click line is set in buttonCommandOption and unset the same way.
// The Slack toggle click line in slackToggleCommandOption is set and unset the same way.
// The RC click line in remoteControlClickCommandOption is too, and the RC button is not drawn while it is unset.
// So are the autonomy buttons' click line in autonomyClickCommandOption and the farm field's in farmClickCommandOption.
// So is the tenting buttons' in tentingClickCommandOption.
// This binary's build stamp is then set in bindingsBuildOption, ahead of the bindings themselves.
// It is unset for a binary with no VCS stamp.
// Assumes the op lock is already held.
func (e *Engine) pinBindingsLocked() {
	lines := e.bindingLinesLocked()
	e.pinGlobalLineLocked(followCommandOption, lines.follow, "the follow jump line")
	e.pinGlobalLineLocked(buttonCommandOption, lines.button, "the button click line")
	e.pinGlobalLineLocked(slackToggleCommandOption, lines.slackToggle, "the Slack toggle click line")
	e.pinGlobalLineLocked(remoteControlClickCommandOption, lines.remoteControlClick, "the RC click line")
	e.pinGlobalLineLocked(autonomyClickCommandOption, lines.autonomyClick, "the autonomy click line")
	e.pinGlobalLineLocked(farmClickCommandOption, lines.farmClick, "the farm field's click line")
	e.pinGlobalLineLocked(tentingClickCommandOption, lines.tentingClick, "the tenting click line")
	if stamp := bindingsBuildStamp(e.build); stamp != "" {
		if err := e.tmux.run("set-option", "-g", bindingsBuildOption, stamp); err != nil {
			logger.Warn("reed: failed to stamp the bindings' build", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		}
	} else if err := e.tmux.run("set-option", "-gu", bindingsBuildOption); err != nil {
		logger.Warn("reed: failed to unset the bindings' build stamp", "socket", e.Socket(), "session", e.SessionName(), "err", err)
	}
	for _, argv := range bindingArgvs(lines.switchPrev, lines.switchNext, lines.follow != "", lines.button != "", lines.slackToggle != "", lines.remoteControlClick != "", lines.autonomyClick != "", lines.farmClick != "", lines.tentingClick != "") {
		if err := e.tmux.run(argv...); err != nil {
			logger.Warn("reed: failed to pin a key binding", "socket", e.Socket(), "session", e.SessionName(), "binding", argv[2], "err", err)
		}
	}
}

// repinStaleBindingsLocked re-pins the global status formats and the navigation bindings another build pinned.
// It also re-pins the status line count of every session another build pinned to a different count.
// The formats are server-wide, but each session draws only as many lines as its own count.
// It acts only when `bindingsStale` finds the stamp in `bindingsBuildOption` stale against this binary.
// A binary with no VCS stamp reads nothing.
// A failed read, for example when no server is up, is logged at Debug and pins nothing.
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
// Off Windows a session an operator tmux config created is not listed, so its own bar is left alone.
// A failed listing or pin is logged via logger.Warn and ignored.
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

// bindingLines holds the shell lines the bindings run; an empty one is not pinned.
type bindingLines struct {
	// switchPrev and switchNext are the lines of M-Left and M-Right, and follow the follow button's jump.
	switchPrev, switchNext, follow string
	// button is the line of a click on a button range.
	button string
	// slackToggle is the line of a click on a Slack toggle.
	slackToggle string
	// remoteControlClick is the line of a click on the RC button.
	remoteControlClick string
	// autonomyClick is the line of a click on an autonomy button.
	autonomyClick string
	// farmClick is the line of a click on the farm field.
	farmClick string
	// tentingClick is the line of a click on a tenting button.
	tentingClick string
}

// bindingLinesLocked returns the shell lines of the bindings.
// Every line is empty when the socket path or the tmux path cannot be resolved.
// The switch, follow and button lines are empty together when this binary cannot be resolved.
// The Slack toggle, RC, autonomy, farm and tenting click lines are each empty when it cannot be composed.
// That holds under a test binary, and the other lines are still returned then.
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
	if tentingClick, ok := composeTentingClickCommand(sh, e.executablePath, socketPath, tmuxPath); ok {
		lines.tentingClick = tentingClick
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
