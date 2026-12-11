// serverpanes.go reads strand liveness for every worktree on reed's tmux server from one server-wide pane listing.
// A caller that watches all of a hub's strands lists the server once instead of reading each worktree's status.

package reedengine

import (
	"slices"
	"strconv"
	"strings"
)

// serverPaneFormat is the server-wide listing format of serverPane.
// The session name leads, cut from the rest by paneTailSeparator.
// Then come the session id, the server pid and the session's creation time, which name the session's incarnation.
// The window id, the active-window flag, the strands-window flag and the own-window flag follow them.
// Then come the pane id, the dead flag and the pid.
// The tail joins the pane title, the current command and the start command with paneTailSeparator.
const serverPaneFormat = "#{session_name}\t#{session_id} #{pid} #{session_created} #{window_id} #{window_active} #{?#{@lym_strands},1,0} #{?#{@lym_own},1,0} #{pane_id} #{pane_dead} #{pane_pid} #{pane_title}\t#{pane_current_command}\t#{pane_start_command}"

// noCurrentTarget is the tmux error of a server that holds no session, so a listing has no window to start from.
const noCurrentTarget = "no current target"

// serverPane is one pane of the server-wide listing.
type serverPane struct {
	Session string
	// Generation is the incarnation of the pane's session.
	Generation PaneGeneration
	// ActiveWindow reports that the pane's window is its session's current window.
	ActiveWindow bool
	// StrandsWindow reports that the pane's window carries the strands-window marker.
	StrandsWindow bool
	Pane          windowPane
}

// parseServerPanes parses a serverPaneFormat listing, skipping a line it cannot parse.
func parseServerPanes(out string) []serverPane {
	var panes []serverPane
	for _, line := range strings.Split(out, "\n") {
		session, rest, found := strings.Cut(strings.TrimSpace(line), paneTailSeparator)
		if !found {
			continue
		}
		fields := strings.SplitN(rest, " ", 11)
		if len(fields) < 10 {
			continue
		}
		pid, err := strconv.Atoi(fields[9])
		if err != nil {
			continue
		}
		pane := serverPane{
			Session: session,
			Generation: PaneGeneration{
				SessionName:   session,
				TmuxSessionID: fields[0],
				ServerPID:     fields[1],
				Created:       fields[2],
			},
			ActiveWindow:  fields[4] == "1",
			StrandsWindow: fields[5] == "1",
			Pane: windowPane{
				WindowID: fields[3],
				Own:      fields[6] == "1",
				PaneID:   fields[7],
				Dead:     fields[8] == "1",
				PID:      pid,
			},
		}
		if len(fields) == 11 {
			pane.Pane.Title, pane.Pane.CurrentCommand, pane.Pane.StartCommand = splitPaneTail(fields[10])
		}
		panes = append(panes, pane)
	}
	return panes
}

// ServerPanes is one listing of every pane in every session of reed's tmux server.
type ServerPanes struct {
	panes []serverPane
	// engineAlive returns the ids of the present panes whose strand's engine still runs.
	engineAlive func(present []LivePane) map[string]bool
}

// Bindings answers the id and the process pid of every live, not dead, pane of the listing.
func (p ServerPanes) Bindings() []PaneBinding {
	var bindings []PaneBinding
	for _, pane := range p.panes {
		if !pane.Pane.Dead {
			bindings = append(bindings, PaneBinding{PaneID: pane.Pane.PaneID, PanePID: pane.Pane.PID})
		}
	}
	return bindings
}

// StrandLiveness is whether a strand's engine runs, as a server listing shows it.
type StrandLiveness struct {
	GUID string
	Live bool
	// PanePID is the process id of the strand's pane process, 0 when the pane is absent or dead.
	PanePID int
}

