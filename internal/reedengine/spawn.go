// spawn.go launches a strand's command in a fresh pane.
// It also initializes state for a fresh worktree, and holds the reconcile, apply and persist step.

package reedengine

import (
	"fmt"
	"runtime"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shell"
)

// validateSplitCreatedNewPane returns an error unless paneID is new, absent from preSplitLive.
// A split-window on Windows fails silently on a pane too small to split and prints an existing pane's id.
// Accepting that id would bind two owners to one pane.
func validateSplitCreatedNewPane(paneID string, preSplitLive []LivePane, target string) error {
	if paneID == "" || liveIDSet(preSplitLive)[paneID] {
		return fmt.Errorf("split-window created no new pane (got %q; target %s likely too small to split)", paneID, target)
	}
	return nil
}

// sendKeysLiteralArg returns the argument that tmux send-keys -l must receive so that text types verbatim.
// tmux parses a dash-leading argument as a flag and silently drops it, so a dash-leading text gets a leading space.
func sendKeysLiteralArg(text string) string {
	if strings.HasPrefix(text, "-") {
		return " " + text
	}
	return text
}

// launchStrandLocked reconciles the session's panes, creates a fresh pane for s, and runs launchCmd in it.
// The pane goes in a window of its own, or in its group's shared window.
// It moves the pane's shell into its memory-capped scope before anything is typed.
// It sets the title lock and the pane options.
// It sets only s.PaneID; Live is derived from pane binding downstream.
// It also binds the strand's identity record, when this engine owns one, to the new pane and its shell's pid.
//
// In the pane, `lym` resolves to the spawning binary, and LYM_BIN, LYM_STRAND_NAME and LYM_PARENT are exported.
// LYM_STRAND_NAME is the strand's stored name, and LYM_PARENT comes from the geometry.
// The variables that the geometry's PaneEnv supplies are exported ahead of launchCmd, read afresh at each launch.
// The strand's launch script is written anew on every launch.
// When the launch line cannot be typed, it ends the new pane again and leaves s bound to no pane.
//
// It does not save st.
// Do not call SaveState here: on the add path st holds a half-added strand record,
// and saving it turns a clean failure into a phantom strand that a later resume would try to launch.
func (e *Engine) launchStrandLocked(st *ReedState, s *Strand, launchCmd string) error {
	live, windows, err := e.listReconcilePanesLocked(st)
	if err != nil {
		return fmt.Errorf("list panes: %w", err)
	}

	if _, err := e.reconcileLocked(st, live, windows); err != nil {
		return fmt.Errorf("reconcile: %w", err)
	}

	previousPaneID := s.PaneID
	paneID, err := e.createOwnWindowPaneLocked(st, s)
	if err != nil {
		return err
	}

	s.PaneID = paneID
	e.killReplacedOwnWindowPaneLocked(previousPaneID, paneID)
	// The cap comes before anything is typed into the pane, so every process the launch starts runs under it.
	panePID, uncapped := e.capPaneMemoryLocked(paneID, s)
	if uncapped != nil {
		logUncappedPane(paneID, panePID, s, uncapped)
	}
	e.bindStrandIdentityLocked(s.GUID, paneID, panePID)
	// Both title commands only mirror the display: allow-set-title off stops the agent inside from overwriting the name.
	// No lookup or delivery resolves through a title, so a failure of either costs display only and never fails the launch.
	// A tmux that predates allow-set-title skips the option, and the version probe has already logged that fallback once.
	if !e.tmux.lacksAllowSetTitle() {
		if err := e.tmux.run("set-option", "-p", "-t", paneID, "allow-set-title", "off"); err != nil {
			logger.Warn("reed: could not turn off allow-set-title, the pane title may drift", "strand", s.GUID, "pane", paneID, "err", err)
		}
	}
	if err := e.tmux.run("select-pane", "-t", paneID, "-T", s.Name); err != nil {
		logger.Warn("reed: could not set the pane title", "strand", s.GUID, "pane", paneID, "name", s.Name, "err", err)
	}
	e.setStrandPaneOptionsLocked(paneID, *s)
	// launchCmd is built in the shell.ForGOOS() dialect, so the composed line must use that dialect too.
	// A launch script that cannot be written, or whose directory cannot be resolved,
	// leaves the composed line itself as the payload, so the pane still launches.
	sh := shell.ForGOOS()
	launchCmd = sh.Chain(e.paneEnvExports(sh, s.GUID), launchCmd)
	composedLine := composePaneLaunchLine(sh, e.executablePath, launchCmd, s.GUID, s.Name, e.geom.ParentName)
	payload := composedLine
	launchDir, launchDirErr := e.launchScriptDir()
	if launchDirErr != nil {
		logger.Warn("reed: could not resolve the launch script directory, sending the full launch line", "strand", s.GUID, "err", launchDirErr)
	} else {
		payload = stageLaunchScript(sh, launchDir, s.GUID, composedLine)
	}
	if err := e.typeLaunchPayloadLocked(sh, paneID, s.GUID, payload, launchDir, launchDirErr); err != nil {
		var roots []int
		if panePID > 0 {
			roots = []int{panePID}
		}
		e.killPaneAndReapLocked(paneID, roots)
		e.clearIdentityBindingsLocked([]string{s.GUID})
		s.PaneID = ""
		return err
	}
	return nil
}

