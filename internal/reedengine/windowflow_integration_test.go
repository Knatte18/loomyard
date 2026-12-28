// windowflow_integration_test.go drives a session's windows and layout against a real tmux server.
// It covers own and shared windows, window order, the Selvage pane and follow.
// It also covers the strands' window, opened windows, the session listing, the session reap and own-window status.

package reedengine

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

func TestWindowsAndLayout_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	t.Run("OwnWindow", ownWindowSurvivesItsLifecycle)
	t.Run("GroupWindowJoin", groupWindowJoinSplitsItsFirstPaneDetached)
	t.Run("WindowOrder", nextOpenRenamesAndMovesAnOldShellWindow)
	t.Run("ReplaceStrand", replacingTheViewedStrandMovesTheViewer)
	t.Run("SelvageSplit", selvageSplitsOnceBelowTheBottommostPane)
	t.Run("SelvageHealing", deadSelvageIsHealedByUp)
	runBound(t, onLinux, "Follow", followMovesTheAttachedClient)
	t.Run("StrandWindowTarget", strandWindowTargetReadsTheSession)
	runBound(t, onPOSIX, "SharedWindowResizeHook", sharedWindowResizeKeepsItsLayout)
	t.Run("OpenWindow", openWindowStartsOneDetachedWindow)
	t.Run("ListSessions", sessionListingTellsServersApart)
	t.Run("ReapSessionPanes", reapListsEveryPaneOfEveryWindow)
	t.Run("ReapSessionCallOrdering", reapListsThePanesBeforeTheKill)
	t.Run("SecondCurrentWindow", strandOpsIgnoreASecondCurrentWindow)
	t.Run("StatusOwnWindowStrands", statusReadsOwnWindowStrandsFromTheSessionListing)
}

// ownWindowSurvivesItsLifecycle runs one cold session through the steps only a real tmux can show.
func ownWindowSurvivesItsLifecycle(t *testing.T) {
	t.Parallel()
	stub := lymSleepStub(t)
	doneMarker := filepath.Join(t.TempDir(), "done")
	chainMarker := filepath.Join(t.TempDir(), "chain-ran")

	e := newColdScratchEngine(t)
	shortenWaits(e)
	e.executablePath = func() (string, error) { return stub, nil }
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	currentWindow := exactSessionWindowTarget(e.SessionName())
	shellWindow := func() string {
		t.Helper()
		st, err := LoadState(e.stateDir())
		if err != nil || st == nil || st.SelvagePaneID == "" {
			t.Fatalf("LoadState = (%+v, %v), want a persisted SelvagePaneID", st, err)
		}
		return windowOfPane(t, e, st.SelvagePaneID)
	}
	display := func(target, format string) string {
		t.Helper()
		return ownWindowDisplay(t, e, target, format)
	}
	paneDead := func(pane string) bool {
		out, err := e.tmux.output("display-message", "-p", "-t", pane, "#{pane_dead}")
		return err == nil && strings.TrimSpace(out) == "1"
	}
	windowPanes := func(window string) []string {
		t.Helper()
		return strings.Fields(mustTmuxOutput(t, e, "list-panes", "-t", window, "-F", "#{pane_id}"))
	}
	statusOf := func(guid string) (StrandStatus, bool) {
		t.Helper()
		res, err := e.Status()
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
		for _, s := range res.Strands {
			if s.GUID == guid {
				return s, true
			}
		}
		return StrandStatus{}, false
	}
	// A booted session follows the run, which would move the viewer on every add.
	// With follow off, only a viewer on the untouched shell window moves.
	if err := e.tmux.run("set-option", "-t", currentWindow, followSessionOption, "off"); err != nil {
		t.Fatalf("set %s off: %v", followSessionOption, err)
	}
	ownDisplay := render.Display{Anchor: render.AnchorOwnWindow}

	// A strand pane left in the shell window, in the shape an older binary recorded it.
	out, err := e.tmux.output("split-window", "-d", "-t", shellWindow(), "-P", "-F", "#{pane_id}", "sleep 300")
	if err != nil {
		t.Fatalf("split a leftover pane into the shell window: %v", err)
	}
	leftover := Strand{
		GUID: "stayer", Name: "stayer", Cmd: "sleep 300", ResumeCmd: "sleep 300",
		PaneID: strings.TrimSpace(out), Display: render.Display{Anchor: render.Anchor("below-parent")},
	}
	st, err := LoadState(e.stateDir())
	if err != nil || st == nil {
		t.Fatalf("LoadState = (%+v, %v)", st, err)
	}
	st.Strands = append(st.Strands, leftover)
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	leftoverPID := display(leftover.PaneID, "#{pane_pid}")

	finished, err := e.AddStrand(AddSpec{
		Role:     "finished",
		Cmd:      "touch '" + doneMarker + "'; exit",
		DoneWhen: []string{doneMarker},
		Display:  ownDisplay,
	})
	if err != nil {
		t.Fatalf("AddStrand(finished): %v", err)
	}
	pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the finished own-window pane to die", func() bool { return paneDead(finished.PaneID) })
	if runtime.GOOS == "linux" {
		if got, want := display(currentWindow, "#{window_id}"), windowOfPane(t, e, finished.PaneID); got != want {
			t.Errorf("current window = %q after the first agent opened, want the viewer moved off the untouched shell to %q", got, want)
		}
	}

	wantWindow, wantPane := display(currentWindow, "#{window_id}"), display(currentWindow, "#{pane_id}")
	chain := "sleep 300; touch '" + chainMarker + "'"
	explorer, err := e.AddStrand(AddSpec{Role: "explore", Segment: "review", Cmd: chain, ResumeCmd: chain, Display: ownDisplay})
	if err != nil {
		t.Fatalf("AddStrand(explore): %v", err)
	}

	window := windowOfPane(t, e, explorer.PaneID)
	if window == shellWindow() {
		t.Fatalf("own-window pane %s is in the shell window %s, want a window of its own", explorer.PaneID, window)
	}
	if got := display(currentWindow, "#{window_id}"); got != wantWindow {
		t.Errorf("current window = %q after the add, want it left on %q", got, wantWindow)
	}
	if got := display(currentWindow, "#{pane_id}"); got != wantPane {
		t.Errorf("active pane = %q after the add, want it left on %q", got, wantPane)
	}
	if got := display(window, "#{window_name}"); got != "explore" {
		t.Errorf("own window name = %q, want its role explore", got)
	}
	if got := display(window, "#{@lym_own}"); got != "1" {
		t.Errorf("own window @lym_own = %q, want 1", got)
	}
	if got := display(window, "#{@strand_color}"); got != "colour208" {
		t.Errorf("own window @strand_color = %q, want colour208", got)
	}
	if runtime.GOOS != "windows" {
		if got := display(window, "#{@lym_unseen}"); got != "1" {
			t.Errorf("own window @lym_unseen = %q, want 1", got)
		}
	}
	if status, ok := statusOf(explorer.GUID); !ok || !status.Live || !status.Present || !status.OwnWindow {
		t.Errorf("Status of the own-window strand = %+v (found %v), want live, present and own-window", status, ok)
	}

	// The add that came after the dead pane did not unbind it.
	if status, ok := statusOf(finished.GUID); !ok || status.PaneID != finished.PaneID || status.Live || !status.Present {
		t.Errorf("Status of the dead own-window strand = %+v (found %v), want it bound to %s, not live and present", status, ok, finished.PaneID)
	}

	// The same add moved the leftover pane out of the shell window without ending its process.
	moved := windowOfPane(t, e, leftover.PaneID)
	shell := shellWindow()
	if moved == shell {
		t.Errorf("leftover pane %s is still in the shell window %s, want it moved out", leftover.PaneID, shell)
	}
	if got := display(leftover.PaneID, "#{pane_pid}"); got != leftoverPID {
		t.Errorf("leftover pane pid = %s after the move, want it unchanged %s", got, leftoverPID)
	}
	if paneDead(leftover.PaneID) {
		t.Errorf("moved pane %s is dead, want its process kept", leftover.PaneID)
	}
	windows, err := e.tmux.listSessionWindows(e.SessionName())
	if err != nil {
		t.Fatalf("list windows: %v", err)
	}
	movedWindow, _ := findSessionWindow(windows, moved)
	shellEntry, _ := findSessionWindow(windows, shell)
	if movedWindow.Index >= shellEntry.Index {
		t.Errorf("moved window index %d, want it before the shell window at %d", movedWindow.Index, shellEntry.Index)
	}
	if panes := windowPanes(shell); len(panes) != 1 {
		t.Errorf("shell window panes = %v, want only the Selvage pane", panes)
	}

	// A worktree with a live strand gets no paused window.
	if opened, err := e.OpenPausedWindow([]string{"300"}); err != nil || opened {
		t.Errorf("OpenPausedWindow beside a live strand = (%v, %v), want (false, nil)", opened, err)
	}

	if err := e.tmux.run("kill-server"); err != nil {
		t.Fatalf("kill-server: %v", err)
	}
	// A paused worktree gets its session back with the paused window in view, and none of its strands starts.
	for _, wantOpened := range []bool{true, false} {
		if opened, err := e.OpenPausedWindow([]string{"300"}); err != nil || opened != wantOpened {
			t.Fatalf("OpenPausedWindow = (%v, %v), want (%v, nil)", opened, err, wantOpened)
		}
	}
	if got := display(currentWindow, "#{window_name} #{@lym_paused}"); got != "paused 1" {
		t.Errorf("current window's name and paused mark = %q after the restart, want paused 1", got)
	}
	if status, ok := statusOf(explorer.GUID); !ok || status.Live || status.Present {
		t.Errorf("Status of the own-window strand beside the paused window = %+v (found %v), want it kept and not started", status, ok)
	}

	if _, err := e.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}

	status, ok := statusOf(explorer.GUID)
	if !ok || !status.Live || !status.OwnWindow {
		t.Fatalf("Status of the own-window strand after Resume = %+v (found %v), want it relaunched live", status, ok)
	}
	if reopened := windowOfPane(t, e, status.PaneID); reopened == shellWindow() {
		t.Errorf("relaunched own-window pane is in the shell window %s, want a window of its own", reopened)
	}
	if got := display(currentWindow, "#{"+followSessionOption+"}"); got != "on" {
		t.Errorf("follow state = %q after the server restart, want the booted session on", got)
	}
	// With follow on, every relaunched own window takes the viewer in turn.
	// The viewer therefore ends on the last one opened, the highest-index window of an own-window strand, dead or alive.
	res, err := e.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	ownWindows := make(map[string]bool)
	for _, s := range res.Strands {
		if s.OwnWindow && s.PaneID != "" {
			ownWindows[windowOfPane(t, e, s.PaneID)] = true
		}
	}
	windows, err = e.tmux.listSessionWindows(e.SessionName())
	if err != nil {
		t.Fatalf("list windows: %v", err)
	}
	newest, newestIndex := "", -1
	for _, w := range windows {
		if ownWindows[w.ID] && w.Index > newestIndex {
			newest, newestIndex = w.ID, w.Index
		}
	}
	if got := display(currentWindow, "#{window_id}"); got != newest {
		t.Errorf("current window = %q after Resume, want the newest relaunched own window %q", got, newest)
	}
	if _, ok := statusOf(finished.GUID); ok {
		t.Errorf("finished strand %s survived Resume, want it dropped instead of relaunched", finished.GUID)
	}

	if _, err := e.Down(); err != nil {
		t.Fatalf("Down: %v", err)
	}
	if _, err := os.Stat(chainMarker); err == nil {
		t.Errorf("marker %s exists after Down, want the pane's shell ended before its command chain ran on", chainMarker)
	}
}

