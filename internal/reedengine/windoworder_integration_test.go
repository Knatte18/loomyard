// windoworder_integration_test.go proves against a real tmux that the window order lands where the engine places it.
// The windows of one session end up ordered: overviews by order key, the agents in start order, the shell, then hidden.
// A relaunch keeps its window's place, and a console window misnamed or before a visible window is renamed and moved.
// A viewer replacing the strand it watches lands on the replacement.
// The placement decisions are pinned by windoworder_test.go and windoworderplan_test.go.

package reedengine

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWindowOrder_RealTmux opens own windows on one session of the shared server and reads their order back.
// It calls the engine's own-window open directly, so no strand launch, state save or server boot is spent on it.
// It overrides the executable path: the detached `lym` window's stub sleeps for its first argument's seconds.
func TestWindowOrder_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	stub := lymSleepStub(t)
	e.executablePath = func() (string, error) { return stub, nil }
	consolePane := firstPaneOf(t, e)
	consoleWindow := windowOfPane(t, e, consolePane)
	st := &ReedState{SelvagePaneID: consolePane}
	// An unset follow option reads on, which would move the viewer on every open.
	mustTmuxOutput(t, e, "set-option", "-t", exactSessionWindowTarget(e.SessionName()), followSessionOption, "off")

	windows := func() []sessionWindow {
		t.Helper()
		listed, err := e.tmux.listSessionWindows(e.SessionName())
		if err != nil {
			t.Fatalf("list windows: %v", err)
		}
		return listed
	}
	wantNames := func(want ...string) {
		t.Helper()
		var got []string
		for _, w := range windows() {
			got = append(got, w.Name)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("window names in index order = %v, want %v", got, want)
		}
	}
	indexOf := func(window string) int {
		t.Helper()
		listed, ok := findSessionWindow(windows(), window)
		if !ok {
			t.Fatalf("window %s is not listed", window)
		}
		return listed.Index
	}
	// open opens a window for a strand the way an add or a relaunch does, and records the strand in the table.
	// previousPane is the pane a relaunched strand held before; empty for a first launch.
	open := func(display render.Display, name, previousPane string) Strand {
		t.Helper()
		s := Strand{GUID: name, Name: name, PaneID: previousPane, Display: display}
		paneID, err := e.openOwnWindowLocked(st, &s, name, "")
		if err != nil {
			t.Fatalf("openOwnWindowLocked(%s): %v", name, err)
		}
		s.PaneID = paneID
		st.Strands = append(st.Strands, s)
		return s
	}
	own := render.Display{Anchor: render.AnchorOwnWindow}

	t.Run("AnOldSessionIsRenamedAndMovedByTheNextOpen", func(t *testing.T) {
		mustTmuxOutput(t, e, "rename-window", "-t", consoleWindow, "tmux")
		mustTmuxOutput(t, e, "new-window", "-d", "-n", "plain", "-t", exactSessionWindowTarget(e.SessionName()))
		wantNames("tmux", "plain")

		open(own, "alpha", "")

		wantNames("plain", "alpha", shellWindowName)
	})

	var beta, gamma Strand
	t.Run("OwnWindowsOpenInStartOrderBeforeTheShell", func(t *testing.T) {
		beta = open(own, "beta", "")
		gamma = open(own, "gamma", "")
		wantNames("plain", "alpha", "beta", "gamma", shellWindowName)
	})

	t.Run("RemovingTheMiddleOneAndAddingAFourthKeepsStartOrder", func(t *testing.T) {
		mustTmuxOutput(t, e, "kill-window", "-t", windowOfPane(t, e, beta.PaneID))
		open(own, "delta", "")
		wantNames("plain", "alpha", "gamma", "delta", shellWindowName)
	})

	t.Run("RelaunchingAnAgentKeepsItsPlaceBetweenItsNeighbours", func(t *testing.T) {
		oldWindow := windowOfPane(t, e, gamma.PaneID)
		relaunched := open(own, "gamma", gamma.PaneID)
		if got, want := indexOf(windowOfPane(t, e, relaunched.PaneID)), indexOf(oldWindow)+1; got != want {
			t.Errorf("relaunched window index = %d, want %d, right after the old window", got, want)
		}
		mustTmuxOutput(t, e, "kill-window", "-t", oldWindow)
		wantNames("plain", "alpha", "gamma", "delta", shellWindowName)
	})

	t.Run("OpenedWindowsSitAfterTheShell", func(t *testing.T) {
		for _, name := range []string{"batten:one", "batten:two"} {
			if _, err := e.OpenWindow(name, []string{"300"}); err != nil {
				t.Fatalf("OpenWindow(%s): %v", name, err)
			}
		}
		wantNames("plain", "alpha", "gamma", "delta", shellWindowName, "batten:one", "batten:two")
	})

	t.Run("OverviewsOpenByOrderKeyBeforeEveryOtherWindowAndAnAgentOpensAfterThem", func(t *testing.T) {
		open(render.Display{Anchor: render.AnchorOverview, Title: "beam: prime"}, "status", "")
		wantNames("beam: prime", "plain", "alpha", "gamma", "delta", shellWindowName, "batten:one", "batten:two")

		open(render.Display{Anchor: render.AnchorOverview, Title: "pawl", Order: 1}, "pawl", "")
		wantNames("beam: prime", "pawl", "plain", "alpha", "gamma", "delta", shellWindowName, "batten:one", "batten:two")

		open(own, "after-both", "")
		wantNames("beam: prime", "pawl", "plain", "alpha", "gamma", "delta", "after-both", shellWindowName, "batten:one", "batten:two")
	})
}

// TestReplaceStrand_RealTmux replaces the strand a viewer watches, with follow on, on a booted session.
// The viewer ends on the replacement's window, for an agent and for an overview.
func TestReplaceStrand_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newColdScratchEngine(t)
	shortenWaits(e)
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	currentWindow := func() string {
		t.Helper()
		return strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{window_id}"))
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
