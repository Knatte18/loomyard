// ownwindow.go holds the own-window placement: the session-wide window listing and the presence of own-window panes.
// An own-window strand lives outside the shell window; its pane is read through the session listing instead.
// It also holds the creation, grouping and removal of windows.
// It also holds the move that breaks a strand pane sitting in the shell window out into a window of its own.

package reedengine

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
)

// ownWindowOption is the window option reed sets on every own window it opens.
// Go, not the display, decides on it: only a window carrying it is ended.
const ownWindowOption = "@lym_own"

// groupWindowOption is the window option naming the group a shared window holds.
// Go decides on it: a group window is found by it, never by window name.
const groupWindowOption = "@lym_group"

// windowPane is one pane of the session-wide listing.
type windowPane struct {
	WindowID string
	// Own reports that the pane's window carries ownWindowOption.
	Own bool
	// Group is the window's group, empty when the window carries none.
	Group  string
	PaneID string
	Dead   bool
	PID    int
	// Title is the pane title, which may hold spaces.
	Title string
	// CurrentCommand is the name of the pane's foreground process group leader.
	CurrentCommand string
	// StartCommand is the command tmux froze into the pane at spawn; empty when the session held no default-command pin.
	StartCommand string
}

// livePane maps the pane to a LivePane; the geometry fields stay zero, since no layout reads an own-window pane.
func (w windowPane) livePane() LivePane {
	return LivePane{ID: w.PaneID, Dead: w.Dead, PID: w.PID, Title: w.Title, CurrentCommand: w.CurrentCommand, StartCommand: w.StartCommand}
}

// windowPaneFormat is the session-wide listing format of windowPane.
// Its fields are the window id, own flag, group (or "-"), pane id, dead flag and pid;
// the tail joins the pane title, current command and start command with paneTailSeparator.
const windowPaneFormat = "#{window_id} #{?#{@lym_own},1,0} #{?#{@lym_group},#{@lym_group},-} #{pane_id} #{pane_dead} #{pane_pid} #{pane_title}\t#{pane_current_command}\t#{pane_start_command}"

// parseWindowPanes parses a windowPaneFormat listing, skipping a line it cannot parse.
func parseWindowPanes(out string) []windowPane {
	var panes []windowPane
	for _, line := range strings.Split(out, "\n") {
		fields := strings.SplitN(strings.TrimSpace(line), " ", 7)
		if len(fields) < 6 {
			continue
		}
		pid, err := strconv.Atoi(fields[5])
		if err != nil {
			continue
		}
		pane := windowPane{
			WindowID: fields[0],
			Own:      fields[1] == "1",
			PaneID:   fields[3],
			Dead:     fields[4] == "1",
			PID:      pid,
		}
		if fields[2] != "-" {
			pane.Group = fields[2]
		}
		if len(fields) == 7 {
			pane.Title, pane.CurrentCommand, pane.StartCommand = splitPaneTail(fields[6])
		}
		panes = append(panes, pane)
	}
	return panes
}

// listWindowPanes returns every pane of every window of session.
// The exact-match target keeps sibling sessions out.
func (p TmuxCmd) listWindowPanes(session string) ([]windowPane, error) {
	out, err := p.output("list-panes", "-s", "-t", exactSessionTarget(session), "-F", windowPaneFormat)
	if err != nil {
		return nil, err
	}
	return parseWindowPanes(out), nil
}

// panePlacementFormat is the server-wide listing format of panePlacement: pane id, session name, then window index.
const panePlacementFormat = "#{pane_id} #{session_name} #{window_index}"

// panePlacement is where a pane sits on reed's tmux server: the session holding it and its window index there.
type panePlacement struct {
	Session string
	Window  string
}

// String renders the placement as session:window.
func (p panePlacement) String() string {
	return p.Session + ":" + p.Window
}

// panePlacements maps every pane id on reed's tmux server, across all its sessions, to its placement.
// A line with fewer than three fields is skipped.
func (p TmuxCmd) panePlacements() (map[string]panePlacement, error) {
	out, err := p.output("list-panes", "-a", "-F", panePlacementFormat)
	if err != nil {
		return nil, err
	}
	placements := make(map[string]panePlacement)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		placements[fields[0]] = panePlacement{Session: fields[1], Window: fields[2]}
	}
	return placements, nil
}