// groupWindowJoinSplitsItsFirstPaneDetached pins what tmux does with a join into a shared window:
// the new pane lands beside the first pane for a width split and below it for a height split,
// and the active pane stays where it was.
func groupWindowJoinSplitsItsFirstPaneDetached(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	tests := []struct {
		name        string
		splitFlag   string
		wantStacked bool
	}{
		{"WidthPutsThePanesSideBySide", "-h", false},
		{"HeightStacksThePanes", "-v", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			groupWindow, firstPane := openRawWindow(t, e, "pair")
			windows := []windowPane{{WindowID: groupWindow, Own: true, Group: "pair", PaneID: firstPane}}

			got, err := e.joinGroupWindowLocked(groupWindow, windows, tt.splitFlag)

			if err != nil {
				t.Fatalf("joinGroupWindowLocked: %v", err)
			}
			panes := strings.Fields(mustTmuxOutput(t, e, "list-panes", "-t", groupWindow, "-F", "#{pane_id}"))
			if len(panes) != 2 || !slices.Contains(panes, firstPane) || !slices.Contains(panes, got) || got == firstPane {
				t.Errorf("joinGroupWindowLocked = %q, want a new pane beside %s in window %s; panes %v", got, firstPane, groupWindow, panes)
			}
			if active := ownWindowDisplay(t, e, groupWindow, "#{pane_id}"); active != firstPane {
				t.Errorf("active pane of %s = %q, want it left on %s", groupWindow, active, firstPane)
			}
			firstLeft, firstTop := ownWindowPaneOrigin(t, e, firstPane)
			newLeft, newTop := ownWindowPaneOrigin(t, e, got)
			stacked := firstLeft == newLeft && firstTop != newTop
			sideBySide := firstTop == newTop && firstLeft != newLeft
			if tt.wantStacked && !stacked || !tt.wantStacked && !sideBySide {
				t.Errorf("panes at (%s,%s) and (%s,%s) after split %s, want stacked = %v",
					firstLeft, firstTop, newLeft, newTop, tt.splitFlag, tt.wantStacked)
			}
		})
	}
}

// nextOpenRenamesAndMovesAnOldShellWindow pins what an own-window open does to a misnamed shell window:
// it renames that window and moves it from before a visible window to the end of the index order.
func nextOpenRenamesAndMovesAnOldShellWindow(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	stub := lymSleepStub(t)
	e.executablePath = func() (string, error) { return stub, nil }
	consolePane := firstPaneOf(t, e)
	st := &ReedState{SelvagePaneID: consolePane}
	// An unset follow option reads on, which would move the viewer on the open.
	mustTmuxOutput(t, e, "set-option", "-t", exactSessionWindowTarget(e.SessionName()), followSessionOption, "off")
	wantNames := func(want ...string) {
		t.Helper()
		listed, err := e.tmux.listSessionWindows(e.SessionName())
		if err != nil {
			t.Fatalf("list windows: %v", err)
		}
		var got []string
		for _, w := range listed {
			got = append(got, w.Name)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("window names in index order = %v, want %v", got, want)
		}
	}
	mustTmuxOutput(t, e, "rename-window", "-t", windowOfPane(t, e, consolePane), "tmux")
	mustTmuxOutput(t, e, "new-window", "-d", "-n", "plain", "-t", exactSessionWindowTarget(e.SessionName()))
	wantNames("tmux", "plain")

	s := Strand{GUID: "alpha", Name: "alpha", Display: render.Display{Anchor: render.AnchorOwnWindow}}
	if _, err := e.openOwnWindowLocked(st, &s, "alpha", ""); err != nil {
		t.Fatalf("openOwnWindowLocked(alpha): %v", err)
	}

	wantNames("plain", "alpha", shellWindowName)
}