// typeLaunchPayloadLocked types payload, the launch line of the strand guid, into paneID and submits it.
// It types nothing when payload holds a control character.
// launchDir is the launch script directory, or launchDirErr why it could not be resolved, which the refusal names.
func (e *Engine) typeLaunchPayloadLocked(sh shell.Shell, paneID, guid, payload, launchDir string, launchDirErr error) error {
	// Typed text reaches the shell's line editor, where a control character such as C-u edits the line, quoted or not.
	// The payload is built from the strand's record, which lies within reach of the session the strand ran.
	if strings.IndexFunc(payload, unicode.IsControl) >= 0 {
		wayForward := "remove the strand with `lym reed remove` and start it again"
		switch {
		case !isPlainFileName(guid):
			// No script is ever written for such a GUID, so only the removal helps.
		case launchDirErr != nil:
			wayForward = fmt.Sprintf("fix why the launch script directory could not be resolved (%v), or %s", launchDirErr, wayForward)
		default:
			wayForward = fmt.Sprintf("make the launch script directory %q writable if it is not, or %s", launchDir, wayForward)
		}
		return fmt.Errorf("strand %q has a launch line holding a control character, which is unsafe to type into a pane; way forward: %s", guid, wayForward)
	}
	// The payload goes as a literal string (-l), so tmux reads no part of it as a key name such as "Enter" or "C-c".
	// It also never splits the payload on an embedded ';'.
	// The launch command is opaque to tmux: it may be an arbitrary PowerShell command chain.
	// The dialect's discard-line key goes first.
	// Input that reaches the booting pane before the payload would otherwise prefix the launch line and break it.
	// Such input includes a viewer's keystrokes or a terminal reply that arrives while a window switch lands on the pane.
	if key := sh.DiscardLineKey(); key != "" {
		if err := e.tmux.run("send-keys", "-t", paneID, key); err != nil {
			return fmt.Errorf("discard the pane's pending input: %w", err)
		}
	}
	if err := e.tmux.run("send-keys", "-t", paneID, "-l", sendKeysLiteralArg(payload)); err != nil {
		return fmt.Errorf("send launch command: %w", err)
	}
	if err := e.tmux.run("send-keys", "-t", paneID, "Enter"); err != nil {
		return fmt.Errorf("submit launch command: %w", err)
	}
	return nil
}

// killReplacedOwnWindowPaneLocked kills the pane that a relaunched own-window strand held before newPaneID replaced it.
// It kills only when the session still lists that pane in an own window, and ends the processes below it too.
// Call it only after the new pane exists, so that a shared window holding only the old pane is never ended mid-launch.
// An empty or unchanged previous pane is left alone.
// A failure is logged and never fails the launch.
func (e *Engine) killReplacedOwnWindowPaneLocked(previousPaneID, newPaneID string) {
	if previousPaneID == "" || previousPaneID == newPaneID {
		return
	}
	windows, err := e.tmux.listWindowPanes(e.SessionName())
	if err != nil {
		logger.Warn("reed: could not list panes to find the replaced pane", "socket", e.Socket(), "session", e.SessionName(), "pane", previousPaneID, "err", err)
		return
	}
	for _, w := range windows {
		if w.PaneID != previousPaneID || !w.Own {
			continue
		}
		e.killPaneAndReapLocked(previousPaneID, alivePanePIDs([]string{previousPaneID}, []LivePane{w.livePane()}))
		return
	}
}