// strandsElsewhereLocked maps the pane id of each own-window strand that the session does not list.
// It maps each pane to its session:window and keeps only panes that sit in another session of reed's server.
// It runs one server-wide lookup, and only when such a pane exists; with none it returns nils and runs no tmux command.
// A failed lookup is logged as an episode.
// It maps no placement then, and unread holds every pane the lookup was for.
func (e *Engine) strandsElsewhereLocked(strands []Strand, windows []windowPane) (elsewhere map[string]string, unread map[string]bool) {
	listed := make(map[string]bool, len(windows))
	for _, w := range windows {
		listed[w.PaneID] = true
	}
	var absent []string
	for _, s := range strands {
		if s.PaneID != "" && isOwnWindow(s.Display) && !listed[s.PaneID] {
			absent = append(absent, s.PaneID)
		}
	}
	if len(absent) == 0 {
		return nil, nil
	}
	placements, err := e.tmux.panePlacements()
	if err != nil {
		e.calleeFailures.Fail("pane placements", "reed: could not look up the panes of the whole server, so where a pane the session lacks sits is unknown",
			"socket", e.Socket(), "session", e.SessionName(), "err", err)
		unread = make(map[string]bool, len(absent))
		for _, id := range absent {
			unread[id] = true
		}
		return nil, unread
	}
	e.calleeFailures.Recover("pane placements", "reed: the server-wide pane lookup works again", "socket", e.Socket(), "session", e.SessionName())
	for _, id := range absent {
		placement, found := placements[id]
		if !found || placement.Session == e.SessionName() {
			continue
		}
		if elsewhere == nil {
			elsewhere = make(map[string]string)
		}
		elsewhere[id] = placement.String()
	}
	return elsewhere, nil
}

// unseenWindowOption is the display-only window option marking an own window the operator has not selected since it opened.
const unseenWindowOption = "@lym_unseen"

// isOwnWindow reports whether d places a strand in a window of its own, outside window 0: the own-window anchor or the overview anchor.
func isOwnWindow(d render.Display) bool {
	return d.Anchor == render.AnchorOwnWindow || isOverview(d)
}

// isOverview reports whether d places a strand in an overview window, one of the session's first windows.
func isOverview(d render.Display) bool {
	return d.Anchor == render.AnchorOverview
}

// WindowGroup is the record of one window group.
// It is reed's own, written by the group's first strand and dropped with its last.
type WindowGroup struct {
	// Shared reports that the group's first strand chose one shared window for it.
	Shared bool `json:"shared"`
	// Size is the group size the first strand declared, 0 read as 1.
	Size int `json:"size"`
}

// ownWindowPlacement is where an own-window strand's pane goes.
type ownWindowPlacement int

const (
	// placeApart gives the strand a window to itself, named by its role.
	placeApart ownWindowPlacement = iota
	// placeNewShared opens the group's shared window with this strand.
	placeNewShared
	// placeJoinShared splits this strand's pane into the group's existing shared window.
	placeJoinShared
)

// planOwnWindowPlacement decides where a strand with display d goes, and returns the group record to store.
// An ungrouped strand is placed apart with no record.
// A group's first strand records whether the group shares one window, by comparing its declared size with shareMax;
// a later strand follows the record, so a changed shareMax never splits a group across shared and separate windows.
// A strand declaring another size than the record's is refused.
// A shared group joins its window while liveCount, the strands already holding a pane of the group, is below its size;
// the strand past that is placed apart.
// groupWindow is the id of the group's existing shared window, empty when it has none.
func planOwnWindowPlacement(groups map[string]WindowGroup, d render.Display, shareMax, liveCount int, groupWindow string) (ownWindowPlacement, WindowGroup, error) {
	if d.Window == "" {
		return placeApart, WindowGroup{}, nil
	}
	size := max(d.WindowSize, 1)
	group, recorded := groups[d.Window]
	if recorded {
		if recordedSize := max(group.Size, 1); recordedSize != size {
			return placeApart, WindowGroup{}, fmt.Errorf("window group %q is live with size %d, and this strand declares size %d; way forward: give the strand the group's size, or another group name", d.Window, recordedSize, size)
		}
	} else {
		group = WindowGroup{Shared: size <= shareMax, Size: size}
	}
	switch {
	case !group.Shared, liveCount >= max(group.Size, 1):
		return placeApart, group, nil
	case groupWindow != "":
		return placeJoinShared, group, nil
	}
	return placeNewShared, group, nil
}