// replacingTheViewedStrandMovesTheViewer replaces the strand a viewer watches, with follow on, on a booted session.
// The viewer ends on the replacement's window, for an agent and for an overview.
func replacingTheViewedStrandMovesTheViewer(t *testing.T) {
	t.Parallel()
	e := newColdScratchEngine(t)
	shortenWaits(e)
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	currentWindow := func() string {
		t.Helper()
		return paneField(t, e, exactSessionWindowTarget(e.SessionName()), "#{window_id}")
	}
	selectWindow := func(window string) {
		t.Helper()
		mustTmuxOutput(t, e, "select-window", "-t", window)
	}
	ownDisplay := render.Display{Anchor: render.AnchorOwnWindow}
	overviewDisplay := render.Display{Anchor: render.AnchorOverview}
	add := func(name string, display render.Display) Strand {
		t.Helper()
		s, err := e.AddStrand(AddSpec{NameOverride: name, Cmd: "sleep 300", Display: display})
		if err != nil {
			t.Fatalf("AddStrand(%s): %v", name, err)
		}
		return s
	}
	overview := add("status", overviewDisplay)
	agent := add("agent", ownDisplay)

	t.Run("ReplacingTheViewedAgentLandsTheViewerOnTheReplacement", func(t *testing.T) {
		selectWindow(windowOfPane(t, e, agent.PaneID))

		replacement, err := e.ReplaceStrand(agent.GUID, AddSpec{NameOverride: "agent", Cmd: "sleep 300", Display: ownDisplay})
		if err != nil {
			t.Fatalf("ReplaceStrand(agent): %v", err)
		}

		if got, want := currentWindow(), windowOfPane(t, e, replacement.PaneID); got != want {
			t.Errorf("current window = %s, want the replacement's window %s", got, want)
		}
	})

	t.Run("ReplacingTheViewedOverviewSelectsTheNewOverviewWindow", func(t *testing.T) {
		selectWindow(windowOfPane(t, e, overview.PaneID))

		replacement, err := e.ReplaceStrand(overview.GUID, AddSpec{NameOverride: "status", Cmd: "sleep 300", Display: overviewDisplay})
		if err != nil {
			t.Fatalf("ReplaceStrand(overview): %v", err)
		}

		if got, want := currentWindow(), windowOfPane(t, e, replacement.PaneID); got != want {
			t.Errorf("current window = %s, want the new overview window %s", got, want)
		}
	})
}

// paneGeometry is the top row and width tmux reports for a pane.
type paneGeometry struct{ top, width int }

// paneGeometries returns the top row and width tmux reports for every pane of window, by pane id.
func paneGeometries(t *testing.T, e *Engine, window string) map[string]paneGeometry {
	t.Helper()
	out := mustTmuxOutput(t, e, "list-panes", "-t", window, "-F", "#{pane_id} #{pane_top} #{pane_width}")
	geometries := map[string]paneGeometry{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			t.Fatalf("list-panes line %q, want a pane id, a top and a width", line)
		}
		top, topErr := strconv.Atoi(fields[1])
		width, widthErr := strconv.Atoi(fields[2])
		if topErr != nil || widthErr != nil {
			t.Fatalf("list-panes line %q holds a non-numeric field", line)
		}
		geometries[fields[0]] = paneGeometry{top: top, width: width}
	}
	return geometries
}

// selvageSplitsOnceBelowTheBottommostPane pins how the Selvage pane is created on two stacked panes.
// The split targets the bottommost pane, with -f and without -b,
// so the new pane lands below every other pane and spans the whole window's width.
// The pane starts in Geometry.PaneCwd, not AnchorPath, which the test makes differ.
// The shell is the trailing shell-command argument of split-window, never typed with send-keys.
// The new pane's id is recorded onto the state and persisted, and the pane carries the console marker.
func selvageSplitsOnceBelowTheBottommostPane(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	e.geom.PaneCwd = t.TempDir()
	topPane := firstPaneOf(t, e)
	bottomPane := strings.TrimSpace(mustTmuxOutput(t, e, "split-window", "-d", "-v", "-t", topPane, "-P", "-F", "#{pane_id}"))
	window := windowOfPane(t, e, topPane)
	before := paneGeometries(t, e, window)
	windowWidth := ownWindowNumber(t, e, window, "#{window_width}")
	calls := recordTmuxCalls(t, e)

	st := &ReedState{Socket: e.Socket(), Session: e.SessionName()}
	if err := e.ensureSelvagePaneLocked(st); err != nil {
		t.Fatalf("ensureSelvagePaneLocked: %v", err)
	}

	after := paneGeometries(t, e, window)
	created, listed := after[st.SelvagePaneID]
	if !listed || before[st.SelvagePaneID] != (paneGeometry{}) || len(after) != len(before)+1 {
		t.Fatalf("panes after = %v, want %s added to %v", after, st.SelvagePaneID, before)
	}
	// The split shrinks the panes above it, so the new pane is compared with where they sit afterwards.
	for paneID, other := range after {
		if paneID != st.SelvagePaneID && created.top <= other.top {
			t.Errorf("Selvage pane top = %d, want it below pane %s at %d", created.top, paneID, other.top)
		}
	}
	if created.width != windowWidth {
		t.Errorf("Selvage pane width = %d, want the window's width %d", created.width, windowWidth)
	}

	splitArgs := calls.LastArgv("split-window")
	flagValue := func(flag string) string {
		t.Helper()
		at := slices.Index(splitArgs, flag)
		if at < 0 || at+1 >= len(splitArgs) {
			t.Fatalf("split-window argv %v has no %s with a value", splitArgs, flag)
		}
		return splitArgs[at+1]
	}
	if slices.Contains(splitArgs, "-b") {
		t.Errorf("split-window argv %v carries -b; want no -b (Selvage splits below, not above)", splitArgs)
	}
	if !slices.Contains(splitArgs, "-f") {
		t.Errorf("split-window argv %v carries no -f; want a split taking its rows from the whole window", splitArgs)
	}
	if got := flagValue("-t"); got != bottomPane {
		t.Errorf("split-window -t value = %q, want %q (the bottommost pane)", got, bottomPane)
	}
	if got := flagValue("-c"); got != e.geom.PaneCwd || got == e.geom.AnchorPath {
		t.Errorf("split-window -c value = %q, want Geometry.PaneCwd %q and not AnchorPath %q", got, e.geom.PaneCwd, e.geom.AnchorPath)
	}
	// The value after -F is the format; the launch line is the one argument after it.
	if at := slices.Index(splitArgs, "-F"); at < 0 || at+2 != len(splitArgs)-1 || splitArgs[at+2] != e.cfg.Shell {
		t.Errorf("split-window argv %v, want %q as its trailing shell-command argument", splitArgs, e.cfg.Shell)
	}
	if n := calls.Count("send-keys"); n != 0 {
		t.Errorf("send-keys calls = %d, want 0 (Selvage launches its own command on the split)", n)
	}

	wantPath, err := filepath.EvalSymlinks(e.geom.PaneCwd)
	if err != nil {
		t.Fatalf("resolve %s: %v", e.geom.PaneCwd, err)
	}
	pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the Selvage pane to report "+wantPath, func() bool {
		out, err := e.tmux.output("display-message", "-p", "-t", st.SelvagePaneID, "#{pane_current_path}")
		return err == nil && strings.TrimSpace(out) == wantPath
	})
	if got := paneField(t, e, st.SelvagePaneID, "#{"+consolePaneOption+"}"); got != "1" {
		t.Errorf("Selvage pane %s = %q, want the console marker 1", consolePaneOption, got)
	}
	persisted, err := LoadState(e.stateDir())
	if err != nil || persisted == nil || persisted.SelvagePaneID != st.SelvagePaneID {
		t.Errorf("persisted state = (%+v, %v), want SelvagePaneID %q", persisted, err, st.SelvagePaneID)
	}
}

