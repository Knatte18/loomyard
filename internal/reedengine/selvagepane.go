// selvagepane.go holds the Selvage-specific code of this package:
// the pane's create and heal lifecycle, the reconcile exemption policy and the strand-claim seed.
// Other files in the package carry no Selvage logic of their own.

package reedengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// reapPolicy answers the Selvage questions of a reconcile pass.
// It reports whether a pane is exempt from the dead-pane kill and whether it is exempt from the untracked-pane reap.
// It also reports whether the Selvage pane's own state authorizes the untracked reap to run at all.
// The zero value has an empty pane id and reports not-alive, matching a state with no Selvage pane recorded.
type reapPolicy struct {
	paneID string
	alive  bool
}

// newReapPolicy returns the reap policy for a reconcile pass,
// built from st's recorded Selvage pane id and the current live panes in live.
func newReapPolicy(st *ReedState, live []LivePane) reapPolicy {
	policy := reapPolicy{paneID: st.SelvagePaneID}
	if policy.paneID == "" {
		return policy
	}
	for _, p := range live {
		if p.ID == policy.paneID && !p.Dead {
			policy.alive = true
			break
		}
	}
	return policy
}

// exemptFromDeadKill reports whether paneID is Selvage's own pane, which the dead-pane kill must never take.
// Nothing outside up/resume rebuilds Selvage.
// Killing a pane_dead=1 Selvage here would leave the session without its always-on operator console.
// It would leave a stale SelvagePaneID in place until the next up/resume.
// A kept Selvage corpse stays enumerable, so the next up/resume can heal it.
func (p reapPolicy) exemptFromDeadKill(paneID string) bool {
	return p.paneID != "" && p.paneID == paneID
}

// exemptFromUntrackedReap reports whether paneID is Selvage's own pane, which the untracked reap must never kill.
// This holds whether or not Selvage is alive: presence alone exempts it, a corpse included.
// Whether killing anything else is allowed is a separate question, answered by the aliveness of the Selvage pane.
// The two must not be folded together.
func (p reapPolicy) exemptFromUntrackedReap(paneID string) bool {
	// The non-empty guard is explicit rather than relying on a live pane id never being the empty string.
	return p.paneID != "" && p.paneID == paneID
}

// authorizesReap reports whether an alive Selvage pane authorizes the untracked-pane reap to run.
// Killing an alive pane at worst corpses it under remain-on-exit,
// so the surviving Selvage always keeps the session alive.
// The reap also runs on paths that never heal Selvage.
// A dead-but-present Selvage must therefore not authorize reaping the session's only alive pane.
func (p reapPolicy) authorizesReap() bool {
	return p.paneID != "" && p.alive
}

// seedSelvageClaim adds st's Selvage pane id to claimed when it is non-empty.
// A strand may never own Selvage's pane,
// so claimed must be seeded with Selvage's own binding before any strand's pane id is considered.
func seedSelvageClaim(st *ReedState, claimed map[string]bool) {
	if st.SelvagePaneID != "" {
		claimed[st.SelvagePaneID] = true
	}
}

// clearSelvagePaneBinding clears st's Selvage pane binding,
// so that a reborn or foreign session incarnation's reused pane id is never mistaken for the still-live Selvage pane.
// It is the single writer of that clear.
func clearSelvagePaneBinding(st *ReedState) {
	st.SelvagePaneID = ""
}

// ensureSelvagePaneLocked ensures Selvage exists and is alive.
// It (re)creates Selvage when it is missing, dead, or gone.
// Selvage is separate from strands and must land physically bottom-most.
// Selvage gets a new window of its own when the shell window of the recorded Selvage is gone.
// It also does when none is recorded or marked and the current window is an own window.
func (e *Engine) ensureSelvagePaneLocked(st *ReedState) error {
	session := e.SessionName()
	window, found, err := e.tmux.shellWindow(session, st)
	if err != nil {
		return fmt.Errorf("find the shell window: %w", err)
	}
	if !found {
		// With a Selvage pane on record the shell window was closed, and the current window may be an agent's.
		if st.SelvagePaneID != "" {
			return e.openSelvageWindowLocked(st)
		}
		// With none on record, an unmarked current window is taken as the shell window, and an own window never is.
		own, err := e.currentWindowIsOwnLocked()
		if err != nil {
			return err
		}
		if own {
			return e.openSelvageWindowLocked(st)
		}
		window = exactSessionWindowTarget(session)
	}
	live, err := e.tmux.listPanes(window)
	if err != nil {
		return fmt.Errorf("list panes: %w", err)
	}

	if len(live) == 0 {
		// A zero-pane husk cannot host a split, and an empty slice would panic below.
		// Husks are killed before this step,
		// so reaching this means the session emptied between the two probes: an error, not an invariant.
		return fmt.Errorf("session %s has no panes to split Selvage from", session)
	}

	if st.SelvagePaneID != "" && aliveIDSet(live)[st.SelvagePaneID] {
		// Aliveness, not mere presence, is the check.
		// A dead-but-present Selvage corpse must be healed here, not mistaken for a working Selvage.
		return nil
	}

	return e.replaceSelvagePaneLocked(st, window, live)
}