// groupLiveCount counts the strands of group other than self whose binding names a listed pane.
// A dead pane counts too, since it still occupies the shared window.
// It also returns the id of the window carrying the group's @lym_group option and the own marker;
// the id is empty when none is listed.
func groupLiveCount(strands []Strand, group, self string, windows []windowPane) (count int, groupWindow string) {
	listed := make(map[string]bool, len(windows))
	for _, w := range windows {
		listed[w.PaneID] = true
		if groupWindow == "" && w.Own && w.Group == group {
			groupWindow = w.WindowID
		}
	}
	for _, s := range strands {
		if s.GUID != self && s.Display.Window == group && s.PaneID != "" && listed[s.PaneID] {
			count++
		}
	}
	return count, groupWindow
}

// ownWindowsLosingPanes sorts the own windows that hold a pane of kill, in listing order and once each.
// A window all of whose listed panes are in kill ends with them, and a window that keeps at least one pane is left.
// ownWindowsLosingPanes sorts the own windows that have a pane in kill into two lists.
// ending holds those that lose every own pane, and left holds those that keep at least one.
// A window without the own marker, or with no pane in kill, is in neither list.
func ownWindowsLosingPanes(windows []windowPane, kill []string) (ending, left []string) {
	killing := make(map[string]bool, len(kill))
	for _, id := range kill {
		killing[id] = true
	}
	type tally struct{ killed, kept int }
	counts := make(map[string]*tally)
	var order []string
	for _, w := range windows {
		if !w.Own {
			continue
		}
		c, seen := counts[w.WindowID]
		if !seen {
			c = &tally{}
			counts[w.WindowID] = c
			order = append(order, w.WindowID)
		}
		if killing[w.PaneID] {
			c.killed++
		} else {
			c.kept++
		}
	}
	for _, id := range order {
		switch c := counts[id]; {
		case c.killed == 0:
		case c.kept == 0:
			ending = append(ending, id)
		default:
			left = append(left, id)
		}
	}
	return ending, left
}

// relayoutSharedWindowsLocked lays out each window in windows evenly in the reed.window_split direction.
// It also pins each window's resize hook to that layout.
// An invalid window config skips every layout and returns the config error's text,
// so a removal still completes.
// Otherwise it returns the empty string.
// A layout that fails is logged and never fails the step.
func (e *Engine) relayoutSharedWindowsLocked(windows []string) string {
	if err := validateWindowConfig(e.cfg); err != nil {
		return err.Error()
	}
	_, layout, _ := windowSplitLayout(e.cfg.WindowSplit)
	for _, window := range windows {
		if err := e.tmux.run("select-layout", "-t", window, layout); err != nil {
			logger.Warn("reed: could not lay out a shared window after a strand left it", "window", window, "layout", layout, "err", err)
		}
		e.pinEvenLayoutOnResizeLocked(window, layout)
	}
	return ""
}

// evenLayoutResizeHook returns the window-resized hook command that lays a shared window out in layout again.
// tmux runs it after its own resize of the layout, against the window that fired it,
// so the window's panes keep equal shares however the terminal grows or shrinks.
// A zoomed window is left as it is, since a layout would unzoom it.
func evenLayoutResizeHook(layout string) string {
	return "if-shell -F '#{?window_zoomed_flag,0,1}' 'select-layout " + layout + "'"
}

// pinEvenLayoutOnResizeLocked sets the window-resized hook of target's window to evenLayoutResizeHook(layout).
// target is a pane or window id.
// The hook replaces the window's earlier one, so every layout of the window leaves one entry naming the current layout.
// psmux lacks set-hook, so on Windows it sets nothing and a resize keeps whatever split tmux's own resize gives.
// A failure is logged and never fails the step.
func (e *Engine) pinEvenLayoutOnResizeLocked(target, layout string) {
	if runtime.GOOS == "windows" {
		return
	}
	if err := e.tmux.run("set-hook", "-w", "-t", target, windowResizedHookName, evenLayoutResizeHook(layout)); err != nil {
		logger.Warn("reed: could not pin the shared window's even layout on resize, a resize may leave its panes uneven", "target", target, "layout", layout, "err", err)
	}
}

