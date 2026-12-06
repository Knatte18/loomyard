// ownwindow_integration_test.go proves against a real tmux what only tmux shows about own-window strands.
// One cold session shows the detached window of an own-window strand that leaves the viewer where it is.
// It also shows a dead pane kept bound by remain-on-exit.
// It also shows a pane left in the shell window that keeps its process when it moves out.
// It also shows the reopening of own windows by Resume after a server restart.
// It also shows the teardown that ends a pane's shell before its command chain runs.
// A shared-server test shows the split direction of a group window.
// The resize hook that lays a shared window out again is shown in sharedwindowresize_integration_test.go.
// Which window a strand goes to is a decision of Go.
// So are which windows end and where the viewer lands.
// They are pinned offline in ownwindow_test.go and ownwindowplan_test.go.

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
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// ownWindowDisplay prints format for target through display-message on e's server.
func ownWindowDisplay(t *testing.T, e *Engine, target, format string) string {
	t.Helper()
	out, err := e.tmux.output("display-message", "-p", "-t", target, format)
	if err != nil {
		t.Fatalf("display-message %s %s: %v", target, format, err)
	}
	return strings.TrimSpace(out)
}

// ownWindowNumber reads the integer format of target.
func ownWindowNumber(t *testing.T, e *Engine, target, format string) int {
	t.Helper()
	n, err := strconv.Atoi(ownWindowDisplay(t, e, target, format))
	if err != nil {
		t.Fatalf("%s of %s: %v", format, target, err)
	}
	return n
}

// ownWindowPaneOrigin returns the left and top cell of pane.
func ownWindowPaneOrigin(t *testing.T, e *Engine, pane string) (left, top string) {
	t.Helper()
	fields := strings.Fields(ownWindowDisplay(t, e, pane, "#{pane_left} #{pane_top}"))
	if len(fields) != 2 {
		t.Fatalf("pane origin of %s = %v, want left and top", pane, fields)
	}
	return fields[0], fields[1]
}

// TestOwnWindow_RealTmux runs one cold session through the steps only a real tmux can show.
// It overrides the executable path, so the launch line of a strand runs a stub `lym`.
func TestOwnWindow_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	stub := filepath.Join(t.TempDir(), "lym")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nsleep \"$1\"\n"), 0o755); err != nil {
		t.Fatalf("write lym stub: %v", err)
	}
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
		out, err := e.tmux.output("list-panes", "-t", window, "-F", "#{pane_id}")
		if err != nil {
			t.Fatalf("list-panes %s: %v", window, err)
		}
		return strings.Fields(out)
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
	waitUntil(t, 10*time.Second, "finished own-window pane never died", func() bool { return paneDead(finished.PaneID) })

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

	if err := e.tmux.run("kill-server"); err != nil {
		t.Fatalf("kill-server: %v", err)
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

// TestJoinGroupWindowLocked_SplitsTheGroupWindowsFirstPaneDetached pins what tmux does with a join into a shared window:
// the new pane lands beside the first pane for a width split and below it for a height split,
// and the active pane stays where it was.
func TestJoinGroupWindowLocked_SplitsTheGroupWindowsFirstPaneDetached(t *testing.T) {
	tiergate.Require(t, 2)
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
