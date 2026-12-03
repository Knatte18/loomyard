// follow.go holds the per-session follow state.
// It holds the session option @lym_follow and the read that turns it into a decision.
// Reed reads this option to decide where a viewer goes, so it is decision-bearing;
// the other session options are for display only.

package reedengine

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// followSessionOption is the session option holding the follow state.
// Follow is off only while it reads "off"; an unset option reads on.
const followSessionOption = "@lym_follow"

// followingLocked reports whether the session's viewer follows the run, by reading the follow session option.
// Only the trimmed value "off" reports false, so a session whose option is unset follows.
// A failed read reports false and is logged at Warn, so a broken read never moves a viewer.
func (e *Engine) followingLocked() bool {
	out, err := e.tmux.output("display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{"+followSessionOption+"}")
	if err != nil {
		logger.Warn("reed: could not read the follow state, treating follow as off", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return false
	}
	return strings.TrimSpace(out) != "off"
}

// FollowRun turns the session's follow state on and selects the relevant window:
// the newest live agent window, else the lowest-index overview window, else nothing.
// It returns the no-session and state-load errors;
// a failed option write is logged at Warn and the select still runs,
// and a failed listing or select is logged and never fails the call.
// It sets one session option and selects one window of the engine's own session, and persists no state.
func (e *Engine) FollowRun() error {
	return e.withOpLock(func() error {
		if err := e.requireSessionLocked(); err != nil {
			return err
		}
		st, err := e.loadOrInitStateLocked()
		if err != nil {
			return err
		}
		if err := e.tmux.run("set-option", "-t", exactSessionWindowTarget(e.SessionName()), followSessionOption, "on"); err != nil {
			logger.Warn("reed: could not turn the follow state on", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		}
		e.selectRelevantWindowLocked(st, nil)
		return nil
	})
}

// overviewWindowOption is the window option reed sets on an overview window.
// It lets a caller holding only a socket and a session tell an overview window from an agent window, without reed state.
const overviewWindowOption = "@lym_overview"

// followTargetFormat is the session-wide listing format a follow jump reads:
// window id, window index, own flag, overview flag, then the pane's dead flag.
const followTargetFormat = "#{window_id} #{window_index} #{?#{@lym_own},1,0} #{?#{@lym_overview},1,0} #{pane_dead}"

// followPane is one pane of the listing a follow jump reads, with the marks of its window.
type followPane struct {
	WindowID string
	Index    int
	// Own and Overview report that the pane's window carries the own option and the overview option.
	Own      bool
	Overview bool
	Dead     bool
}

// parseFollowPanes parses a followTargetFormat listing, skipping a line it cannot parse.
func parseFollowPanes(listing string) []followPane {
	var panes []followPane
	for _, line := range strings.Split(listing, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 5 {
			continue
		}
		index, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		panes = append(panes, followPane{WindowID: fields[0], Index: index, Own: fields[2] == "1", Overview: fields[3] == "1", Dead: fields[4] == "1"})
	}
	return panes
}

// followTargetWindow returns the window a follow jump lands on, chosen from the window marks of a session's panes.
// Among windows with the own option and not the overview option, it picks the highest-index one with a live pane.
// With none, it picks the lowest-index window with the overview option, and with none of those, the empty string.
// An overview window with no overview marker counts as an agent window.
// It wins only when no other agent window is live, which gives the same outcome as the overview fallback.
func followTargetWindow(panes []followPane) string {
	best, bestIndex := "", -1
	overview, overviewIndex := "", -1
	for _, p := range panes {
		switch {
		case p.Overview:
			if overview == "" || p.Index < overviewIndex {
				overview, overviewIndex = p.WindowID, p.Index
			}
		case p.Own && !p.Dead && p.Index > bestIndex:
			best, bestIndex = p.WindowID, p.Index
		}
	}
	if best != "" {
		return best
	}
	return overview
}

// FollowSession turns follow on for the named session on the server at socketPath and selects its relevant window.
// It reads no working directory, config or state: the window is chosen from tmux facts alone.
// It issues list-panes, set-option and, when a window is relevant, select-window on that socket, and nothing else.
// The error names an unknown session, a refused option write or a refused select.
func FollowSession(tmuxPath, socketPath, session string) error {
	return followSessionVia(newTmuxCmdForSocketPath(tmuxPath, socketPath), session)
}

// followSessionVia does the follow of one session over an already-built TmuxCmd,
// so a test can drive it through the execHook seam.
// A failed listing, which is how an unknown session answers, returns before any write;
// a failed option write returns before any select.
func followSessionVia(cmd TmuxCmd, session string) error {
	listing, err := cmd.output("list-panes", "-s", "-t", exactSessionTarget(session), "-F", followTargetFormat)
	if err != nil {
		return fmt.Errorf("list the panes of session %q: %w", session, err)
	}
	if err := cmd.run("set-option", "-t", exactSessionWindowTarget(session), followSessionOption, "on"); err != nil {
		return fmt.Errorf("turn follow on for session %q: %w", session, err)
	}
	window := followTargetWindow(parseFollowPanes(listing))
	if window == "" {
		return nil
	}
	if err := cmd.run("select-window", "-t", window); err != nil {
		return fmt.Errorf("select window %s of session %q: %w", window, session, err)
	}
	return nil
}