// pruneWindowGroups deletes every group record that no strand of st names,
// so a later instance under the same name records afresh.
func pruneWindowGroups(st *ReedState) {
	named := make(map[string]bool, len(st.Strands))
	for _, s := range st.Strands {
		if s.Display.Window != "" {
			named[s.Display.Window] = true
		}
	}
	for name := range st.WindowGroups {
		if !named[name] {
			delete(st.WindowGroups, name)
		}
	}
}

// presentPanes returns live plus each listed window pane bound to an own-window strand of strands.
// It skips a pane that live already holds.
// The result is the pane set every liveness read uses,
// so an own-window pane counts as present, alive or dead,
// and a pane the operator killed by hand reads absent.
func presentPanes(strands []Strand, live []LivePane, windows []windowPane) []LivePane {
	held := make(map[string]bool, len(live))
	for _, p := range live {
		held[p.ID] = true
	}
	ownBound := make(map[string]bool)
	for _, s := range strands {
		if isOwnWindow(s.Display) && s.PaneID != "" {
			ownBound[s.PaneID] = true
		}
	}
	present := append([]LivePane(nil), live...)
	for _, w := range windows {
		if ownBound[w.PaneID] && !held[w.PaneID] {
			present = append(present, w.livePane())
			held[w.PaneID] = true
		}
	}
	return present
}

// listStrandAndWindowPanes returns the panes of the strands' window and the panes of the whole session.
func (e *Engine) listStrandAndWindowPanes(st *ReedState) ([]LivePane, []windowPane, error) {
	live, err := e.listStrandPanes(st)
	if err != nil {
		return nil, nil, err
	}
	windows, err := e.tmux.listWindowPanes(e.SessionName())
	if err != nil {
		return nil, nil, err
	}
	return live, windows, nil
}

// listReconcilePanesLocked returns the panes of the shell window and the panes of the whole session.
// It first breaks any strand pane left in the shell window out into a window of its own.
// The shell window is the one the Selvage pane or the @lym_strands marker names.
// With neither, the current window is listed and nothing is moved,
// so a viewer on a shared agent window never has that window's panes broken out of it.
// When a pane moved, both listings are taken again, so reconcile judges a moved pane only as an own-window pane.
// A failed listing, before or after a move, is returned as an error.
func (e *Engine) listReconcilePanesLocked(st *ReedState) ([]LivePane, []windowPane, error) {
	shellWindow, ok, err := e.tmux.shellWindow(e.SessionName(), st)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		shellWindow = exactSessionWindowTarget(e.SessionName())
	}
	live, err := e.tmux.listPanes(shellWindow)
	if err != nil {
		return nil, nil, err
	}
	windows, err := e.tmux.listWindowPanes(e.SessionName())
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return live, windows, nil
	}
	moves := planShellWindowMoves(st, live)
	if len(moves) == 0 || !e.moveShellWindowStrandsLocked(st, shellWindow, moves) {
		return live, windows, nil
	}
	live, err = e.tmux.listPanes(shellWindow)
	if err != nil {
		return nil, nil, err
	}
	windows, err = e.tmux.listWindowPanes(e.SessionName())
	if err != nil {
		return nil, nil, err
	}
	return live, windows, nil
}

