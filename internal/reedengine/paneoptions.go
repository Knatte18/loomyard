// paneoptions.go sets the tmux user options that identify strands:
// @strand, @strand_color and @lym_strand_name on each strand pane, and @lym_strands on the strand window.

package reedengine

import (
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
)

// strandLabel returns the role segment of a strand name, or the full name when it does not parse.
func strandLabel(name string) string {
	parsed, err := agentname.Parse(name)
	if err != nil {
		return name
	}
	return parsed.Role
}

// strandNamePaneOption is the pane option holding a strand's full name.
// A button click reads it to fill {strand}, and the RC click reads it to name the agent it acts on;
// @strand holds only the role.
const strandNamePaneOption = "@lym_strand_name"

// setStrandPaneOptionsLocked sets @strand and @lym_strand_name on a strand's pane.
// It sets @strand_color when the strand's segment resolves to a color, and unsets it otherwise.
// An empty strand name unsets @lym_strand_name, so a stale name never outlives a relaunch under no name.
// A failure is only logged.
// A call that got no answer in time ends the options, and it then reports false.
func (e *Engine) setStrandPaneOptionsLocked(paneID string, s Strand) bool {
	role := []string{"set-option", "-p", "-t", paneID, "@strand", strandLabel(s.Name)}
	if !e.tryPinLocked(role, "reed: could not set @strand", "strand", s.GUID, "pane", paneID) {
		return false
	}
	nameArgv := []string{"set-option", "-p", "-t", paneID, strandNamePaneOption, s.Name}
	if s.Name == "" {
		nameArgv = []string{"set-option", "-p", "-u", "-t", paneID, strandNamePaneOption}
	}
	if !e.tryPinLocked(nameArgv, "reed: could not set the strand name option", "option", strandNamePaneOption, "strand", s.GUID, "pane", paneID) {
		return false
	}
	if color, ok := e.segmentColor(s.Segment); ok {
		if tmuxColor, ok := segmentcolor.TmuxColor(color); ok {
			argv := []string{"set-option", "-p", "-t", paneID, "@strand_color", tmuxColor}
			return e.tryPinLocked(argv, "reed: could not set @strand_color", "strand", s.GUID, "pane", paneID)
		}
	}
	argv := []string{"set-option", "-p", "-u", "-t", paneID, "@strand_color"}
	return e.tryPinLocked(argv, "reed: could not unset @strand_color", "strand", s.GUID, "pane", paneID)
}

// reassertStrandPaneOptionsLocked sets the pane options of every strand bound to an alive pane in live.
// A call that got no answer in time ends the run.
func (e *Engine) reassertStrandPaneOptionsLocked(st *ReedState, live []LivePane) {
	alive := aliveIDSet(live)
	for _, s := range st.Strands {
		if s.PaneID != "" && alive[s.PaneID] {
			if !e.setStrandPaneOptionsLocked(s.PaneID, s) {
				return
			}
		}
	}
}

// markStrandWindowLocked sets @lym_strands on the strand window.
// A failure is only logged.
func (e *Engine) markStrandWindowLocked(windowTarget string) {
	if err := e.tmux.run("set-option", "-w", "-t", windowTarget, "@lym_strands", "1"); err != nil {
		logger.Warn("reed: could not set @lym_strands", "window", windowTarget, "err", err)
	}
}

// markResolvedStrandWindowLocked marks the strand window once Selvage exists and the window resolves.
// It then checks the shell window, which is how a fresh boot names its one window shell.
// An unresolved window is logged and skips the mark and the check.
func (e *Engine) markResolvedStrandWindowLocked(st *ReedState) {
	windowTarget, found, err := e.tmux.shellWindow(e.SessionName(), st)
	if err != nil {
		logger.Warn("reed: could not resolve the strand window to mark it", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return
	}
	if !found {
		logger.Warn("reed: the session has no shell window to mark", "socket", e.Socket(), "session", e.SessionName())
		return
	}
	e.markStrandWindowLocked(windowTarget)
	e.ensureShellWindowLocked(st)
}
