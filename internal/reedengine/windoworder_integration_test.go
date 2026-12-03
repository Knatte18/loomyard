// windoworder_integration_test.go proves the window order against a real tmux.
// The session's windows are ordered: the overview first, the agents in start order, then the window named shell.
// The hidden windows come last.
// A relaunch keeps its window's place, and a session booted by an older lym is brought into that order.
// One cold session serves every step.
// The shell window check renames and moves the console window only when it is misnamed or before a visible window.

package reedengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWindowOrder_RealTmux runs its steps in order on one cold session.
// It overrides the executable path: the detached `lym` window's stub sleeps for its first argument's seconds.
func TestWindowOrder_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	stubDir := t.TempDir()
	stub := filepath.Join(stubDir, "lym")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nsleep \"$1\"\n"), 0o755); err != nil {
		t.Fatalf("write lym stub: %v", err)
	}

	e := newColdScratchEngine(t)
	shortenWaits(e)
	e.executablePath = func() (string, error) { return stub, nil }
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	// A booted session follows the run, which would move the viewer on every add,
	// so the steps keep it off unless a step names the follow state.
	setFollow := func(value string) {
		t.Helper()
		if err := e.tmux.run("set-option", "-t", exactSessionWindowTarget(e.SessionName()), followSessionOption, value); err != nil {
			t.Fatalf("set %s %s: %v", followSessionOption, value, err)
		}
	}
	readFollow := func() string {
		t.Helper()
		out, err := e.tmux.output("display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{"+followSessionOption+"}")
		if err != nil {
			t.Fatalf("read %s: %v", followSessionOption, err)
		}
		return strings.TrimSpace(out)
	}
	assertFollow := func(want string) {
		t.Helper()
		if got := readFollow(); got != want {
			t.Errorf("%s = %q, want %q", followSessionOption, got, want)
		}
	}
	setFollow("off")
	windows := func() []sessionWindow {
		t.Helper()
		listed, err := e.tmux.listSessionWindows(e.SessionName())
		if err != nil {
			t.Fatalf("list windows: %v", err)
		}
		return listed
	}
	names := func() []string {
		t.Helper()
		var out []string
		for _, w := range windows() {
			out = append(out, w.Name)
		}
		return out
	}
	wantNames := func(want ...string) {
		t.Helper()
		if got := names(); !slices.Equal(got, want) {
			t.Fatalf("window names in index order = %v, want %v", got, want)
		}
	}
	paneDead := func(pane string) bool {
		out, err := e.tmux.output("display-message", "-p", "-t", pane, "#{pane_dead}")
		return err == nil && out == "1\n"
	}
	ownDisplay := render.Display{Anchor: render.AnchorOwnWindow}
	add := func(name, cmd string) Strand {
		t.Helper()
		s, err := e.AddStrand(AddSpec{NameOverride: name, Cmd: cmd, Display: ownDisplay})
		if err != nil {
			t.Fatalf("AddStrand(%s): %v", name, err)
		}
		return s
	}

	var beta, gamma Strand
	t.Run("UpNamesItsOneWindowShell", func(t *testing.T) {
		wantNames("shell")
	})

	t.Run("OwnWindowsOpenInStartOrderBeforeTheShell", func(t *testing.T) {
		add("alpha", "sleep 300")
		beta = add("beta", "sleep 300")
		gamma = add("gamma", "exit")
		wantNames("alpha", "beta", "gamma", "shell")
		for i, w := range windows() {
			if w.Index != windows()[0].Index+i {
				t.Errorf("window %s has index %d, want ascending indexes with no gap", w.Name, w.Index)
			}
		}
	})

	t.Run("RemovingTheMiddleOneAndAddingAFourthKeepsStartOrder", func(t *testing.T) {
		if _, err := e.RemoveStrand(beta.GUID, false); err != nil {
			t.Fatalf("RemoveStrand(beta): %v", err)
		}
		add("delta", "sleep 300")
		wantNames("alpha", "gamma", "delta", "shell")
	})

	t.Run("RelaunchingADeadAgentKeepsItsPlaceBetweenItsNeighbours", func(t *testing.T) {
		waitUntil(t, 10*time.Second, "gamma's pane never died", func() bool { return paneDead(gamma.PaneID) })
		oldWindow := windowOfPane(t, e, gamma.PaneID)

		relaunched, err := e.AddStrand(AddSpec{NameOverride: "gamma", IfAbsent: true, Cmd: "sleep 300", Display: ownDisplay})
		if err != nil {
			t.Fatalf("AddStrand(gamma, IfAbsent): %v", err)
		}
		if got := windowOfPane(t, e, relaunched.PaneID); got == oldWindow {
			t.Errorf("relaunched pane is in the old window %s, want a new window", got)
		}
		wantNames("alpha", "gamma", "delta", "shell")
	})

	t.Run("OpenedWindowsSitAfterTheShell", func(t *testing.T) {
		for _, name := range []string{"batten:one", "batten:two"} {
			if _, err := e.OpenWindow(name, []string{"300"}); err != nil {
				t.Fatalf("OpenWindow(%s): %v", name, err)
			}
		}
		wantNames("alpha", "gamma", "delta", "shell", "batten:one", "batten:two")
	})

	t.Run("AnOldSessionIsRenamedAndMovedByTheNextOpenWindow", func(t *testing.T) {
		st, err := LoadState(e.stateDir())
		if err != nil || st == nil || st.SelvagePaneID == "" {
			t.Fatalf("LoadState = (%+v, %v), want a persisted SelvagePaneID", st, err)
		}
		shellWindow := windowOfPane(t, e, st.SelvagePaneID)
		if err := e.tmux.run("rename-window", "-t", shellWindow, "tmux"); err != nil {
			t.Fatalf("rename the shell window: %v", err)
		}
		if err := e.tmux.run("new-window", "-d", "-n", "plain", "-t", exactSessionWindowTarget(e.SessionName())); err != nil {
			t.Fatalf("open a plain window: %v", err)
		}

		if _, err := e.OpenWindow("batten:three", []string{"300"}); err != nil {
			t.Fatalf("OpenWindow(batten:three): %v", err)
		}

		listed := windows()
		var shell sessionWindow
		for _, w := range listed {
			if w.ID == shellWindow {
				shell = w
			}
		}
		if shell.Name != shellWindowName {
			t.Errorf("shell window is named %q, want %q", shell.Name, shellWindowName)
		}
		for _, w := range listed {
			if !w.Hidden && w.Index > shell.Index {
				t.Errorf("visible window %s has index %d behind the shell window at %d, want the shell last among visible windows", w.Name, w.Index, shell.Index)
			}
		}
		last, _ := highestWindow(listed, false)
		if last.Name != "batten:three" {
			t.Errorf("highest window is %q, want the newly opened batten:three", last.Name)
		}
	})

	overviewDisplay := render.Display{Anchor: render.AnchorOverview}
	currentWindow := func() string {
		t.Helper()
		out, err := e.tmux.output("display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{window_id}")
		if err != nil {
			t.Fatalf("read the current window: %v", err)
		}
		return strings.TrimSpace(out)
	}
	shellWindowID := func() string {
		t.Helper()
		st, err := LoadState(e.stateDir())
		if err != nil || st == nil || st.SelvagePaneID == "" {
			t.Fatalf("LoadState = (%+v, %v), want a persisted SelvagePaneID", st, err)
		}
		return windowOfPane(t, e, st.SelvagePaneID)
	}
	selectWindow := func(window string) {
		t.Helper()
		if err := e.tmux.run("select-window", "-t", window); err != nil {
			t.Fatalf("select-window %s: %v", window, err)
		}
	}
	agentNames := func() []string {
		t.Helper()
		var out []string
		for _, w := range windows() {
			if w.Name != overviewWindowName && w.Name != shellWindowName && !w.Hidden {
				out = append(out, w.Name)
			}
		}
		return out
	}

	var overview Strand
	t.Run("AnOverviewAddedAfterAgentWindowsHoldsTheLowestIndexAndCarriesNoMarks", func(t *testing.T) {
		agents := agentNames()
		viewed := currentWindow()
		var err error
		overview, err = e.AddStrand(AddSpec{NameOverride: "status", Cmd: "sleep 300", Display: overviewDisplay})
		if err != nil {
			t.Fatalf("AddStrand(overview): %v", err)
		}
		assertFollow("off")
		if got := currentWindow(); got != viewed {
			t.Errorf("current window = %s after the overview add, want the viewer left on %s", got, viewed)
		}
		listed := windows()
		if listed[0].Name != overviewWindowName {
			t.Fatalf("first window is %q, want %q", listed[0].Name, overviewWindowName)
		}
		if got := agentNames(); !slices.Equal(got, agents) {
			t.Errorf("agent windows = %v, want %v unchanged and in start order", got, agents)
		}
		marks, err := e.tmux.output("display-message", "-p", "-t", windowOfPane(t, e, overview.PaneID), "[#{@lym_own}][#{@lym_unseen}][#{@strand_color}][#{@lym_overview}]")
		if err != nil {
			t.Fatalf("read the overview window marks: %v", err)
		}
		if got := strings.TrimSpace(marks); got != "[1][][][1]" {
			t.Errorf("overview window marks = %q, want the own and overview markers alone", got)
		}
		for _, w := range listed {
			if w.Name == overviewWindowName || w.Name == shellWindowName || w.Hidden {
				continue
			}
			agentMark, err := e.tmux.output("display-message", "-p", "-t", w.ID, "#{@lym_overview}")
			if err != nil {
				t.Fatalf("read the overview marker of window %s: %v", w.Name, err)
			}
			if got := strings.TrimSpace(agentMark); got != "" {
				t.Errorf("agent window %s @lym_overview = %q, want it unset", w.Name, got)
			}
		}
	})

	t.Run("ReplacingAnUnviewedStrandWithAnOverviewOpensItFirstAndLeavesTheShellWindowSelected", func(t *testing.T) {
		if _, err := e.RemoveStrand(overview.GUID, false); err != nil {
			t.Fatalf("RemoveStrand(overview): %v", err)
		}
		top, err := e.AddStrand(AddSpec{NameOverride: "status", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
		if err != nil {
			t.Fatalf("AddStrand(status): %v", err)
		}
		shellWindow := shellWindowID()
		selectWindow(shellWindow)

		overview, err = e.ReplaceStrand(top.GUID, AddSpec{NameOverride: "status", Cmd: "sleep 300", Display: overviewDisplay})
		if err != nil {
			t.Fatalf("ReplaceStrand(strand -> overview): %v", err)
		}
		if first := windows()[0]; first.Name != overviewWindowName {
			t.Errorf("first window is %q, want %q", first.Name, overviewWindowName)
		}
		panes, err := e.tmux.listWindowPanes(e.SessionName())
		if err != nil {
			t.Fatalf("list panes: %v", err)
		}
		for _, p := range panes {
			if p.PaneID == top.PaneID {
				t.Errorf("the replaced strand's pane %s is still listed", top.PaneID)
			}
		}
		if got := currentWindow(); got != shellWindow {
			t.Errorf("current window = %s, want the shell window %s", got, shellWindow)
		}
	})

	t.Run("ReplacingTheViewedOverviewSelectsTheNewOverviewWindow", func(t *testing.T) {
		selectWindow(windowOfPane(t, e, overview.PaneID))
		var err error
		overview, err = e.ReplaceStrand(overview.GUID, AddSpec{NameOverride: "status", Cmd: "sleep 300", Display: overviewDisplay})
		if err != nil {
			t.Fatalf("ReplaceStrand(overview): %v", err)
		}
		if got, want := currentWindow(), windowOfPane(t, e, overview.PaneID); got != want {
			t.Errorf("current window = %s, want the new overview window %s", got, want)
		}
		assertFollow("off")
	})

	t.Run("ReplacingTheOverviewWithATitleKeepsItFirstUnderTheTitleThenAgentsInStartOrderThenShell", func(t *testing.T) {
		agents := agentNames()
		const title = "beam: prime"
		var err error
		overview, err = e.ReplaceStrand(overview.GUID, AddSpec{NameOverride: "status", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOverview, Title: title}})
		if err != nil {
			t.Fatalf("ReplaceStrand(overview): %v", err)
		}
		want := append(append([]string{title}, agents...), shellWindowName)
		for _, w := range windows() {
			if w.Hidden {
				want = append(want, w.Name)
			}
		}
		wantNames(want...)
	})

	unseen := func(window string) string {
		t.Helper()
		out, err := e.tmux.output("display-message", "-p", "-t", window, "#{@lym_unseen}")
		if err != nil {
			t.Fatalf("read @lym_unseen of %s: %v", window, err)
		}
		return strings.TrimSpace(out)
	}
	addFocused := func(name string, focus bool) Strand {
		t.Helper()
		s, err := e.AddStrand(AddSpec{NameOverride: name, Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow, Focus: focus}})
		if err != nil {
			t.Fatalf("AddStrand(%s): %v", name, err)
		}
		return s
	}

	t.Run("WithFollowOnANewAgentWindowIsSelectedFromTheShellAndFromAnOlderLiveAgentWindow", func(t *testing.T) {
		setFollow("on")
		t.Cleanup(func() { setFollow("off") })

		selectWindow(shellWindowID())
		fromShell := addFocused("on-from-shell", false)
		fromShellWindow := windowOfPane(t, e, fromShell.PaneID)
		if got := currentWindow(); got != fromShellWindow {
			t.Errorf("current window = %s, want the new agent window %s selected from the shell", got, fromShellWindow)
		}
		if got := unseen(fromShellWindow); got != "" {
			t.Errorf("selected agent window @lym_unseen = %q, want it unset", got)
		}

		addFocused("on-newer", false)
		selectWindow(fromShellWindow)
		fromOlder := addFocused("on-from-older", false)
		fromOlderWindow := windowOfPane(t, e, fromOlder.PaneID)
		if got := currentWindow(); got != fromOlderWindow {
			t.Errorf("current window = %s, want the new agent window %s selected from an older live agent window", got, fromOlderWindow)
		}
		if got := unseen(fromOlderWindow); got != "" {
			t.Errorf("selected agent window @lym_unseen = %q, want it unset", got)
		}
		assertFollow("on")
	})

	t.Run("WithFollowOffANewAgentWindowLeavesTheViewerOnTheShellAnOlderLiveAgentWindowAndTheOverviewAndCarriesUnseen", func(t *testing.T) {
		setFollow("off")
		older := addFocused("off-older", false)
		viewers := map[string]string{
			"the shell":                  shellWindowID(),
			"an older live agent window": windowOfPane(t, e, older.PaneID),
			"the overview":               windowOfPane(t, e, overview.PaneID),
		}
		for name, viewer := range viewers {
			selectWindow(viewer)
			added := addFocused("off-from-"+strings.ReplaceAll(name, " ", "-"), false)
			if got := currentWindow(); got != viewer {
				t.Errorf("current window = %s, want the viewer kept on %s (%s)", got, name, viewer)
			}
			if got := unseen(windowOfPane(t, e, added.PaneID)); got != "1" {
				t.Errorf("unselected agent window @lym_unseen = %q, want 1", got)
			}
			assertFollow("off")
		}
	})

	t.Run("AFocusStrandIsSelectedFromTheShellWithFollowOff", func(t *testing.T) {
		setFollow("off")
		selectWindow(shellWindowID())
		focused := addFocused("focused", true)
		if got, want := currentWindow(), windowOfPane(t, e, focused.PaneID); got != want {
			t.Errorf("current window = %s, want the focus strand's window %s", got, want)
		}
		assertFollow("off")
	})

	t.Run("AKeepViewerStrandLeavesAViewerOnTheShellWithFollowOn", func(t *testing.T) {
		setFollow("on")
		t.Cleanup(func() { setFollow("off") })

		shellWindow := shellWindowID()
		selectWindow(shellWindow)
		kept, err := e.AddStrand(AddSpec{NameOverride: "kept", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow, KeepViewer: true}})
		if err != nil {
			t.Fatalf("AddStrand(kept): %v", err)
		}
		if got := currentWindow(); got != shellWindow {
			t.Errorf("current window = %s, want the viewer kept on the shell window %s", got, shellWindow)
		}
		if got := unseen(windowOfPane(t, e, kept.PaneID)); got != "1" {
			t.Errorf("unselected agent window @lym_unseen = %q, want 1", got)
		}
		assertFollow("on")
	})

	t.Run("ReplacingTheViewedAgentLandsTheViewerOnTheReplacement", func(t *testing.T) {
		// With follow off the replacement's new window would not take the viewer from the older agent it fell back to.
		setFollow("on")
		t.Cleanup(func() { setFollow("off") })
		addFocused("replace-older", false)
		viewed := addFocused("replace-viewed", false)
		selectWindow(windowOfPane(t, e, viewed.PaneID))

		replacement, err := e.ReplaceStrand(viewed.GUID, AddSpec{NameOverride: "replace-viewed", Cmd: "sleep 300", Display: ownDisplay})
		if err != nil {
			t.Fatalf("ReplaceStrand: %v", err)
		}

		if got, want := currentWindow(), windowOfPane(t, e, replacement.PaneID); got != want {
			t.Errorf("current window = %s, want the replacement's window %s, reached through the older agent it fell back to", got, want)
		}
	})

	t.Run("ReconcileEndingAViewedOrphanOwnWindowSelectsTheNewestLiveAgent", func(t *testing.T) {
		st, err := LoadState(e.stateDir())
		if err != nil || st == nil {
			t.Fatalf("LoadState = (%+v, %v)", st, err)
		}
		var newest sessionWindow
		live := map[string]bool{}
		for _, s := range st.Strands {
			if s.Display.Anchor == render.AnchorOwnWindow && s.PaneID != "" && !paneDead(s.PaneID) {
				live[windowOfPane(t, e, s.PaneID)] = true
			}
		}
		for _, w := range windows() {
			if live[w.ID] && w.Index > newest.Index {
				newest = w
			}
		}
		orphan := strings.TrimSpace(mustTmuxOutput(t, e, "new-window", "-d", "-P", "-F", "#{window_id}", "-t", exactSessionWindowTarget(e.SessionName())))
		if err := e.tmux.run("set-option", "-w", "-t", orphan, ownWindowOption, "1"); err != nil {
			t.Fatalf("mark the orphan window: %v", err)
		}
		selectWindow(orphan)

		if _, err := e.AddStrand(AddSpec{NameOverride: "reconcile-trigger", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}}); err != nil {
			t.Fatalf("AddStrand(reconcile-trigger): %v", err)
		}

		if got := currentWindow(); got != newest.ID {
			t.Errorf("current window = %s after reconcile ended the viewed orphan, want the newest live agent window %s", got, newest.ID)
		}
	})

	t.Run("OneSeatLeavingAViewedSharedWindowOfTwoSwitchesNothing", func(t *testing.T) {
		group := render.Display{Anchor: render.AnchorOwnWindow, Window: "duo", WindowSize: 2}
		first, err := e.AddStrand(AddSpec{NameOverride: "duo-a", Cmd: "sleep 300", Display: group})
		if err != nil {
			t.Fatalf("AddStrand(duo-a): %v", err)
		}
		second, err := e.AddStrand(AddSpec{NameOverride: "duo-b", Cmd: "sleep 300", Display: group})
		if err != nil {
			t.Fatalf("AddStrand(duo-b): %v", err)
		}
		shared := windowOfPane(t, e, first.PaneID)
		selectWindow(shared)

		if _, err := e.RemoveStrand(second.GUID, false); err != nil {
			t.Fatalf("RemoveStrand(duo-b): %v", err)
		}

		if got := currentWindow(); got != shared {
			t.Errorf("current window = %s, want the viewer left on the shared window %s", got, shared)
		}
	})

	t.Run("RemovingTheViewedAgentWithNoLiveAgentLeftSelectsTheOverview", func(t *testing.T) {
		st, err := LoadState(e.stateDir())
		if err != nil || st == nil {
			t.Fatalf("LoadState = (%+v, %v)", st, err)
		}
		var agents []Strand
		for _, s := range st.Strands {
			if s.Display.Anchor == render.AnchorOwnWindow {
				agents = append(agents, s)
			}
		}
		last := agents[len(agents)-1]
		for _, s := range agents[:len(agents)-1] {
			if _, err := e.RemoveStrand(s.GUID, false); err != nil {
				t.Fatalf("RemoveStrand(%s): %v", s.Name, err)
			}
		}
		selectWindow(windowOfPane(t, e, last.PaneID))

		if _, err := e.RemoveStrand(last.GUID, false); err != nil {
			t.Fatalf("RemoveStrand(%s): %v", last.Name, err)
		}

		if got, want := currentWindow(), windowOfPane(t, e, overview.PaneID); got != want {
			t.Errorf("current window = %s, want the overview window %s", got, want)
		}
		assertFollow("off")
	})

	const primeTitle = "beam: prime"
	primeDisplay := render.Display{Anchor: render.AnchorOverview, Title: primeTitle}
	pawlDisplay := render.Display{Anchor: render.AnchorOverview, Title: "pawl", Order: 1}
	// wantOverviewTitlesFirst asserts the overview windows named by titles come first in that order.
	// Every other visible window but the shell follows in listing order, then the shell, then the hidden windows.
	wantOverviewTitlesFirst := func(titles ...string) {
		t.Helper()
		want := slices.Clone(titles)
		var hidden []string
		for _, w := range windows() {
			switch {
			case slices.Contains(titles, w.Name) || w.Name == shellWindowName:
			case w.Hidden:
				hidden = append(hidden, w.Name)
			default:
				want = append(want, w.Name)
			}
		}
		wantNames(append(append(want, shellWindowName), hidden...)...)
	}
	var pawl, afterBoth, third Strand

	t.Run("AnOverviewWithAHigherKeyOpensAfterTheFirstThenAnAgentAfterBoth", func(t *testing.T) {
		shellWindow := shellWindowID()
		selectWindow(shellWindow)
		var err error
		pawl, err = e.AddStrand(AddSpec{NameOverride: "pawl", Cmd: "exit", Display: pawlDisplay})
		if err != nil {
			t.Fatalf("AddStrand(pawl): %v", err)
		}
		wantOverviewTitlesFirst(primeTitle, "pawl")
		marks, err := e.tmux.output("display-message", "-p", "-t", windowOfPane(t, e, pawl.PaneID), "[#{@lym_own}][#{@lym_unseen}][#{@strand_color}][#{@lym_overview}]")
		if err != nil {
			t.Fatalf("read the pawl window marks: %v", err)
		}
		if got := strings.TrimSpace(marks); got != "[1][][][1]" {
			t.Errorf("pawl window marks = %q, want the own and overview markers alone", got)
		}
		if got := currentWindow(); got != shellWindow {
			t.Errorf("current window = %s, want the viewer left on the shell window %s", got, shellWindow)
		}

		afterBoth = add("after-both", "sleep 300")
		indexOf := func(window string) int {
			t.Helper()
			listed, ok := findSessionWindow(windows(), window)
			if !ok {
				t.Fatalf("window %s is not listed", window)
			}
			return listed.Index
		}
		agentIndex := indexOf(windowOfPane(t, e, afterBoth.PaneID))
		if pawlIndex := indexOf(windowOfPane(t, e, pawl.PaneID)); agentIndex <= pawlIndex {
			t.Errorf("agent window index = %d, want it after the pawl window at %d", agentIndex, pawlIndex)
		}
		if shellIndex := indexOf(shellWindow); agentIndex >= shellIndex {
			t.Errorf("agent window index = %d, want it before the shell window at %d", agentIndex, shellIndex)
		}
		wantOverviewTitlesFirst(primeTitle, "pawl")
	})

	t.Run("RelaunchingOrReplacingEitherOverviewKeepsTheOrder", func(t *testing.T) {
		waitUntil(t, 10*time.Second, "pawl's pane never died", func() bool { return paneDead(pawl.PaneID) })
		var err error
		pawl, err = e.AddStrand(AddSpec{NameOverride: "pawl", IfAbsent: true, Cmd: "exit", Display: pawlDisplay})
		if err != nil {
			t.Fatalf("AddStrand(pawl, IfAbsent): %v", err)
		}
		wantOverviewTitlesFirst(primeTitle, "pawl")

		pawl, err = e.ReplaceStrand(pawl.GUID, AddSpec{NameOverride: "pawl", Cmd: "exit", Display: pawlDisplay})
		if err != nil {
			t.Fatalf("ReplaceStrand(pawl): %v", err)
		}
		wantOverviewTitlesFirst(primeTitle, "pawl")

		selectWindow(windowOfPane(t, e, overview.PaneID))
		overview, err = e.ReplaceStrand(overview.GUID, AddSpec{NameOverride: "status", Cmd: "sleep 300", Display: primeDisplay})
		if err != nil {
			t.Fatalf("ReplaceStrand(overview): %v", err)
		}
		wantOverviewTitlesFirst(primeTitle, "pawl")
		if got, want := currentWindow(), windowOfPane(t, e, overview.PaneID); got != want {
			t.Errorf("current window = %s, want the new %s window %s", got, primeTitle, want)
		}
	})

	t.Run("AddedInTheOtherOrderTheOverviewsEndInTheSameOrder", func(t *testing.T) {
		if _, err := e.RemoveStrand(overview.GUID, false); err != nil {
			t.Fatalf("RemoveStrand(overview): %v", err)
		}
		var err error
		overview, err = e.AddStrand(AddSpec{NameOverride: "status", Cmd: "sleep 300", Display: primeDisplay})
		if err != nil {
			t.Fatalf("AddStrand(overview): %v", err)
		}
		wantOverviewTitlesFirst(primeTitle, "pawl")
	})

	t.Run("EqualKeysSitInTheOrderTheyLastOpened", func(t *testing.T) {
		thirdDisplay := render.Display{Anchor: render.AnchorOverview, Title: "third", Order: 1}
		var err error
		third, err = e.AddStrand(AddSpec{NameOverride: "third", Cmd: "sleep 300", Display: thirdDisplay})
		if err != nil {
			t.Fatalf("AddStrand(third): %v", err)
		}
		wantOverviewTitlesFirst(primeTitle, "pawl", "third")

		if pawl, err = e.ReplaceStrand(pawl.GUID, AddSpec{NameOverride: "pawl", Cmd: "exit", Display: pawlDisplay}); err != nil {
			t.Fatalf("ReplaceStrand(pawl): %v", err)
		}
		wantOverviewTitlesFirst(primeTitle, "third", "pawl")
	})

	t.Run("WithNoLiveAgentEndingTheViewedLowestOverviewSelectsTheNextLowest", func(t *testing.T) {
		if _, err := e.RemoveStrand(afterBoth.GUID, false); err != nil {
			t.Fatalf("RemoveStrand(after-both): %v", err)
		}
		thirdWindow := windowOfPane(t, e, third.PaneID)
		selectWindow(windowOfPane(t, e, overview.PaneID))

		if _, err := e.RemoveStrand(overview.GUID, false); err != nil {
			t.Fatalf("RemoveStrand(overview): %v", err)
		}

		if got := currentWindow(); got != thirdWindow {
			t.Errorf("current window = %s, want the lowest remaining overview window %s, never pawl's or the shell's", got, thirdWindow)
		}
	})
}