// deadSelvageIsHealedByUp drives the dead-Selvage lifecycle end to end on a server of its own.
// Selvage's shell process exits, leaving its pane, the window's only one, dead (pane_dead=1 under remain-on-exit).
// The next Up must heal Selvage with a fresh pane and persist the new id.
// The shell window must hold exactly one pane after a fresh up.
// It must still hold exactly one after the healing up and after a resize-window with no client attached.
// That pane is the live Selvage, and its height equals the window's height.
// The fixture attaches no client, so window-size latest has none to follow.
// Last, the shell window is closed while the agent's window is current.
// An attach then leaves the agent's window unmarked, and an Up opens a new shell window behind it.
func deadSelvageIsHealedByUp(t *testing.T) {
	t.Parallel()
	e := newColdScratchEngine(t)
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	st, err := LoadState(e.stateDir())
	if err != nil || st == nil || st.SelvagePaneID == "" {
		t.Fatalf("LoadState after Up = (%+v, %v), want a persisted SelvagePaneID", st, err)
	}
	deadSelvageID := st.SelvagePaneID

	assertOnlySelvageFillsTheWindow(t, e, st.SelvagePaneID, "after a fresh up")

	// Kill Selvage's shell by pid: Selvage does not read stdin the way a script-driven pane would react to typed input.
	// Killing #{pane_pid} is how a real shell death looks to tmux.
	// remain-on-exit then corpses the pane (pane_dead=1), and the flip is asynchronous, so the test polls.
	live, err := e.tmux.listPanes(exactSessionWindowTarget(e.SessionName()))
	if err != nil {
		t.Fatalf("listPanes before Selvage kill: %v", err)
	}
	for _, p := range live {
		if p.ID == deadSelvageID {
			proc, err := os.FindProcess(p.PID)
			if err != nil {
				t.Fatalf("FindProcess(Selvage pane pid %d): %v", p.PID, err)
			}
			if err := proc.Kill(); err != nil {
				t.Fatalf("kill Selvage pane pid %d: %v", p.PID, err)
			}
		}
	}
	pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the Selvage pane to report dead", func() bool {
		live, err := e.tmux.listPanes(exactSessionWindowTarget(e.SessionName()))
		if err != nil {
			return false
		}
		for _, p := range live {
			if p.ID == deadSelvageID {
				return p.Dead
			}
		}
		return false
	})

	if _, err := e.Up(); err != nil {
		t.Fatalf("Up (heal) = %v, want success", err)
	}
	st, err = LoadState(e.stateDir())
	if err != nil || st == nil || st.SelvagePaneID == "" {
		t.Fatalf("LoadState after healing Up = (%+v, %v), want a persisted SelvagePaneID", st, err)
	}
	if st.SelvagePaneID == deadSelvageID {
		t.Fatalf("SelvagePaneID still names the corpse %s after the healing Up", deadSelvageID)
	}
	assertOnlySelvageFillsTheWindow(t, e, st.SelvagePaneID, "after the healing Up")

	// No client is attached, so window-size latest has none to follow and the resize holds.
	target := exactSessionWindowTarget(e.SessionName())
	if err := e.tmux.run("resize-window", "-t", target, "-x", "100", "-y", "40"); err != nil {
		t.Fatalf("resize-window: %v", err)
	}
	assertOnlySelvageFillsTheWindow(t, e, st.SelvagePaneID, "after a resize-window")

	agent, err := e.AddStrand(AddSpec{NameOverride: "agent", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand(agent): %v", err)
	}
	agentWindow := windowOfPane(t, e, agent.PaneID)
	mustTmuxOutput(t, e, "select-window", "-t", agentWindow)
	mustTmuxOutput(t, e, "kill-window", "-t", windowOfPane(t, e, st.SelvagePaneID))

	e.AttachArgv(120, 30)
	if got := ownWindowDisplay(t, e, agentWindow, "#{@lym_strands}"); got != "" {
		t.Errorf("agent window @lym_strands = %q after an attach with the shell window closed, want it unset", got)
	}

	if _, err := e.Up(); err != nil {
		t.Fatalf("Up with the shell window closed: %v", err)
	}
	st, err = LoadState(e.stateDir())
	if err != nil || st == nil || st.SelvagePaneID == "" {
		t.Fatalf("LoadState after Up with the shell window closed = (%+v, %v), want a persisted SelvagePaneID", st, err)
	}
	windowByPane, err := e.tmux.listSessionPaneWindows(e.SessionName())
	if err != nil {
		t.Fatalf("list the session's panes: %v", err)
	}
	if got := windowByPane[agent.PaneID]; got != agentWindow {
		t.Errorf("agent pane window = %q after Up, want it left in %q", got, agentWindow)
	}
	windows, err := e.tmux.listSessionWindows(e.SessionName())
	if err != nil {
		t.Fatalf("list the session's windows: %v", err)
	}
	if len(windows) != 2 || windows[0].ID != agentWindow || windows[1].Name != shellWindowName || windows[1].ID != windowByPane[st.SelvagePaneID] {
		t.Errorf("windows = %+v with panes %v, want the agent's window %s and then a new shell window holding %s", windows, windowByPane, agentWindow, st.SelvagePaneID)
	}
}

// assertOnlySelvageFillsTheWindow asserts that the shell window lists exactly one pane: the alive Selvage selvagePaneID.
// That pane's height must equal the window's height.
func assertOnlySelvageFillsTheWindow(t *testing.T, e *Engine, selvagePaneID, step string) {
	t.Helper()
	target := exactSessionWindowTarget(e.SessionName())
	live, err := e.tmux.listPanes(target)
	if err != nil {
		t.Fatalf("(%s) listPanes: %v", step, err)
	}
	if len(live) != 1 || live[0].ID != selvagePaneID {
		t.Fatalf("(%s) panes = %+v, want exactly the Selvage pane %s", step, live, selvagePaneID)
	}
	if live[0].Dead {
		t.Errorf("(%s) Selvage pane %s reports dead", step, selvagePaneID)
	}
	if windowHeight := ownWindowNumber(t, e, target, "#{window_height}"); live[0].Height != windowHeight {
		t.Errorf("(%s) Selvage pane %s height = %d, want the window's height %d", step, selvagePaneID, live[0].Height, windowHeight)
	}
}