// moveShellWindowStrandsLocked breaks each strand pane in paneIDs out of shellWindow.
// Each one lands in a window of its own, placed just before shellWindow.
// It reports whether any pane moved.
// A moved strand's anchor becomes own-window with no window group, which the op's own save persists.
// A failed break-out, or one that answers anything but a window id, is logged.
// That pane and its anchor stay for the next op,
// and the remaining panes are still tried.
// A failed window marker is logged and the anchor is still rewritten, since the pane already sits in its own window.
func (e *Engine) moveShellWindowStrandsLocked(st *ReedState, shellWindow string, paneIDs []string) bool {
	moved := false
	for _, paneID := range paneIDs {
		var s *Strand
		for i := range st.Strands {
			if st.Strands[i].PaneID == paneID {
				s = &st.Strands[i]
				break
			}
		}
		if s == nil {
			continue
		}
		out, err := e.tmux.output("break-pane", "-d", "-b", "-s", paneID, "-t", shellWindow, "-n", strandLabel(s.Name), "-P", "-F", "#{window_id}")
		if err != nil {
			logger.Warn("reed: could not break a strand pane out of the shell window", "socket", e.Socket(), "session", e.SessionName(), "strand", s.GUID, "pane", paneID, "err", err)
			continue
		}
		fields := strings.Fields(out)
		if len(fields) != 1 || !strings.HasPrefix(fields[0], "@") {
			logger.Warn("reed: break-pane answered no window id for a strand pane", "socket", e.Socket(), "session", e.SessionName(), "strand", s.GUID, "pane", paneID, "answer", strings.TrimSpace(out))
			continue
		}
		e.markOwnWindowLocked(s, fields[0], false, true, "")
		s.Display.Anchor = render.AnchorOwnWindow
		s.Display.Window = ""
		moved = true
		logger.Info("reed: moved a strand pane out of the shell window", "socket", e.Socket(), "session", e.SessionName(), "strand", s.GUID, "window", fields[0], "pane", paneID, "name", strandLabel(s.Name))
	}
	return moved
}

// agentWindowPanes sorts the listed panes bound to strands of st by window into three sets of window ids.
// live holds each window with a bound own-window pane that is not dead.
// bound holds each window with any such pane.
// overview holds each window with a pane bound to an overview strand.
// Panes in a window of skip are left out.
func agentWindowPanes(st *ReedState, panes []windowPane, skip map[string]bool) (live, bound, overview map[string]bool) {
	displayByPane := make(map[string]render.Display, len(st.Strands))
	for _, s := range st.Strands {
		if s.PaneID != "" {
			displayByPane[s.PaneID] = s.Display
		}
	}
	live, bound, overview = make(map[string]bool), make(map[string]bool), make(map[string]bool)
	for _, p := range panes {
		display, held := displayByPane[p.PaneID]
		if !held || skip[p.WindowID] {
			continue
		}
		switch {
		case isOverview(display):
			overview[p.WindowID] = true
		case display.Anchor == render.AnchorOwnWindow:
			bound[p.WindowID] = true
			if !p.Dead {
				live[p.WindowID] = true
			}
		}
	}
	return live, bound, overview
}

// relevantWindow returns the window an automatic switch lands on, among the listed windows not in ending.
// It is the highest-index agent window holding a pane that is not dead;
// else the lowest-index window holding an overview strand's pane; else the empty string.
// An agent window is a window holding a pane bound to an own-window strand.
// The overview, the shell and hidden windows are never one.
// By start order the highest index is the newest live agent.
func relevantWindow(st *ReedState, windows []sessionWindow, panes []windowPane, ending map[string]bool) string {
	live, _, overview := agentWindowPanes(st, panes, ending)
	best, bestIndex := "", -1
	lowestOverview, lowestOverviewIndex := "", -1
	for _, w := range windows {
		if live[w.ID] && w.Index > bestIndex {
			best, bestIndex = w.ID, w.Index
		}
		if overview[w.ID] && (lowestOverview == "" || w.Index < lowestOverviewIndex) {
			lowestOverview, lowestOverviewIndex = w.ID, w.Index
		}
	}
	if best != "" {
		return best
	}
	return lowestOverview
}

// newAgentWindowSelected reports whether the display and the follow state alone give a new agent window the viewer.
// A display with Focus set always does, and one with KeepViewer set never does.
// Any other does exactly when following.
func newAgentWindowSelected(display render.Display, following bool) bool {
	if display.Focus {
		return true
	}
	if display.KeepViewer {
		return false
	}
	return following
}

// newAgentWindowTakesViewerLocked reports whether a new agent window opened now gets the viewer from two things alone.
// Those are its display and the session's follow state.
// A display setting Focus or KeepViewer decides with no read; any other reads the follow state.
func (e *Engine) newAgentWindowTakesViewerLocked(display render.Display) bool {
	if display.Focus || display.KeepViewer {
		return newAgentWindowSelected(display, false)
	}
	return newAgentWindowSelected(display, e.followingLocked())
}