// shellCheckVias are the callers of the shell window check.
var shellCheckVias = []string{"OpenWindow", "AttachArgv"}

// shellLayout describes the windows a session holds when the shell window check runs.
type shellLayout struct {
	// consoleName is the name the console window carries.
	consoleName string
	// exploreAt places a visible window named explore "before" or "after" the console window; empty places none.
	exploreAt string
	// hidden adds a hidden window right behind the console window.
	hidden bool
	// extraPane adds a second pane to the console window.
	extraPane bool
}

// consoleRecord says which console pane the state records.
type consoleRecord int

const (
	recordsConsole consoleRecord = iota
	recordsNothing
	recordsAnotherSessionsPane
)

// newShellCheckEngine builds the engine a caller of the shell window check runs on, and returns its console pane.
// AttachArgv pins server-global options, so it gets a reed-booted session on a server of its own;
// OpenWindow runs on the shared server.
func newShellCheckEngine(t *testing.T, via string) (e *Engine, consolePane string) {
	t.Helper()
	if via == "AttachArgv" {
		e = newIntegrationEngine(t, "off")
		if _, err := e.Up(); err != nil {
			t.Fatalf("Up: %v", err)
		}
		st, err := LoadState(e.stateDir())
		if err != nil || st == nil || st.SelvagePaneID == "" {
			t.Fatalf("LoadState after Up = (%+v, %v), want a persisted SelvagePaneID", st, err)
		}
		return e, st.SelvagePaneID
	}
	e = newSharedServerEngine(t)
	stub := lymSleepStub(t)
	e.executablePath = func() (string, error) { return stub, nil }
	return e, firstPaneOf(t, e)
}

