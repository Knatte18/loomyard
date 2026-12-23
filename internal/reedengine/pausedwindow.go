// pausedwindow.go opens the window that stands in for the agents of a paused worktree whose panes are gone.
// The window runs one `lym` command, which says why the worktree is paused, and closes when that command exits.
// It is no strand, so no resume replays it and no reconcile ends it.

package reedengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// pausedWindowOption is the window option marking the window of a paused worktree.
	pausedWindowOption = "@lym_paused"
	// pausedWindowName is the name of the window of a paused worktree.
	pausedWindowName = "paused"
	// pausedMarkerFormat is the session-wide window listing format that marks the paused window.
	// It lists the window id, then 1 when the window carries @lym_paused and 0 otherwise.
	pausedMarkerFormat = "#{window_id} #{?#{@lym_paused},1,0}"
)

// OpenPausedWindow gives a paused worktree its session back, with a visible window named paused running `lym` lymArgs.
// It reports whether it opened that window.
// It starts no strand.
// It opens nothing while a strand of the worktree has a live pane or a paused window is already open.
// The viewer lands on the window when the call booted the session.
// They also land on it when no client is attached or they stand on the untouched shell window.
func (e *Engine) OpenPausedWindow(lymArgs []string) (bool, error) {
	opened := false
	err := e.withRevivalFirst(e.withOpLock, func() error {
		session := e.SessionName()
		up, err := e.tmux.hasSession(session)
		if err != nil {
			return fmt.Errorf("check session: %w", err)
		}
		if !up {
			if _, _, err := e.upLocked(); err != nil {
				return err
			}
		}
		st, err := LoadState(e.stateDir())
		if err != nil {
			return err
		}
		needed, err := e.pausedWindowNeededLocked(st)
		if err != nil || !needed {
			return err
		}
		if err := e.probeCapabilityLocked(); err != nil {
			return err
		}
		takeViewer := !up
		if up {
			attached, err := e.ClientAttached()
			if err != nil {
				logger.Warn("reed: could not list the attached clients, the paused window takes only a viewer on the untouched shell window", "socket", e.Socket(), "session", session, "err", err)
			}
			takeViewer = err == nil && !attached
		}
		if err := e.createPausedWindowLocked(st, lymArgs, takeViewer); err != nil {
			return err
		}
		opened = true
		return nil
	})
	return opened, err
}

// pausedWindowNeededLocked reports whether no strand of st has a live pane and no window is marked paused.
func (e *Engine) pausedWindowNeededLocked(st *ReedState) (bool, error) {
	session := e.SessionName()
	panes, err := e.tmux.listWindowPanes(session)
	if err != nil {
		return false, fmt.Errorf("list the session's panes: %w", err)
	}
	if st != nil {
		live := make(map[string]bool, len(panes))
		for _, pane := range panes {
			live[pane.PaneID] = !pane.Dead
		}
		for _, s := range st.Strands {
			if live[s.PaneID] {
				return false, nil
			}
		}
	}
	marked, err := e.tmux.output("list-windows", "-t", exactSessionTarget(session), "-F", pausedMarkerFormat)
	if err != nil {
		return false, fmt.Errorf("list the session's windows: %w", err)
	}
	_, open := markedStrandsWindow(marked)
	return !open, nil
}

// viewerOnPausedWindowLocked reports whether the session's current window is a paused window.
// A failed read is logged and reports false, so the viewer stays.
func (e *Engine) viewerOnPausedWindowLocked() bool {
	marked, err := e.tmux.output("display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{"+pausedWindowOption+"}")
	if err != nil {
		logger.Warn("reed: could not read whether the current window is the paused one, a viewer may be left on it", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return false
	}
	return strings.TrimSpace(marked) == "1"
}

// createPausedWindowLocked opens the paused window just before the shell window.
// It selects the window when takeViewer is set or the viewer stands on the untouched shell window.
// takeViewer is set for a booted session and for one with no client attached.
// A failed select is logged and never fails the open.
func (e *Engine) createPausedWindowLocked(st *ReedState, lymArgs []string, takeViewer bool) error {
	session := e.SessionName()
	e.ensureShellWindowLocked(st)
	shellWindow, _, err := e.tmux.shellWindow(session, st)
	if err != nil {
		return fmt.Errorf("find the shell window: %w", err)
	}
	windows, err := e.tmux.listSessionWindows(session)
	if err != nil {
		return fmt.Errorf("list the session's windows: %w", err)
	}
	takeViewer = takeViewer || e.viewerOnUntouchedShellLocked(st, shellWindow)
	windowID, err := e.createCommandWindowLocked(commandWindow{
		name: pausedWindowName, dir: e.geom.PaneCwd, marker: pausedWindowOption, lymArgs: lymArgs,
		placement: ownWindowInsertArgs(windows, shellWindow, ""),
	})
	if err != nil {
		return err
	}
	if takeViewer {
		if err := e.tmux.run("select-window", "-t", windowID); err != nil {
			logger.Warn("reed: could not select the paused window", "socket", e.Socket(), "session", session, "window", windowID, "err", err)
		}
	}
	return nil
}