// killPaneAndReapLocked kills paneID and waits until roots, the pids of its processes, and all below them have ended.
// A process still up after the engine's reap timeout is force-killed.
// A failed kill is logged and reaps nothing.
func (e *Engine) killPaneAndReapLocked(paneID string, roots []int) {
	targets := e.reapTargetsBelow(roots)
	if err := e.tmux.run("kill-pane", "-t", paneID); err != nil {
		logger.Warn("reed: could not kill a pane", "socket", e.Socket(), "session", e.SessionName(), "pane", paneID, "err", err)
		return
	}
	reapPaneChildren(targets, e.reapTimeout)
}

// createOwnWindowPaneLocked creates the pane of an own-window strand and returns its id.
// A strand with no window group gets a window of its own named by its role.
// A grouped strand's placement opens the group's shared window, joins it, or gives it a window of its own.
// It stores the group's record in st, which the caller persists with the strand.
// A shared window's panes are laid out evenly side by side after a new pane joins or opens it,
// and its resize hook is pinned to lay it out evenly again whenever the window resizes.
func (e *Engine) createOwnWindowPaneLocked(st *ReedState, s *Strand) (string, error) {
	group := s.Display.Window
	if group == "" {
		return e.openOwnWindowLocked(st, s, strandLabel(s.Name), "")
	}

	// Listed here, after any head reconcile that ended an own window,
	// so the plan and the join read the current windows.
	windows, err := e.tmux.listWindowPanes(e.SessionName())
	if err != nil {
		return "", fmt.Errorf("list windows: %w", err)
	}
	count, groupWindow := groupLiveCount(st.Strands, group, s.GUID, windows)
	placement, record, err := planOwnWindowPlacement(st.WindowGroups, s.Display, e.cfg.WindowShareMax, count, groupWindow)
	if err != nil {
		return "", err
	}
	if st.WindowGroups == nil {
		st.WindowGroups = make(map[string]WindowGroup)
	}
	st.WindowGroups[group] = record

	if placement == placeApart {
		return e.openOwnWindowLocked(st, s, strandLabel(s.Name), "")
	}

	var paneID string
	if placement == placeJoinShared {
		paneID, err = e.joinGroupWindowLocked(groupWindow, windows)
	} else {
		paneID, err = e.openOwnWindowLocked(st, s, group, group)
	}
	if err != nil {
		return "", err
	}
	if err := e.tmux.run("select-layout", "-t", paneID, sharedWindowLayout); err != nil {
		logger.Warn("reed: could not lay out the shared window", "strand", s.GUID, "pane", paneID, "layout", sharedWindowLayout, "err", err)
	}
	e.pinEvenLayoutOnResizeLocked(paneID)
	return paneID, nil
}

// joinGroupWindowLocked splits a new pane in beside the first listed pane of the group window groupWindow.
// It returns the new pane's id.
// The group window's active pane stays where it is,
// and a joiner never takes focus from an operator viewing the window.
func (e *Engine) joinGroupWindowLocked(groupWindow string, windows []windowPane) (string, error) {
	var members []LivePane
	for _, w := range windows {
		if w.WindowID == groupWindow {
			members = append(members, w.livePane())
		}
	}
	if len(members) == 0 {
		return "", fmt.Errorf("group window %s lists no pane to split", groupWindow)
	}
	target := members[0].ID
	out, err := e.tmux.output("split-window", "-d", "-h", "-t", target, "-c", e.geom.PaneCwd, "-P", "-F", "#{pane_id}")
	if err != nil {
		return "", fmt.Errorf("split group window: %w", err)
	}
	paneID := strings.TrimSpace(out)
	if err := validateSplitCreatedNewPane(paneID, members, target); err != nil {
		return "", err
	}
	return paneID, nil
}