// arrangeShellSession builds layout around consolePane's window and records the console as record says.
// It returns the console window's id and the explore window's id, empty when there is none.
func arrangeShellSession(t *testing.T, e *Engine, consolePane string, layout shellLayout, record consoleRecord) (consoleWindow, exploreWindow string) {
	t.Helper()
	consoleWindow = windowOfPane(t, e, consolePane)
	mustTmuxOutput(t, e, "rename-window", "-t", consoleWindow, layout.consoleName)
	if layout.extraPane {
		mustTmuxOutput(t, e, "split-window", "-d", "-t", consolePane)
	}
	if layout.exploreAt != "" {
		side := map[string]string{"before": "-b", "after": "-a"}[layout.exploreAt]
		exploreWindow = strings.TrimSpace(mustTmuxOutput(t, e, "new-window", "-d", side, "-t", consoleWindow, "-n", "explore", "-P", "-F", "#{window_id}", "sleep 300"))
	}
	if layout.hidden {
		hiddenWindow := strings.TrimSpace(mustTmuxOutput(t, e, "new-window", "-d", "-a", "-t", consoleWindow, "-n", "batten:other", "-P", "-F", "#{window_id}", "sleep 300"))
		mustTmuxOutput(t, e, "set-option", "-w", "-t", hiddenWindow, "@lym_hidden", "1")
	}
	recorded := &ReedState{}
	switch record {
	case recordsConsole:
		recorded.SelvagePaneID = consolePane
	case recordsAnotherSessionsPane:
		recorded.SelvagePaneID = otherSessionPane(t, e)
	}
	if err := SaveState(e.stateDir(), recorded); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	return consoleWindow, exploreWindow
}