// followMovesTheAttachedClient runs its steps in order on one cold session with one attached client.
// A select-window moves the attached client.
// A run start, FollowRun and FollowSession each land it on the agent window.
// A session name with a space and a hash, and an unknown session, behave as real tmux targets;
// a resume of a live session changes no follow state.
func followMovesTheAttachedClient(t *testing.T) {
	t.Parallel()
	e := newColdScratchEngine(t)
	shortenWaits(e)
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	session := exactSessionWindowTarget(e.SessionName())
	display := func(target, format string) string {
		t.Helper()
		return paneField(t, e, target, format)
	}
	currentWindow := func() string {
		t.Helper()
		return display(session, "#{window_id}")
	}
	selectWindow := func(window string) {
		t.Helper()
		mustTmuxOutput(t, e, "select-window", "-t", window)
	}
	setFollow := func(value string) {
		t.Helper()
		mustTmuxOutput(t, e, "set-option", "-t", session, followSessionOption, value)
	}
	assertFollow := func(want string) {
		t.Helper()
		if got := display(session, "#{"+followSessionOption+"}"); got != want {
			t.Errorf("%s = %q, want %q", followSessionOption, got, want)
		}
	}
	clientNames := func() []string {
		t.Helper()
		return strings.Fields(mustTmuxOutput(t, e, "list-clients", "-t", exactSessionTarget(e.SessionName()), "-F", "#{client_name}"))
	}
	// assertClientOn asserts the one attached client shows window right now.
	assertClientOn := func(window, what string) {
		t.Helper()
		clients := clientNames()
		if len(clients) != 1 {
			t.Fatalf("%s: attached clients = %v, want one", what, clients)
		}
		if got := display(clients[0], "#{window_id}"); got != window {
			t.Errorf("%s: client %s shows window %s, want %s", what, clients[0], got, window)
		}
	}
	st, err := LoadState(e.stateDir())
	if err != nil || st == nil || st.SelvagePaneID == "" {
		t.Fatalf("LoadState = (%+v, %v), want a persisted SelvagePaneID", st, err)
	}
	shell := windowOfPane(t, e, st.SelvagePaneID)
	startInPTY(t, append([]string{e.cfg.Tmux}, e.AttachArgv(120, 30)...), 120, 30)
	pollkit.WaitFor(t, tmuxLongTimeout, tmuxPollInterval, "the attached client to show the shell window", func() bool {
		clients := clientNames()
		return len(clients) == 1 && display(clients[0], "#{window_id}") == shell
	})
	socketPath := display(session, "#{socket_path}")

	var agentWindow string
	t.Run("ABootedSessionFollowsAndANewAgentMovesTheAttachedClient", func(t *testing.T) {
		assertFollow("on")
		agent, err := e.AddStrand(AddSpec{NameOverride: "agent", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
		if err != nil {
			t.Fatalf("AddStrand(agent): %v", err)
		}
		agentWindow = windowOfPane(t, e, agent.PaneID)
		assertClientOn(agentWindow, "after the agent add")
	})

	t.Run("FollowRunTurnsFollowOnAndMovesTheClient", func(t *testing.T) {
		setFollow("off")
		selectWindow(shell)
		assertClientOn(shell, "after select-window")

		if err := e.FollowRun(); err != nil {
			t.Fatalf("FollowRun: %v", err)
		}

		assertFollow("on")
		assertClientOn(agentWindow, "after FollowRun")
	})

	t.Run("FollowSessionTurnsFollowOnAndMovesTheClient", func(t *testing.T) {
		setFollow("off")
		selectWindow(shell)

		if err := FollowSession(e.cfg.Tmux, socketPath, e.SessionName()); err != nil {
			t.Fatalf("FollowSession: %v", err)
		}

		assertFollow("on")
		assertClientOn(agentWindow, "after FollowSession")
	})

	t.Run("FollowSessionTakesASessionNameWithASpaceAndAHashAndRefusesAnUnknownOne", func(t *testing.T) {
		odd := e.SessionName() + " my sess #1"
		mustTmuxOutput(t, e, "new-session", "-d", "-s", odd)
		t.Cleanup(func() { _ = e.tmux.run("kill-session", "-t", exactSessionTarget(odd)) })
		oddTarget := exactSessionWindowTarget(odd)
		window := strings.TrimSpace(mustTmuxOutput(t, e, "new-window", "-d", "-P", "-F", "#{window_id}", "-t", oddTarget))
		mustTmuxOutput(t, e, "set-option", "-w", "-t", window, ownWindowOption, "1")

		if err := FollowSession(e.cfg.Tmux, socketPath, odd); err != nil {
			t.Fatalf("FollowSession(%q): %v", odd, err)
		}
		if got := display(oddTarget, "#{window_id}"); got != window {
			t.Errorf("current window of %q = %s, want %s", odd, got, window)
		}
		if got := display(oddTarget, "#{"+followSessionOption+"}"); got != "on" {
			t.Errorf("%s of %q = %q, want on", followSessionOption, odd, got)
		}

		if err := FollowSession(e.cfg.Tmux, socketPath, "no-such-session"); err == nil {
			t.Error("FollowSession on an unknown session = nil, want an error")
		} else if !strings.Contains(err.Error(), `session "no-such-session"`) {
			t.Errorf("FollowSession on an unknown session error = %q, want it to name the session", err)
		}
	})

	t.Run("AResumeOfALiveSessionChangesNoFollowState", func(t *testing.T) {
		setFollow("off")
		selectWindow(shell)

		if _, err := e.Resume(); err != nil {
			t.Fatalf("Resume: %v", err)
		}

		assertFollow("off")
		if got := currentWindow(); got != shell {
			t.Errorf("current window = %s after Resume, want the viewer left on the shell %s", got, shell)
		}
	})
}

// strandWindowTargetReadsTheSession pins what the strands' window seam reads from a real session.
func strandWindowTargetReadsTheSession(t *testing.T) {
	t.Parallel()

	// shape is what a case's setup prepares: the state to resolve and the target to expect.
	type shape struct {
		state *ReedState
		// want is the target the seam returns; empty when it returns an error.
		want string
	}
	tests := []struct {
		name  string
		setup func(t *testing.T, e *Engine, current string) shape
		// wantLists counts the session-wide pane listings, wantMarkLists the marker window listings.
		wantLists     int
		wantMarkLists int
		wantErr       bool
	}{
		{
			name: "SelvageWindowWinsOverAMarkedWindow",
			setup: func(t *testing.T, e *Engine, current string) shape {
				marked, strandPane := openRawWindow(t, e, "")
				mustTmuxOutput(t, e, "set-option", "-w", "-t", marked, "@lym_strands", "1")
				selvage := firstPaneOf(t, e)
				return shape{&ReedState{SelvagePaneID: selvage, Strands: []Strand{{PaneID: strandPane}}}, windowOfPane(t, e, selvage)}
			},
			wantLists: 1,
		},
		{
			name: "DeadSelvageCorpseStillResolves",
			setup: func(t *testing.T, e *Engine, current string) shape {
				window, pane := openRawWindow(t, e, "")
				leaveCorpse(t, e, window, pane)
				return shape{&ReedState{SelvagePaneID: pane}, window}
			},
			wantLists: 1,
		},
		{
			name: "RecordedPaneOfAnotherSessionCountsAsAbsent",
			setup: func(t *testing.T, e *Engine, current string) shape {
				foreign := otherSessionPane(t, e)
				return shape{&ReedState{SelvagePaneID: foreign, Strands: []Strand{{PaneID: foreign}}}, current}
			},
			wantLists:     1,
			wantMarkLists: 1,
		},
		{
			name: "MarkerListingFailureIsReturned",
			setup: func(t *testing.T, e *Engine, current string) shape {
				mustTmuxOutput(t, e, "kill-session", "-t", exactSessionTarget(e.SessionName()))
				return shape{state: &ReedState{}}
			},
			wantErr:       true,
			wantMarkLists: 1,
		},
		{
			name: "ListingFailureIsReturned",
			setup: func(t *testing.T, e *Engine, current string) shape {
				selvage := firstPaneOf(t, e)
				mustTmuxOutput(t, e, "kill-session", "-t", exactSessionTarget(e.SessionName()))
				return shape{state: &ReedState{SelvagePaneID: selvage}}
			},
			wantErr:   true,
			wantLists: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			current := exactSessionWindowTarget(e.SessionName())
			s := tt.setup(t, e, current)
			calls := recordTmuxCalls(t, e)

			got, err := e.tmux.strandWindowTarget(e.SessionName(), s.state)

			if (err != nil) != tt.wantErr {
				t.Fatalf("strandWindowTarget() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != s.want {
				t.Errorf("strandWindowTarget() = %q, want %q", got, s.want)
			}
			if lists := calls.Count(sessionListVerb); lists != tt.wantLists {
				t.Errorf("session listings = %d, want %d", lists, tt.wantLists)
			}
			if lists := calls.Count(markerListVerb); lists != tt.wantMarkLists {
				t.Errorf("marker listings = %d, want %d", lists, tt.wantMarkLists)
			}
			if tt.wantMarkLists > 0 {
				want := []string{"list-windows", "-t", exactSessionTarget(e.SessionName()), "-F", strandsMarkerFormat}
				if argv := calls.LastArgv(markerListVerb); !slices.Equal(argv, want) {
					t.Errorf("marker listing argv = %v, want %v", argv, want)
				}
			}
			if tt.wantLists > 0 {
				want := []string{"list-panes", "-s", "-t", exactSessionTarget(e.SessionName()), "-F", sessionPaneWindowFormat}
				if argv := calls.LastArgv(sessionListVerb); !slices.Equal(argv, want) {
					t.Errorf("listing argv = %v, want %v", argv, want)
				}
			}
		})
	}
}

// sharedWindowResizeKeepsItsLayout pins the window-resized hook that a shared window's layout installs.
// A resize lays the panes out evenly again in the configured split, and a zoomed window stays zoomed.
// psmux lacks set-hook, so it does not run on Windows.
func sharedWindowResizeKeepsItsLayout(t *testing.T) {
	t.Parallel()
	// sharedPair opens a window of two joined panes laid out as production lays a shared window out.
	sharedPair := func(t *testing.T, e *Engine) (window, first, second string) {
		t.Helper()
		window, first = openRawWindow(t, e, "pair")
		splitFlag, _, err := windowSplitLayout(e.cfg.WindowSplit)
		if err != nil {
			t.Fatalf("windowSplitLayout: %v", err)
		}
		second, err = e.joinGroupWindowLocked(window, []windowPane{{WindowID: window, Own: true, Group: "pair", PaneID: first}}, splitFlag)
		if err != nil {
			t.Fatalf("joinGroupWindowLocked: %v", err)
		}
		if warning := e.relayoutSharedWindowsLocked([]string{window}); warning != "" {
			t.Fatalf("relayoutSharedWindowsLocked = %q, want no warning", warning)
		}
		return window, first, second
	}
	grow := func(t *testing.T, e *Engine, window string) {
		t.Helper()
		grown := strconv.Itoa(ownWindowNumber(t, e, window, "#{window_width}") + 40)
		if err := e.tmux.run("resize-window", "-t", window, "-x", grown); err != nil {
			t.Fatalf("resize-window -x %s: %v", grown, err)
		}
	}

	t.Run("ResizeKeepsTheConfiguredSplitAndLeavesAZoomedWindowZoomed", func(t *testing.T) {
		t.Parallel()
		e := newSharedServerEngine(t)
		zoomed, zoomedFirst, _ := sharedPair(t, e)
		control, controlFirst, controlSecond := sharedPair(t, e)
		if err := e.tmux.run("resize-pane", "-t", controlFirst, "-x", "10"); err != nil {
			t.Fatalf("resize-pane: %v", err)
		}
		if err := e.tmux.run("resize-pane", "-Z", "-t", zoomedFirst); err != nil {
			t.Fatalf("resize-pane -Z: %v", err)
		}

		// The control window's hook fires after the zoomed window's, so its even layout shows the zoomed hook has run.
		grow(t, e, zoomed)
		grow(t, e, control)
		pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the control window's panes to take equal widths", func() bool {
			difference := ownWindowNumber(t, e, controlFirst, "#{pane_width}") - ownWindowNumber(t, e, controlSecond, "#{pane_width}")
			return difference >= -1 && difference <= 1
		})

		if got := ownWindowDisplay(t, e, zoomed, "#{window_zoomed_flag}"); got != "1" {
			t.Errorf("window_zoomed_flag = %q after the resize, want the window left zoomed", got)
		}
	})

	t.Run("ResizeKeepsAHeightSplitStacked", func(t *testing.T) {
		t.Parallel()
		e := newSharedServerEngine(t)
		e.cfg.WindowSplit = "height"
		window, first, second := sharedPair(t, e)

		grow(t, e, window)

		pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the shared window to keep the height split after a resize", func() bool {
			firstLeft, firstTop := ownWindowPaneOrigin(t, e, first)
			secondLeft, secondTop := ownWindowPaneOrigin(t, e, second)
			return firstLeft == secondLeft && firstTop != secondTop &&
				ownWindowNumber(t, e, first, "#{pane_width}") == ownWindowNumber(t, e, window, "#{window_width}")
		})
	})
}