// newWindowLocked creates a detached window and returns new-window's output.
// placement holds the arguments that place the window, and argv the remaining new-window arguments, with no -t.
// With an empty placement the window opens in this engine's session.
// On Windows the placement is best-effort: the window may open without it.
// A placed call that got no answer in time is an error on every platform, since its window may still open.
func (e *Engine) newWindowLocked(placement []string, argv []string) (string, error) {
	plain := append([]string{"new-window", "-d", "-t", exactSessionWindowTarget(e.SessionName())}, argv...)
	if len(placement) == 0 {
		return e.tmux.output(plain...)
	}
	placed := append(append([]string{"new-window", "-d"}, placement...), argv...)
	out, err := e.tmux.output(placed...)
	if err != nil && !isUnanswered(err) && runtime.GOOS == "windows" {
		logger.Debug("reed: the multiplexer refused a placed new-window, opening it in the plain form", "socket", e.Socket(), "session", e.SessionName(), "placement", placement, "err", err)
		return e.tmux.output(plain...)
	}
	return out, err
}

// openOwnWindowLocked opens a detached window for s named name and returns the id of its pane.
// Opening the window leaves the client's current window and active pane where they are.
// An own-window strand's window is selected only when it takes the viewer:
// a Focus display, or, unless it sets KeepViewer, a session whose follow state reads on.
// Any own-window strand's window also takes a viewer who stands on the paused window.
// It takes one who stands on the shell window and typed nothing there too.
// A window selected here carries no @lym_unseen.
// The window it opens never changes the follow state.
// An overview window is never selected here.
// It is placed behind every earlier agent window and before the shell window,
// and a relaunch keeps the place of the window its old pane was in.
// Its pane runs the default login shell.
// An overview strand's window is named by its display's Title, or by the name "overview" when that is empty.
// It opens after the last overview window whose order key is not higher than its own.
// Failing that, it opens before the lowest-index window.
// It carries the own marker and the overview marker, but neither @strand_color nor @lym_unseen.
// A non-empty group is recorded on the window, which identifies it as that group's shared window.
// A window option that fails to set is logged and never fails the open.
// Reconcile never ends a window that lacks the own marker.
func (e *Engine) openOwnWindowLocked(st *ReedState, s *Strand, name, group string) (string, error) {
	e.ensureShellWindowLocked(st)
	var shellWindow, previousWindow string
	windowByPane, err := e.tmux.listSessionPaneWindows(e.SessionName())
	if err != nil {
		logger.Debug("reed: could not list the session's panes to place the new window", "socket", e.Socket(), "session", e.SessionName(), "err", err)
	} else {
		shellWindow, _ = shellWindowOf(st, windowByPane)
		previousWindow = windowByPane[s.PaneID]
	}
	windows, err := e.tmux.listSessionWindows(e.SessionName())
	if err != nil {
		logger.Debug("reed: could not list the session's windows to place the new window", "socket", e.Socket(), "session", e.SessionName(), "err", err)
	}
	if _, listed := findSessionWindow(windows, shellWindow); !listed {
		logger.Debug("reed: no shell window is listed, placing the new window after the last one", "socket", e.Socket(), "session", e.SessionName())
	}
	overview := isOverview(s.Display)
	placement := ownWindowInsertArgs(windows, shellWindow, previousWindow)
	selectNew := false
	if overview {
		name = overviewWindowTitle(s.Display)
		placement = overviewWindowInsertArgs(windows, overviewWindowKeys(st.Strands, windowByPane), s.Display.Order)
	} else {
		selectNew = e.newAgentWindowTakesViewerLocked(s.Display) || e.viewerOnUntouchedShellLocked(st, shellWindow) || e.viewerOnPausedWindowLocked()
	}
	out, err := e.newWindowLocked(placement,
		[]string{"-P", "-F", "#{pane_id} #{window_id}", "-n", name, "-c", e.geom.PaneCwd})
	if err != nil {
		return "", fmt.Errorf("new window: %w", err)
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return "", fmt.Errorf("new-window created no usable window (got %q)", strings.TrimSpace(out))
	}
	paneID, windowID := fields[0], fields[1]

	e.markOwnWindowLocked(s, windowID, overview, !selectNew, group)
	if selectNew {
		if err := e.tmux.run("select-window", "-t", windowID); err != nil {
			logger.Warn("reed: could not select the new agent window", "strand", s.GUID, "window", windowID, "err", err)
		}
	}

	logger.Info("reed: opened own window", "socket", e.Socket(), "session", e.SessionName(), "strand", s.GUID, "window", windowID, "pane", paneID, "name", name)
	return paneID, nil
}