// runShellCheck runs the caller via of the shell window check once.
func runShellCheck(t *testing.T, e *Engine, via string, cols, rows int) {
	t.Helper()
	if via == "OpenWindow" {
		if _, err := e.OpenWindow("batten:one", []string{"300"}); err != nil {
			t.Fatalf("OpenWindow: %v", err)
		}
		return
	}
	e.AttachArgv(cols, rows)
}

// TestEnsureShellWindow_RealTmux pins when the shell window check renames and moves the console window.
// Only the window of the recorded console pane is touched, and only when it is misnamed or sits before a visible window.
func TestEnsureShellWindow_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	misplaced := shellLayout{consoleName: "tmux", exploreAt: "after"}
	tests := []struct {
		name       string
		record     consoleRecord
		layout     shellLayout
		attachOnly bool
		// cols and rows are the attaching client's size; zero means unknown.
		cols, rows int
		wantRename bool
		wantMove   bool
	}{
		{name: "no recorded console pane issues neither", record: recordsNothing, layout: misplaced},
		{name: "a recorded console pane the session does not carry issues neither", record: recordsAnotherSessionsPane, layout: misplaced},
		{name: "a correct shell after every visible window and before hidden ones issues neither", record: recordsConsole,
			layout: shellLayout{consoleName: "shell", exploreAt: "before", hidden: true}},
		{name: "an attach of unknown size still renames and moves", record: recordsConsole, layout: shellLayout{consoleName: "tmux", exploreAt: "after", extraPane: true},
			attachOnly: true, wantRename: true, wantMove: true},
		{name: "an attach over a session whose only pane is the console still renames and moves", record: recordsConsole, layout: misplaced,
			attachOnly: true, cols: 80, rows: 24, wantRename: true, wantMove: true},
	}
	for _, tt := range tests {
		vias := shellCheckVias
		if tt.attachOnly {
			vias = shellCheckVias[1:]
		}
		for _, via := range vias {
			t.Run(tt.name+"/"+via, func(t *testing.T) {
				t.Parallel()
				e, consolePane := newShellCheckEngine(t, via)
				consoleWindow, exploreWindow := arrangeShellSession(t, e, consolePane, tt.layout, tt.record)
				calls := recordTmuxCalls(t, e)

				runShellCheck(t, e, via, tt.cols, tt.rows)

				if got := calls.Count("rename-window") > 0; got != tt.wantRename {
					t.Errorf("rename-window issued = %v, want %v: %v", got, tt.wantRename, calls.Sequence())
				}
				wantName := tt.layout.consoleName
				if tt.wantRename {
					wantName = shellWindowName
				}
				if got := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", consoleWindow, "#{window_name}")); got != wantName {
					t.Errorf("console window name = %q, want %q", got, wantName)
				}
				pins := 0
				for _, argv := range calls.ArgvFor("set-option") {
					if slices.Contains(argv, "automatic-rename") && slices.Contains(argv, "off") {
						pins++
					}
				}
				if (pins > 0) != tt.wantRename {
					t.Errorf("automatic-rename pins = %d, want one exactly when the console window is renamed", pins)
				}
				moves := calls.ArgvFor("move-window")
				if !tt.wantMove && len(moves) != 0 {
					t.Errorf("move-window calls = %v, want none", moves)
				}
				if tt.wantMove {
					if len(moves) != 1 || moves[0][len(moves[0])-1] != exploreWindow || !slices.Contains(moves[0], "-a") {
						t.Errorf("move-window calls = %v, want one -a move behind %s", moves, exploreWindow)
					}
					order := sessionWindowIDs(t, e)
					if slices.Index(order, consoleWindow) < slices.Index(order, exploreWindow) {
						t.Errorf("window order = %v, want the console window %s behind %s", order, consoleWindow, exploreWindow)
					}
				}
			})
		}
	}
}