// openWindowStartsOneDetachedWindow runs its steps in order on one session of the shared server.
// The window opens detached without moving the current window.
// It carries @lym_hidden and reads remain-on-exit off while the session's other windows keep their value.
// It closes when its command exits, also when it exits at once.
// A second call while it is live starts nothing.
// A dead hidden window of its name is killed and replaced, and the new window starts in the told directory.
// It overrides the executable path so the window's `lym` is a stub that sleeps for its first argument's seconds.
func openWindowStartsOneDetachedWindow(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	stub := lymSleepStub(t)
	e.executablePath = func() (string, error) { return stub, nil }
	strandWindow := windowOfPane(t, e, firstPaneOf(t, e))
	mustTmuxOutput(t, e, "set-option", "-w", "-t", strandWindow, "remain-on-exit", "on")
	currentWindow := func() string {
		t.Helper()
		return paneField(t, e, exactSessionWindowTarget(e.SessionName()), "#{window_id}")
	}
	remainOnExit := func(window string) string {
		t.Helper()
		return paneField(t, e, window, "#{remain-on-exit}")
	}

	var opened WindowResult
	t.Run("OpensDetachedWithRemainOnExitOffAndLeavesTheOtherWindowAlone", func(t *testing.T) {
		var err error
		opened, err = e.OpenWindow("batten:one", []string{"300"})
		if err != nil {
			t.Fatalf("OpenWindow = %v, want nil", err)
		}
		if opened.Existing || opened.Name != "batten:one" || !strings.HasPrefix(opened.WindowID, "@") {
			t.Fatalf("OpenWindow = %+v, want a started window named batten:one with a window id", opened)
		}
		if got := currentWindow(); got != strandWindow {
			t.Errorf("current window = %q after opening, want it left on the first window %q", got, strandWindow)
		}
		if got := remainOnExit(opened.WindowID); got != "off" {
			t.Errorf("new window remain-on-exit = %q, want off", got)
		}
		if got := remainOnExit(strandWindow); got != "on" {
			t.Errorf("first window remain-on-exit = %q, want on", got)
		}
		if got := paneField(t, e, opened.WindowID, "#{@lym_hidden}"); got != "1" {
			t.Errorf("new window @lym_hidden = %q, want 1", got)
		}
	})

	t.Run("ASecondCallWhileLiveStartsNothing", func(t *testing.T) {
		again, err := e.OpenWindow("batten:one", []string{"300"})
		if err != nil {
			t.Fatalf("OpenWindow (second) = %v, want nil", err)
		}
		if !again.Existing || again.WindowID != opened.WindowID {
			t.Errorf("OpenWindow (second) = %+v, want the existing window %q", again, opened.WindowID)
		}
	})

	t.Run("ADeadHiddenWindowOfThatNameIsKilledAndReplacedInTheToldDirectory", func(t *testing.T) {
		const name = "batten:dead"
		deadWindow, deadPane := openRawWindow(t, e, name)
		mustTmuxOutput(t, e, "set-option", "-w", "-t", deadWindow, "@lym_hidden", "1")
		leaveCorpse(t, e, deadWindow, deadPane)
		dir := t.TempDir()

		got, err := e.OpenWindowIn(name, dir, []string{"300"})

		if err != nil {
			t.Fatalf("OpenWindowIn = %v, want nil", err)
		}
		if got.Existing || got.WindowID == deadWindow || !strings.HasPrefix(got.WindowID, "@") {
			t.Fatalf("OpenWindowIn = %+v, want a started window other than the dead one %q", got, deadWindow)
		}
		listed := sessionWindowIDs(t, e)
		if slices.Contains(listed, deadWindow) || !slices.Contains(listed, got.WindowID) {
			t.Errorf("windows = %v, want the dead window %s gone and the new window %s listed", listed, deadWindow, got.WindowID)
		}
		wantPath, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatalf("resolve %s: %v", dir, err)
		}
		pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "the new window's pane to report "+wantPath, func() bool {
			out, err := e.tmux.output("display-message", "-p", "-t", got.WindowID, "#{pane_current_path}")
			return err == nil && strings.TrimSpace(out) == wantPath
		})
	})

	for _, tt := range []struct{ name, seconds string }{{"ClosesWhenItsCommandExits", "1"}, {"ClosesWhenItsCommandExitsAtOnce", "0"}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := e.OpenWindow("batten:"+tt.seconds, []string{tt.seconds})
			if err != nil {
				t.Fatalf("OpenWindow = %v, want nil", err)
			}
			pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "window "+res.WindowID+" to close after its command exited", func() bool {
				return !slices.Contains(sessionWindowIDs(t, e), res.WindowID)
			})
		})
	}
}