// markOwnWindowLocked sets the own-window options on windowID, the window of s's pane:
// the own marker always, and then the overview marker for an overview window.
// Any other window gets the strand's @strand_color and, off Windows, @lym_unseen when unseen is set;
// a non-empty group is recorded on the window.
// A window option that fails to set is logged and never fails the step.
// Reconcile never ends a window that lacks the own marker.
func (e *Engine) markOwnWindowLocked(s *Strand, windowID string, overview, unseen bool, group string) {
	setOption := func(option, value string) {
		if err := e.tmux.run("set-option", "-w", "-t", windowID, option, value); err != nil {
			logger.Warn("reed: could not set an own-window option", "strand", s.GUID, "window", windowID, "option", option, "err", err)
		}
	}
	setOption(ownWindowOption, "1")
	if overview {
		setOption(overviewWindowOption, "1")
	} else {
		if color, ok := e.segmentColor(s.Segment); ok {
			if tmuxColor, ok := segmentcolor.TmuxColor(color); ok {
				setOption("@strand_color", tmuxColor)
			}
		}
		if runtime.GOOS != "windows" && unseen {
			setOption(unseenWindowOption, "1")
		}
	}
	if group != "" {
		setOption(groupWindowOption, group)
	}
}

// loadOrInitStateLocked loads or initializes a ReedState stamped with
// the engine's server/socket/session identity for a fresh worktree.
// The two identity fields are re-stamped on every load, not only at init.
// They are only an on-disk forensic diagnostic, which must record the identity reed drives now:
// a renamed worktree carries its .lym state along, but its session name changes with the directory.
// It does not save the state; the caller does.
func (e *Engine) loadOrInitStateLocked() (*ReedState, error) {
	st, err := LoadState(e.stateDir())
	if err != nil {
		// Passed through bare: LoadState's corrupt-file error already names the file and both
		// remedies, and a "load state:" prefix in front of that would only bury the diagnosis.
		return nil, err
	}
	if st == nil {
		st = &ReedState{}
	}
	st.Socket = e.Socket()
	st.Session = e.SessionName()

	// The told session is already up here, so the generation probe always has a session to ask about.
	if err := e.adoptPaneGenerationLocked(st); err != nil {
		return nil, err
	}

	// A table whose pane bindings contradict each other must be repaired before it is read,
	// on every load and not only after a rebirth.
	// Corrupt tables arrive between boots, from a restored backup or a hand-edited file.
	// Unrepaired, they would reach select-layout, where tmux answers the contradiction by destroying panes.
	// See clearConflictingPaneBindings for the shapes it repairs.
	if cleared := clearConflictingPaneBindings(st); len(cleared) > 0 {
		// The clear is in memory only, so a repeat of the same cleared set logs at Debug.
		logClear := logger.Debug
		if e.stateLoadNotices.conflictClearIsNew(cleared) {
			logClear = logger.Warn
		}
		logClear("reed: cleared strand pane bindings that named a pane another owner already claims",
			"socket", e.Socket(), "session", e.SessionName(), "strands", cleared)
	} else {
		e.stateLoadNotices.forgetConflictClear()
	}
	return st, nil
}

// reconcileApplyPersistLocked reconciles dead pane bindings, persists the state, and returns the current panes.
func (e *Engine) reconcileApplyPersistLocked(st *ReedState) ([]LivePane, error) {
	live, windows, err := e.listReconcilePanesLocked(st)
	if err != nil {
		return nil, fmt.Errorf("list panes: %w", err)
	}

	killed, err := e.reconcileLocked(st, live, windows)
	if err != nil {
		return nil, fmt.Errorf("reconcile: %w", err)
	}
	if len(killed) > 0 {
		// The kill-pane calls above changed the pane set,
		// so the returned panes must be enumerated after them.
		live, err = e.listStrandPanes(st)
		if err != nil {
			return nil, fmt.Errorf("list panes after reconcile: %w", err)
		}
	}

	if err := SaveState(e.stateDir(), st); err != nil {
		return nil, fmt.Errorf("save state: %w", err)
	}

	return live, nil
}