// TestEnsureShellWindow_ASucceedingCheckClosesAnOpenFailureEpisode pins that a repairing check closes an open episode.
// A check that repairs the console window while the session's failure-episode option is set logs the recovery at Info.
// It also unsets the option.
// It captures the process-global logger, so it does not run in parallel.
func TestEnsureShellWindow_ASucceedingCheckClosesAnOpenFailureEpisode(t *testing.T) {
	tiergate.Require(t, 2)
	for _, via := range shellCheckVias {
		t.Run(via, func(t *testing.T) {
			buf := logcapture.CaptureVerbose(t)
			e, consolePane := newShellCheckEngine(t, via)
			arrangeShellSession(t, e, consolePane, shellLayout{consoleName: "tmux"}, recordsConsole)
			mustTmuxOutput(t, e, "set-option", "-t", exactSessionWindowTarget(e.SessionName()), shellCheckFailedOption, "1")
			calls := recordTmuxCalls(t, e)

			runShellCheck(t, e, via, 80, 24)

			if got := countLogLines(buf.String(), "INFO", "the shell window is in place again"); got != 1 {
				t.Errorf("recovery Info lines = %d, want 1; log:\n%s", got, buf.String())
			}
			unsets := 0
			for _, argv := range calls.ArgvFor("set-option") {
				if slices.Contains(argv, "-u") && slices.Contains(argv, shellCheckFailedOption) {
					unsets++
				}
			}
			if unsets != 1 {
				t.Errorf("episode option unsets = %d, want 1", unsets)
			}
			if got := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{"+shellCheckFailedOption+"}")); got != "" {
				t.Errorf("episode option reads %q after the check, want it unset", got)
			}
		})
	}
}