// sessionWindowIDs returns the ids of the windows of e's session.
func sessionWindowIDs(t *testing.T, e *Engine) []string {
	t.Helper()
	return strings.Fields(mustTmuxOutput(t, e, "list-windows", "-t", exactSessionTarget(e.SessionName()), "-F", "#{window_id}"))
}

// sessionListingTellsServersApart runs its steps in order on one server of its own.
// It asserts the server's whole session set.
// It tells an empty server, a server with sessions and a missing server apart.
func sessionListingTellsServersApart(t *testing.T) {
	t.Parallel()
	tmuxPath := newSharedServerEngine(t).cfg.Tmux
	key := tmuxkit.Socket(t, tmuxPath)
	cmd := NewTmuxCmd(tmuxPath, key)

	t.Run("AnEmptyServerListsNothingWithoutAnError", func(t *testing.T) {
		got, err := ListSessions(tmuxPath, key)
		if err != nil || len(got) != 0 {
			t.Errorf("ListSessions on a server with no session = (%v, %v), want an empty list and nil", got, err)
		}
	})

	t.Run("EveryReedSessionOfTheServerIsListed", func(t *testing.T) {
		want := []string{"alpha", "beta", "gamma"}
		for _, name := range want {
			if err := cmd.run("new-session", "-d", "-s", name); err != nil {
				t.Fatalf("new-session %s: %v", name, err)
			}
			if err := cmd.run("set-option", "-t", exactSessionWindowTarget(name), reedSessionOption, "1"); err != nil {
				t.Fatalf("mark session %s: %v", name, err)
			}
		}
		got, err := ListSessions(tmuxPath, key)
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("ListSessions = %v, want %v", got, want)
		}
	})

	t.Run("AServerThatStoppedAnsweringIsNoServer", func(t *testing.T) {
		if err := cmd.run("kill-server"); err != nil {
			t.Fatalf("kill-server: %v", err)
		}
		// kill-server returns before the server exits, and a listing that reaches the dying server fails otherwise,
		// so the listing is read until the server is gone.
		pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "ListSessions to answer no server after kill-server", func() bool {
			_, err := ListSessions(tmuxPath, key)
			return err != nil && IsNoServer(err)
		})
	})

	t.Run("AKeyNothingEverListenedOnIsNoServer", func(t *testing.T) {
		absent := key + "-never-started-" + strconv.Itoa(os.Getpid())
		if _, err := ListSessions(tmuxPath, absent); err == nil || !IsNoServer(err) {
			t.Errorf("ListSessions on an absent socket error = %v, want one IsNoServer admits", err)
		}
	})
}

// livePanesOfSession returns the panes of every window of e's session, from tmux's own fields.
func livePanesOfSession(t *testing.T, e *Engine) []LivePane {
	t.Helper()
	out := mustTmuxOutput(t, e, "list-panes", "-s", "-t", exactSessionTarget(e.SessionName()),
		"-F", "#{pane_id} #{pane_dead} #{pane_top} #{pane_width} #{pane_height} #{pane_pid}")
	var panes []LivePane
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 6 {
			t.Fatalf("list-panes line %q, want six fields", line)
		}
		numbers := make([]int, 4)
		for i, field := range fields[2:] {
			n, err := strconv.Atoi(field)
			if err != nil {
				t.Fatalf("list-panes field %q: %v", field, err)
			}
			numbers[i] = n
		}
		panes = append(panes, LivePane{ID: fields[0], Dead: fields[1] == "1", Top: numbers[0], Width: numbers[1], Height: numbers[2], PID: numbers[3]})
	}
	return panes
}

// reapListsEveryPaneOfEveryWindow pins the reap seam's listing against the panes tmux reports for two windows.
func reapListsEveryPaneOfEveryWindow(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	openRawWindow(t, e, "")
	want := livePanesOfSession(t, e)
	calls := recordTmuxCalls(t, e)

	got, err := reapSessionPanes(e.tmux, e.SessionName())

	if err != nil {
		t.Fatalf("reapSessionPanes() unexpected error: %v", err)
	}
	if len(got) != len(want) || len(want) < 2 {
		t.Fatalf("reapSessionPanes() = %+v, want the %d panes of two windows: %+v", got, len(want), want)
	}
	for i := range want {
		if got[i].ID != want[i].ID || got[i].Dead != want[i].Dead || got[i].Top != want[i].Top ||
			got[i].Width != want[i].Width || got[i].Height != want[i].Height || got[i].PID != want[i].PID {
			t.Errorf("reapSessionPanes()[%d] = %+v, want the fields of %+v", i, got[i], want[i])
		}
	}
	listings := calls.ArgvFor(sessionListVerb)
	if len(listings) != 1 || !slices.Equal(listings[0][:4], []string{"list-panes", "-s", "-t", exactSessionTarget(e.SessionName())}) {
		t.Errorf("reapSessionPanes() listed with %v, want one session-wide list-panes -s -t %s", listings, exactSessionTarget(e.SessionName()))
	}
}

// reapListsThePanesBeforeTheKill pins that the pane listing runs before kill-session.
// The listing feeds the reap roots, and a listing failure does not keep the kill from being issued.
// For a session tmux does not know, the issued kill-session itself reports the missing session.
func reapListsThePanesBeforeTheKill(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		sessionExists bool
	}{
		{name: "list-panes then kill-session", sessionExists: true},
		{name: "list-panes failure still reaches kill-session", sessionExists: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			session := e.SessionName()
			if !tt.sessionExists {
				session += "-absent"
			}
			wantPIDs := []int{}
			if tt.sessionExists {
				for _, pane := range livePanesOfSession(t, e) {
					wantPIDs = append(wantPIDs, pane.PID)
				}
			}
			calls := recordTmuxCalls(t, e)

			live, panesErr := reapSessionPanes(e.tmux, session)
			if tt.sessionExists != (panesErr == nil) {
				t.Fatalf("reapSessionPanes() error = %v, want an error exactly when the session is absent", panesErr)
			}
			roots := sessionReapRoots(live)
			if !slices.Equal(roots, wantPIDs) && !(len(roots) == 0 && len(wantPIDs) == 0) {
				t.Errorf("sessionReapRoots(live) = %v, want the pids tmux reports for the session's panes: %v", roots, wantPIDs)
			}
			killErr := reapSessionKill(e.tmux, session)

			if want := []string{sessionListVerb, "kill-session"}; !slices.Equal(calls.Sequence(), want) {
				t.Errorf("call sequence = %v, want %v", calls.Sequence(), want)
			}
			if tt.sessionExists != (killErr == nil) {
				t.Errorf("reapSessionKill() error = %v, want an error exactly when the session is absent", killErr)
			}
			if up, err := e.tmux.hasSession(session); err != nil || up {
				t.Errorf("hasSession(%s) after the kill = (%v, %v), want (false, nil)", session, up, err)
			}
		})
	}
}