// ListServerPanes lists every pane of every session on this engine's tmux server in one tmux call.
// A server that is not running, or that holds no session, lists no pane.
// It takes no lock and reads no state, so one listing serves the strands of every worktree on the server.
func (e *Engine) ListServerPanes() (ServerPanes, error) {
	listing := ServerPanes{engineAlive: e.engineAliveIDSet}
	out, err := e.tmux.output("list-panes", "-a", "-F", serverPaneFormat)
	switch {
	case IsNoServer(err), err != nil && strings.Contains(err.Error(), noCurrentTarget):
		return listing, nil
	case err != nil:
		return ServerPanes{}, err
	}
	listing.panes = parseServerPanes(out)
	return listing, nil
}

// SessionStrands reports the liveness of each strand of st.
// st is the reed state of the worktree whose session is named session.
// It judges each strand as the engine's status read does, from the listing alone.
// A strand is live when its engine still runs in its pane and the pane sits where the strand belongs.
// That place is the session's strands window, or anywhere in the session for an own-window strand.
// The strands window is the window of the recorded shell pane.
// Without that pane it is the window carrying the strands marker, and without a marker the session's current window.
// Pane ids recorded against another incarnation of the session bind no strand, since tmux reuses them.
// Nor does an id the shell pane or an earlier strand already claims.
// st is not changed.
// A nil st reports no strand.
func (p ServerPanes) SessionStrands(session string, st *ReedState) []StrandLiveness {
	if st == nil {
		return nil
	}
	var sessionPanes []serverPane
	for _, pane := range p.panes {
		if pane.Session == session {
			sessionPanes = append(sessionPanes, pane)
		}
	}
	var current PaneGeneration
	if len(sessionPanes) > 0 {
		current = sessionPanes[0].Generation
	}
	st = bindingsHeldIn(st, current)
	strandsWindow := strandsWindowOf(st, sessionPanes)
	var live []LivePane
	windows := make([]windowPane, 0, len(sessionPanes))
	for _, pane := range sessionPanes {
		windows = append(windows, pane.Pane)
		if pane.Pane.WindowID == strandsWindow {
			live = append(live, pane.Pane.livePane())
		}
	}
	present := presentPanes(st.Strands, live, windows)
	alive := p.engineAlive(present)
	runningPIDs := make(map[string]int, len(present))
	for _, pane := range present {
		if !pane.Dead {
			runningPIDs[pane.ID] = pane.PID
		}
	}
	strands := make([]StrandLiveness, len(st.Strands))
	for i, s := range st.Strands {
		strands[i] = StrandLiveness{GUID: s.GUID, Live: alive[s.PaneID], PanePID: runningPIDs[s.PaneID]}
	}
	return strands
}

// bindingsHeldIn returns a copy of st holding only the pane bindings valid in the session incarnation current.
// Bindings recorded against another incarnation are all cleared; a state with no recorded incarnation keeps them.
// A pane named by two owners stays with the shell pane, or else with the first strand.
func bindingsHeldIn(st *ReedState, current PaneGeneration) *ReedState {
	held := *st
	held.Strands = slices.Clone(st.Strands)
	if st.PaneGeneration.Recorded() && !st.PaneGeneration.SameIncarnation(current) {
		clearAllPaneBindings(&held)
		clearSelvagePaneBinding(&held)
	}
	clearConflictingPaneBindings(&held)
	return &held
}

// strandsWindowOf returns the id of the window holding the strands among one session's panes, empty when it has none.
// It is the window of st's recorded shell pane when the session lists that pane.
// Otherwise it is the first window carrying the strands marker.
// With no marked window it is the session's current window.
func strandsWindowOf(st *ReedState, sessionPanes []serverPane) string {
	for _, paneID := range recordedPaneIDs(st) {
		for _, pane := range sessionPanes {
			if pane.Pane.PaneID == paneID {
				return pane.Pane.WindowID
			}
		}
	}
	for _, pane := range sessionPanes {
		if pane.StrandsWindow {
			return pane.Pane.WindowID
		}
	}
	for _, pane := range sessionPanes {
		if pane.ActiveWindow {
			return pane.Pane.WindowID
		}
	}
	return ""
}