// currentWindowIsOwnLocked reports whether the session's current window carries the own-window marker.
func (e *Engine) currentWindowIsOwnLocked() (bool, error) {
	session := e.SessionName()
	out, err := e.tmux.output("display-message", "-p", "-t", exactSessionWindowTarget(session), "#{"+ownWindowOption+"}")
	if err != nil {
		return false, fmt.Errorf("read the own-window marker of the current window in session %s: %w", session, err)
	}
	return strings.TrimSpace(out) == "1", nil
}

// replaceSelvagePaneLocked splits a new Selvage pane into window, records it in st and ends a dead predecessor there.
// live lists the panes of window and must be non-empty.
func (e *Engine) replaceSelvagePaneLocked(st *ReedState, window string, live []LivePane) error {
	session := e.SessionName()

	// A dead-but-present Selvage corpse is killed before the replacement is split,
	// so its bottom row is freed and the bottommost target below is a real, usually alive, pane.
	// The exception is a corpse that is the session's only pane: killing it first would end the session,
	// so the corpse itself is the split target and is killed after the new pane exists.
	corpseID := ""
	if st.SelvagePaneID != "" && liveIDSet(live)[st.SelvagePaneID] {
		corpseID = st.SelvagePaneID
		if len(live) > 1 {
			if err := e.tmux.run("kill-pane", "-t", corpseID); err != nil {
				return fmt.Errorf("kill dead Selvage pane %s: %w", corpseID, err)
			}
			corpseID = ""
			var err error
			live, err = e.tmux.listPanes(window)
			if err != nil {
				return fmt.Errorf("list panes after killing dead Selvage: %w", err)
			}
			if len(live) == 0 {
				return fmt.Errorf("session %s has no panes to split Selvage from", session)
			}
		}
	}

	// The split names the shell itself, since a split-window command bypasses the session's default-command.
	// It is an ordinary interactive shell, never a re-exec of lym.
	paneID, err := e.splitSelvagePaneAtBottomLocked(live, e.cfg.Shell)
	if err != nil {
		return fmt.Errorf("split Selvage pane: %w", err)
	}

	if corpseID != "" {
		// The corpse is the one the new Selvage was split off of, when it was the session's only pane.
		// Now that a second pane exists, killing it cannot end the session.
		// This is best-effort: a corpse that already vanished is fine,
		// but the discard still gets a Debug line so the step is observable without upgrading routine cleanup to a Warn.
		if err := e.tmux.run("kill-pane", "-t", corpseID); err != nil {
			logger.Debug("reed: best-effort kill of Selvage corpse pane failed", "socket", e.Socket(), "pane", corpseID, "err", err)
		}
	}

	return e.recordSelvagePaneLocked(st, paneID)
}

// openSelvageWindowLocked opens a new shell window behind the last visible window, with Selvage as its only pane.
// The client's current window stays as it is.
func (e *Engine) openSelvageWindowLocked(st *ReedState) error {
	session := e.SessionName()
	windows, err := e.tmux.listSessionWindows(session)
	if err != nil {
		return fmt.Errorf("list windows to place the shell window: %w", err)
	}
	argv := []string{"-P", "-F", "#{pane_id}", "-n", shellWindowName, "-c", e.geom.PaneCwd}
	if e.cfg.Shell != "" {
		argv = append(argv, e.cfg.Shell)
	}
	out, err := e.newWindowLocked(ownWindowInsertArgs(windows, "", ""), argv)
	if err != nil {
		return fmt.Errorf("open the shell window: %w", err)
	}
	paneID := strings.TrimSpace(out)
	if paneID == "" {
		return fmt.Errorf("open the shell window: new-window in session %s named no pane", session)
	}
	logger.Info("reed: opened a new shell window, the session had none to use", "socket", e.Socket(), "session", session, "pane", paneID)
	// The window is marked before the pane id is saved, so that a failed save still leaves a window a later pass finds.
	e.markStrandWindowLocked(paneID)
	return e.recordSelvagePaneLocked(st, paneID)
}

// recordSelvagePaneLocked makes paneID the recorded Selvage pane of st, marks the pane and saves st.
func (e *Engine) recordSelvagePaneLocked(st *ReedState, paneID string) error {
	st.SelvagePaneID = paneID
	e.markSelvagePaneLocked(st)
	if err := SaveState(e.stateDir(), st); err != nil {
		return fmt.Errorf("persist Selvage pane id: %w", err)
	}
	return nil
}

// markSelvagePaneLocked sets the display-only console marker on the recorded Selvage pane.
// It does nothing when no Selvage pane is recorded.
// A failure is only logged.
func (e *Engine) markSelvagePaneLocked(st *ReedState) {
	if st.SelvagePaneID == "" {
		return
	}
	if err := e.tmux.run("set-option", "-p", "-t", st.SelvagePaneID, consolePaneOption, "1"); err != nil {
		logger.Warn("reed: could not set the console marker", "pane", st.SelvagePaneID, "err", err)
	}
}