// strandOpsIgnoreASecondCurrentWindow pins the window seam against a real multiplexer:
// with another window made current in the session, the seam still resolves the window holding the strands.
// An enumeration op, AddStrand, lands the new strand in a window of its own.
// The other window's pane stays unreaped, and the session-scoped pane-generation read still answers.
func strandOpsIgnoreASecondCurrentWindow(t *testing.T) {
	t.Parallel()
	e := newColdScratchEngine(t)
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	first, err := e.AddStrand(AddSpec{Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand (first): %v", err)
	}
	st, err := LoadState(e.stateDir())
	if err != nil || st == nil {
		t.Fatalf("LoadState = (%+v, %v), want a readable state", st, err)
	}
	strandWindow := windowOfPane(t, e, st.SelvagePaneID)

	otherPane, err := e.tmux.output("new-window", "-P", "-F", "#{pane_id}", "-t", exactSessionWindowTarget(e.SessionName()), "-n", "other", "sleep 300")
	if err != nil {
		t.Fatalf("new-window: %v", err)
	}
	otherPane = strings.TrimSpace(otherPane)
	otherWindow := windowOfPane(t, e, otherPane)
	if otherWindow == strandWindow {
		t.Fatalf("second window id = %q, want it apart from the strand window %q", otherWindow, strandWindow)
	}

	target, err := e.storedStrandWindowTarget()
	if err != nil {
		t.Fatalf("storedStrandWindowTarget: %v", err)
	}
	if target != strandWindow {
		t.Errorf("strand window target = %q with %q current, want the strand window %q", target, otherWindow, strandWindow)
	}

	second, err := e.AddStrand(AddSpec{Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand (second) with another window current: %v", err)
	}
	for _, guid := range []string{first.GUID, second.GUID} {
		after, err := LoadState(e.stateDir())
		if err != nil || after == nil {
			t.Fatalf("LoadState = (%+v, %v), want a readable state", after, err)
		}
		idx := slices.IndexFunc(after.Strands, func(s Strand) bool { return s.GUID == guid })
		if idx == -1 {
			t.Fatalf("strand %q missing from state %+v", guid, after.Strands)
		}
		if got := windowOfPane(t, e, after.Strands[idx].PaneID); got == strandWindow || got == otherWindow {
			t.Errorf("strand %q pane is in window %q, want a window of its own apart from the strand window %q and the other window %q", guid, got, strandWindow, otherWindow)
		}
	}
	if got := windowOfPane(t, e, otherPane); got != otherWindow {
		t.Errorf("the other window's pane is in window %q, want it left in %q", got, otherWindow)
	}

	if err := e.withOpLock(func() error {
		_, err := e.paneGenerationLocked(e.SessionName())
		return err
	}); err != nil {
		t.Errorf("pane-generation read with another window current: %v", err)
	}
}

// strandReading is the part of a StrandStatus that depends on what tmux lists for the strand's pane.
type strandReading struct {
	live, present, ownWindow bool
	down                     DownCause
	elsewhere                string
	panePID                  int
}

// statusReadsOwnWindowStrandsFromTheSessionListing pins how Status reads an own-window strand's pane:
// from the session-wide listing, alive is live, dead is present but not live, and one in no listing is neither.
// It also pins the pane pid: the listed pid for a live pane, and 0 for a dead pane and for one in no listing.
// A pane the session lacks is looked up once across the server.
// Found in another session, its row names the placement; found nowhere, the row names none.
// Each row that is not live names its down cause: a dead pane, a pane elsewhere, an unlisted pane or the start shell.
// A strand bound to no pane reads as unlisted.
// The pane age is stubbed past the launch grace, so a pane showing only its start shell reads as down.
func statusReadsOwnWindowStrandsFromTheSessionListing(t *testing.T) {
	t.Parallel()
	e := newSharedServerEngine(t)
	e.paneAge = func(int) (time.Duration, bool) { return 2 * launchGrace, true }
	selvagePane := firstPaneOf(t, e)

	sharedPane := splitPane(t, e, selvagePane, foregroundPaneCommand)
	_, alivePane := openPaneWindow(t, e, foregroundPaneCommand)

	deadWindow, deadPane := openPaneWindow(t, e, "cat")
	setWindowOption(t, e, deadWindow, "remain-on-exit", "on")
	mustTmuxOutput(t, e, "send-keys", "-t", deadPane, "C-d")
	pollkit.WaitFor(t, tmuxTimeout, tmuxPollInterval, "pane "+deadPane+" to die", func() bool {
		return paneField(t, e, deadPane, "#{pane_dead}") == "1"
	})

	_, shellOnlyPane := openPaneWindow(t, e, "")
	waitForShellPrompt(t, e, shellOnlyPane)

	// The engine pane starts as the shell, as a launched strand does, and the shell hands the pane to a long-running command.
	_, enginePane := openPaneWindow(t, e, "")
	waitForShellPrompt(t, e, enginePane)
	mustTmuxOutput(t, e, "send-keys", "-t", enginePane, "-l", "exec sleep 300")
	mustTmuxOutput(t, e, "send-keys", "-t", enginePane, "Enter")
	waitForPaneCommand(t, e, enginePane, "sleep")

	otherSession := e.SessionName() + "-other"
	elsewherePane := strings.TrimSpace(mustTmuxOutput(t, e, "new-session", "-d", "-P", "-F", "#{pane_id}", "-s", otherSession, foregroundPaneCommand))
	t.Cleanup(func() {
		// Best-effort: the session may already be gone.
		_ = e.tmux.run("kill-session", "-t", exactSessionTarget(otherSession))
	})
	wantElsewhere := otherSession + ":" + paneField(t, e, elsewherePane, "#{window_index}")

	endedWindow, endedPane := openPaneWindow(t, e, foregroundPaneCommand)
	if err := e.tmux.run("kill-window", "-t", endedWindow); err != nil {
		t.Fatalf("kill-window %s: %v", endedWindow, err)
	}

	own := render.Display{Anchor: render.AnchorOwnWindow}
	st := &ReedState{
		SelvagePaneID: selvagePane,
		Strands: []Strand{
			{GUID: "w", Name: "w", PaneID: sharedPane},
			{GUID: "alive", Name: "alive", PaneID: alivePane, Display: own},
			{GUID: "dead", Name: "dead", PaneID: deadPane, Display: own},
			{GUID: "gone", Name: "gone", PaneID: elsewherePane, Display: own},
			{GUID: "shellonly", Name: "shellonly", PaneID: shellOnlyPane, Display: own},
			{GUID: "engine", Name: "engine", PaneID: enginePane, Display: own},
			{GUID: "nowhere", Name: "nowhere", PaneID: endedPane, Display: own},
			{GUID: "unbound", Name: "unbound", Display: own},
		},
	}
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	want := map[string]strandReading{
		"w":         {live: true, present: true, panePID: panePID(t, e, sharedPane)},
		"alive":     {live: true, present: true, ownWindow: true, panePID: panePID(t, e, alivePane)},
		"dead":      {present: true, ownWindow: true, down: DownPaneDead},
		"gone":      {ownWindow: true, down: DownPaneElsewhere, elsewhere: wantElsewhere},
		"shellonly": {present: true, ownWindow: true, down: DownStartShell, panePID: panePID(t, e, shellOnlyPane)},
		"engine":    {live: true, present: true, ownWindow: true, panePID: panePID(t, e, enginePane)},
		"nowhere":   {ownWindow: true, down: DownPaneUnlisted},
		"unbound":   {ownWindow: true, down: DownPaneUnlisted},
	}
	calls := recordTmuxCalls(t, e)

	result, err := e.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}

	if got := calls.Count(serverListVerb); got != 1 {
		t.Errorf("server-wide pane lookups = %d, want 1", got)
	}
	if len(result.Strands) != len(want) {
		t.Fatalf("Status reported %d strands, want %d", len(result.Strands), len(want))
	}
	for _, s := range result.Strands {
		got := strandReading{s.Live, s.Present, s.OwnWindow, s.Down, s.Elsewhere, s.PanePID}
		if got != want[s.GUID] {
			t.Errorf("Status of strand %q = %+v, want %+v", s.GUID, got, want[s.GUID])
		}
	}
}