// currentWindowLocked returns the id of the session's current window.
func (e *Engine) currentWindowLocked() (string, error) {
	out, err := e.tmux.output("display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{window_id}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// currentWindowIsAmongLocked reports whether the session's current window is one of windows.
// A failed read of the current window is logged and reports false.
func (e *Engine) currentWindowIsAmongLocked(windows []string) bool {
	current, err := e.currentWindowLocked()
	if err != nil {
		logger.Warn("reed: could not read the current window, a viewer may be left on a window that ends", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return false
	}
	return slices.Contains(windows, current)
}

// selectRelevantWindowIfCurrentLocked moves a viewer off a window about to end.
// It acts only when the session's current window is one of ending.
// It then selects the newest live agent window or else the lowest-index overview among the windows not in ending,
// so the viewer never lands on the shell.
// With no window left to select, it selects nothing and leaves the choice to tmux.
// Every failure is logged and never fails the step.
func (e *Engine) selectRelevantWindowIfCurrentLocked(st *ReedState, ending []string) {
	if len(ending) == 0 || !e.currentWindowIsAmongLocked(ending) {
		return
	}
	e.selectRelevantWindowLocked(st, ending)
}

// selectRelevantWindowLocked selects the window a viewer should land on.
// That is the newest live agent window, else the lowest-index overview, among the session's windows not in ending.
// It serves a viewer on one of ending, or any viewer when ending is empty.
// Every failure is logged and never fails the step.
func (e *Engine) selectRelevantWindowLocked(st *ReedState, ending []string) {
	windows, err := e.tmux.listSessionWindows(e.SessionName())
	if err != nil {
		logger.Warn("reed: could not list the session's windows, the viewer is left where it is", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return
	}
	panes, err := e.tmux.listWindowPanes(e.SessionName())
	if err != nil {
		logger.Warn("reed: could not list the session's panes, the viewer is left where it is", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return
	}
	endingSet := make(map[string]bool, len(ending))
	for _, id := range ending {
		endingSet[id] = true
	}
	target := relevantWindow(st, windows, panes, endingSet)
	if target == "" {
		return
	}
	if err := e.tmux.run("select-window", "-t", target); err != nil {
		logger.Warn("reed: could not select the relevant window", "socket", e.Socket(), "session", e.SessionName(), "window", target, "err", err)
	}
}

// attachWindowSelectionLocked returns the argv tail that selects the window for an attaching client.
// The tail is ";", "select-window", "-t", and the window.
// It returns nothing when no window qualifies or a listing fails, and the failure is logged.
func (e *Engine) attachWindowSelectionLocked(st *ReedState) []string {
	windows, err := e.tmux.listSessionWindows(e.SessionName())
	if err != nil {
		logger.Warn("reed: could not list the session's windows, attaching without a window selection", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return nil
	}
	panes, err := e.tmux.listWindowPanes(e.SessionName())
	if err != nil {
		logger.Warn("reed: could not list the session's panes, attaching without a window selection", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return nil
	}
	target := relevantWindow(st, windows, panes, nil)
	if target == "" {
		return nil
	}
	return []string{";", "select-window", "-t", target}
}

// selectStrandWindowLocked selects the window that holds paneID.
// A failed lookup or select is logged and never fails the step.
func (e *Engine) selectStrandWindowLocked(paneID string) {
	windowByPane, err := e.tmux.listSessionPaneWindows(e.SessionName())
	if err != nil {
		logger.Warn("reed: could not list the session's panes to select the new window", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return
	}
	window, ok := windowByPane[paneID]
	if !ok {
		logger.Warn("reed: the new strand's pane is not listed, leaving the viewer where it is", "socket", e.Socket(), "session", e.SessionName(), "pane", paneID)
		return
	}
	if err := e.tmux.run("select-window", "-t", window); err != nil {
		logger.Warn("reed: could not select the new window", "socket", e.Socket(), "session", e.SessionName(), "window", window, "err", err)
	}
}