// bottommostPaneID returns the id of the physically lowest pane in the window, the one with the largest pane_top.
// That is the only place Selvage may be split in.
// live must be non-empty.
func bottommostPaneID(live []LivePane) string {
	bottommost := live[0]
	for _, p := range live[1:] {
		if p.Top > bottommost.Top {
			bottommost = p
		}
	}
	return bottommost.ID
}

// splitSelvagePaneAtBottomLocked splits a new pane in below the physically bottom-most pane of live and returns its id.
// Selvage must land physically bottom-most.
// live must be non-empty.
func (e *Engine) splitSelvagePaneAtBottomLocked(live []LivePane, launchCmd string) (string, error) {
	return e.splitPaneBelowLocked(bottommostPaneID(live), live, launchCmd)
}

// splitPaneBelowLocked splits a new pane below target and returns its id.
// The returned id is never one that was already present in preSplitLive.
func (e *Engine) splitPaneBelowLocked(target string, preSplitLive []LivePane, launchCmd string) (string, error) {
	// -f makes a full-width split that takes its rows from the whole window,
	// so a short target pane, such as an untracked one-row pane, cannot make it fail.
	// tmux's default split direction is vertical with the new pane below, which is where Selvage must land.
	argv := []string{"split-window", "-f", "-t", target, "-c", e.geom.PaneCwd, "-P", "-F", "#{pane_id}"}
	if launchCmd != "" {
		// The launch command is one trailing argument, as in an interactive `tmux split-window`.
		// The pane runs launchCmd directly instead of an interactive shell.
		// Nothing types the command, echoes it, or reads a shell rc file for it.
		argv = append(argv, launchCmd)
	}
	out, err := e.tmux.output(argv...)
	if err != nil {
		return "", err
	}
	paneID := strings.TrimSpace(out)
	// psmux's silent too-small-to-split failure prints an existing pane's id with exit 0.
	// Recording that id as Selvage would bind Selvage to a strand's pane.
	if err := validateSplitCreatedNewPane(paneID, preSplitLive, target); err != nil {
		return "", err
	}
	return paneID, nil
}

// shellWindowOf returns the id of the window that holds the recorded console pane, alive or dead.
// windowByPane is a pane-to-window listing of the session.
// It reports false when st records no console pane or the listing does not carry it.
// It never falls back to another window: a session with no recorded console pane has no shell window.
func shellWindowOf(st *ReedState, windowByPane map[string]string) (string, bool) {
	if st == nil || st.SelvagePaneID == "" {
		return "", false
	}
	windowID, ok := windowByPane[st.SelvagePaneID]
	return windowID, ok
}

// recordedPaneIDs lists the pane ids st records in the shell window: the recorded Selvage pane alone.
// A strand's pane is not listed, since every strand lives in a window of its own.
func recordedPaneIDs(st *ReedState) []string {
	if st == nil || st.SelvagePaneID == "" {
		return nil
	}
	return []string{st.SelvagePaneID}
}

// planShellWindowMoves returns the ids of the shellPanes that a strand of st is bound to, alive or dead.
// The ids come in listing order.
// The recorded Selvage pane and any unbound pane are never returned.
// When shellPanes lacks the Selvage pane, the last bound pane stays.
// Breaking out a window's only pane would take the whole window with it.
func planShellWindowMoves(st *ReedState, shellPanes []LivePane) []string {
	bound := make(map[string]bool, len(st.Strands))
	for _, s := range st.Strands {
		if s.PaneID != "" {
			bound[s.PaneID] = true
		}
	}
	selvagePresent := false
	var moves []string
	for _, p := range shellPanes {
		switch {
		case st.SelvagePaneID != "" && p.ID == st.SelvagePaneID:
			selvagePresent = true
		case bound[p.ID]:
			moves = append(moves, p.ID)
		}
	}
	if !selvagePresent && len(moves) > 0 {
		moves = moves[:len(moves)-1]
	}
	return moves
}

// viewerOnUntouchedShellLocked reports whether the session's current window is shellWindow and nobody typed in its shell.
// An empty shellWindow is never the viewer's.
// A failed read is logged and reports false, so the viewer stays.
func (e *Engine) viewerOnUntouchedShellLocked(st *ReedState, shellWindow string) bool {
	if shellWindow == "" || !e.currentWindowIsAmongLocked([]string{shellWindow}) {
		return false
	}
	tty, err := e.tmux.output("display-message", "-p", "-t", st.SelvagePaneID, "#{pane_tty}")
	if err != nil {
		logger.Warn("reed: could not read the shell pane's terminal, the viewer is left on the shell window", "socket", e.Socket(), "session", e.SessionName(), "pane", st.SelvagePaneID, "err", err)
		return false
	}
	untouched, err := terminalInputUntouched(strings.TrimSpace(tty))
	if err != nil {
		logger.Warn("reed: could not read whether anyone typed in the shell pane, the viewer is left on the shell window", "socket", e.Socket(), "session", e.SessionName(), "pane", st.SelvagePaneID, "err", err)
		return false
	}
	return untouched
}
