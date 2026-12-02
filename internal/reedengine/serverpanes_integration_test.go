// serverpanes_integration_test.go proves the server-wide pane listing against a real tmux server:
// each strand's liveness, the window that holds the strands, the bindings a session incarnation keeps,
// and a server that is not running.
// It also holds the helpers that the other tier2 files of the pane listing share.
// They build windows, panes and sessions with raw tmux.

package reedengine

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// ownWindow places a strand in a window of its own.
var ownWindow = render.Display{Anchor: render.AnchorOwnWindow}

const (
	// foregroundPaneCommand keeps a pane running a process that is not its shell.
	foregroundPaneCommand = "exec sleep 300"
	// strandsWindowMarkerOption is the window option that marks the window holding the strands.
	strandsWindowMarkerOption = "@lym_strands"
)

// paneField reads one tmux format from target on e's server.
func paneField(t *testing.T, e *Engine, target, format string) string {
	t.Helper()
	return strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", target, format))
}

// panePID reads the process id tmux reports for paneID.
func panePID(t *testing.T, e *Engine, paneID string) int {
	t.Helper()
	pid, err := strconv.Atoi(paneField(t, e, paneID, "#{pane_pid}"))
	if err != nil {
		t.Fatalf("pane_pid of %s: %v", paneID, err)
	}
	return pid
}

// firstPaneOf returns the id of the pane the session's current window shows.
func firstPaneOf(t *testing.T, e *Engine) string {
	t.Helper()
	return paneField(t, e, exactSessionWindowTarget(e.SessionName()), "#{pane_id}")
}

// openPaneWindow opens a detached window in e's session and returns its window id and pane id.
// An empty command runs the configured shell.
func openPaneWindow(t *testing.T, e *Engine, command string) (windowID, paneID string) {
	t.Helper()
	args := []string{"new-window", "-d", "-P", "-F", "#{window_id} #{pane_id}", "-t", exactSessionWindowTarget(e.SessionName())}
	if command == "" {
		args = append(args, e.cfg.Shell)
	} else {
		args = append(args, command)
	}
	fields := strings.Fields(mustTmuxOutput(t, e, args...))
	if len(fields) != 2 {
		t.Fatalf("new-window answered %v; want a window id and a pane id", fields)
	}
	return fields[0], fields[1]
}

// splitPane splits targetPane without moving focus and returns the new pane's id.
func splitPane(t *testing.T, e *Engine, targetPane, command string) string {
	t.Helper()
	return strings.TrimSpace(mustTmuxOutput(t, e, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", targetPane, command))
}

// setWindowOption sets a window option on window.
func setWindowOption(t *testing.T, e *Engine, window, option, value string) {
	t.Helper()
	if err := e.tmux.run("set-option", "-w", "-t", window, option, value); err != nil {
		t.Fatalf("set-option %s %s: %v", window, option, err)
	}
}

// openDeadPaneWindow opens a window whose only pane has exited and stays listed as dead.
func openDeadPaneWindow(t *testing.T, e *Engine) (windowID, paneID string) {
	t.Helper()
	windowID, paneID = openPaneWindow(t, e, foregroundPaneCommand)
	setWindowOption(t, e, windowID, "remain-on-exit", "on")
	process, err := os.FindProcess(panePID(t, e, paneID))
	if err != nil {
		t.Fatalf("find the pane process: %v", err)
	}
	if err := process.Kill(); err != nil {
		t.Fatalf("kill the pane process: %v", err)
	}
	waitUntil(t, 10*time.Second, "pane "+paneID+" never read dead", func() bool {
		return paneField(t, e, paneID, "#{pane_dead}") == "1"
	})
	return windowID, paneID
}

// openSecondSession opens a detached session beside e's, named after it, and returns its name and pane id.
func openSecondSession(t *testing.T, e *Engine) (name, paneID string) {
	t.Helper()
	name = e.SessionName() + "-other"
	paneID = strings.TrimSpace(mustTmuxOutput(t, e, "new-session", "-d", "-P", "-F", "#{pane_id}", "-s", name, foregroundPaneCommand))
	t.Cleanup(func() {
		// Best-effort: a test may have ended the session itself.
		_ = e.tmux.run("kill-session", "-t", exactSessionTarget(name))
	})
	return name, paneID
}

// engineOnSocket builds an Engine like base that addresses the -L socket key instead.
func engineOnSocket(base *Engine, key string) *Engine {
	geom := base.geom
	geom.SocketKey = key
	return New(base.cfg, geom, testScrub)
}

func TestListServerPanes_ReadsEachStrandsLivenessFromOneListing(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	fake := recordTmuxCalls(t, e)
	// tmux reports a pane's age in real time; the stub puts every pane past the launch grace.
	e.paneAge = func(int) (time.Duration, bool) { return 31 * time.Second, true }

	selvage := firstPaneOf(t, e)
	shellWindowPane := splitPane(t, e, selvage, foregroundPaneCommand)
	_, otherWindowPane := openPaneWindow(t, e, foregroundPaneCommand)
	ownWindowID, ownPane := openPaneWindow(t, e, foregroundPaneCommand)
	deadWindowID, deadPane := openDeadPaneWindow(t, e)
	shellOnlyWindowID, shellOnlyPane := openPaneWindow(t, e, "")
	titleWindowID, titledPane := openPaneWindow(t, e, "")
	emptyTitleWindowID, untitledPane := openPaneWindow(t, e, "")
	for _, window := range []string{ownWindowID, deadWindowID, shellOnlyWindowID, titleWindowID, emptyTitleWindowID} {
		setWindowOption(t, e, window, ownWindowOption, "1")
	}
	mustTmuxOutput(t, e, "select-pane", "-t", titledPane, "-T", "ly pair impl")
	mustTmuxOutput(t, e, "select-pane", "-t", untitledPane, "-T", "")
	for _, pane := range []string{shellOnlyPane, titledPane, untitledPane} {
		waitForPaneCommand(t, e, pane, filepath.Base(e.cfg.Shell))
	}
	_, otherSessionPane := openSecondSession(t, e)
	st := &ReedState{
		SelvagePaneID: selvage,
		Strands: []Strand{
			{GUID: "shell-window", PaneID: shellWindowPane},
			{GUID: "other-window", PaneID: otherWindowPane},
			{GUID: "own", PaneID: ownPane, Display: ownWindow},
			{GUID: "dead", PaneID: deadPane, Display: ownWindow},
			{GUID: "shell-only", PaneID: shellOnlyPane, Display: ownWindow},
			{GUID: "other-session", PaneID: otherSessionPane, Display: ownWindow},
			{GUID: "unbound", Display: ownWindow},
			{GUID: "title-with-spaces", PaneID: titledPane, Display: ownWindow},
			{GUID: "empty-title", PaneID: untitledPane, Display: ownWindow},
		},
	}

	listing, err := e.ListServerPanes()
	if err != nil {
		t.Fatalf("ListServerPanes() = %v", err)
	}

	want := []StrandLiveness{
		{GUID: "shell-window", Live: true, PanePID: panePID(t, e, shellWindowPane)},
		{GUID: "other-window"},
		{GUID: "own", Live: true, PanePID: panePID(t, e, ownPane)},
		{GUID: "dead"},
		{GUID: "shell-only", PanePID: panePID(t, e, shellOnlyPane)},
		{GUID: "other-session"},
		{GUID: "unbound"},
		{GUID: "title-with-spaces", PanePID: panePID(t, e, titledPane)},
		{GUID: "empty-title", PanePID: panePID(t, e, untitledPane)},
	}
	if diff := cmp.Diff(want, listing.SessionStrands(e.SessionName(), st)); diff != "" {
		t.Errorf("SessionStrands(%s) mismatch (-want +got):\n%s", e.SessionName(), diff)
	}
	wantAbsent := []StrandLiveness{{GUID: "shell-window"}, {GUID: "own"}}
	absentState := &ReedState{Strands: []Strand{{GUID: "shell-window", PaneID: shellWindowPane}, {GUID: "own", PaneID: ownPane, Display: ownWindow}}}
	if diff := cmp.Diff(wantAbsent, listing.SessionStrands(e.SessionName()+"-absent", absentState)); diff != "" {
		t.Errorf("SessionStrands(absent) mismatch (-want +got):\n%s", diff)
	}
	if got := listing.SessionStrands(e.SessionName(), nil); got != nil {
		t.Errorf("SessionStrands(nil state) = %+v; want nil", got)
	}
	if got := fake.Count(serverListVerb); got != 1 {
		t.Errorf("server-wide pane listings = %d; want 1", got)
	}
}

func TestListServerPanes_FindsTheStrandsWindow(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tests := []struct {
		name string
		// arrange builds the session's panes and returns the pane the strand binds and the recorded shell pane.
		arrange  func(t *testing.T, e *Engine, firstPane string) (strandPane, selvage string)
		wantLive bool
	}{
		{
			name: "TheRecordedShellPanesWindow",
			arrange: func(t *testing.T, e *Engine, firstPane string) (string, string) {
				// The current window carries the marker, so only the shell pane's window can win.
				setWindowOption(t, e, windowOfPane(t, e, firstPane), strandsWindowMarkerOption, "1")
				_, shell := openPaneWindow(t, e, "")
				return splitPane(t, e, shell, foregroundPaneCommand), shell
			},
			wantLive: true,
		},
		{
			name: "TheMarkedWindowWhenTheShellPaneIsNotListed",
			arrange: func(t *testing.T, e *Engine, firstPane string) (string, string) {
				window, strand := openPaneWindow(t, e, foregroundPaneCommand)
				setWindowOption(t, e, window, strandsWindowMarkerOption, "1")
				_, goneShell := openPaneWindow(t, e, foregroundPaneCommand)
				mustTmuxOutput(t, e, "kill-pane", "-t", goneShell)
				return strand, goneShell
			},
			wantLive: true,
		},
		{
			name: "TheCurrentWindowWithNoShellPaneOrMarker",
			arrange: func(t *testing.T, e *Engine, firstPane string) (string, string) {
				return splitPane(t, e, firstPane, foregroundPaneCommand), ""
			},
			wantLive: true,
		},
		{
			name: "NotAnUnmarkedWindowThatIsNotCurrent",
			arrange: func(t *testing.T, e *Engine, firstPane string) (string, string) {
				_, strand := openPaneWindow(t, e, foregroundPaneCommand)
				return strand, ""
			},
			wantLive: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			strandPane, selvage := tt.arrange(t, e, firstPaneOf(t, e))
			listing, err := e.ListServerPanes()
			if err != nil {
				t.Fatalf("ListServerPanes() = %v", err)
			}
			st := &ReedState{SelvagePaneID: selvage, Strands: []Strand{{GUID: "g", PaneID: strandPane}}}

			got := listing.SessionStrands(e.SessionName(), st)

			if len(got) != 1 || got[0].Live != tt.wantLive {
				t.Errorf("SessionStrands() = %+v; want the strand live = %v", got, tt.wantLive)
			}
		})
	}
}

func TestListServerPanes_HoldsOnlyTheBindingsTheStatusReadKeeps(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	strandPane := splitPane(t, e, firstPaneOf(t, e), foregroundPaneCommand)
	listing, err := e.ListServerPanes()
	if err != nil {
		t.Fatalf("ListServerPanes() = %v", err)
	}
	recorded := readSessionGeneration(t, e, e.SessionName())
	otherSession, otherServer, otherCreated := recorded, recorded, recorded
	otherSession.TmuxSessionID += "9"
	otherServer.ServerPID += "9"
	otherCreated.Created += "9"
	bound := []Strand{{GUID: "g", PaneID: strandPane}}
	live := StrandLiveness{GUID: "g", Live: true, PanePID: panePID(t, e, strandPane)}
	tests := []struct {
		name       string
		generation PaneGeneration
		selvage    string
		strands    []Strand
		want       []StrandLiveness
	}{
		{"TheListedIncarnation", recorded, "", bound, []StrandLiveness{live}},
		{"AnotherSessionID", otherSession, "", bound, []StrandLiveness{{GUID: "g"}}},
		{"AnotherServer", otherServer, "", bound, []StrandLiveness{{GUID: "g"}}},
		{"AnotherCreationTime", otherCreated, "", bound, []StrandLiveness{{GUID: "g"}}},
		{"TheShellPanesID", recorded, strandPane, bound, []StrandLiveness{{GUID: "g"}}},
		{
			"AnIDAnEarlierStrandClaims", recorded, "",
			[]Strand{{GUID: "g", PaneID: strandPane}, {GUID: "second", PaneID: strandPane}},
			[]StrandLiveness{live, {GUID: "second"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st := &ReedState{PaneGeneration: tt.generation, SelvagePaneID: tt.selvage, Strands: slices.Clone(tt.strands)}

			got := listing.SessionStrands(e.SessionName(), st)

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("SessionStrands() mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.strands, st.Strands); diff != "" || st.SelvagePaneID != tt.selvage {
				t.Errorf("SessionStrands() changed the caller's state (-before +after):\n%s", diff)
			}
		})
	}
}

func TestListServerPanes_ReadsAServerThatIsNotRunningAsNoPane(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	base := newSharedServerEngine(t)
	tests := []struct {
		name string
		// socketKey returns the -L key of a server that is not running.
		socketKey func(t *testing.T) string
	}{
		{"AServerKilledAfterItStarted", func(t *testing.T) string {
			key := tmuxkit.Socket(t, base.cfg.Tmux)
			if err := engineOnSocket(base, key).tmux.run("kill-server"); err != nil {
				t.Fatalf("kill-server: %v", err)
			}
			// kill-server returns before the server exits, and a listing that reaches the dying server fails otherwise.
			waitUntil(t, 10*time.Second, "the killed server never read as no server", func() bool {
				_, err := ListSessions(base.cfg.Tmux, key)
				return err != nil && IsNoServer(err)
			})
			return key
		}},
		{"ASocketNothingEverStarted", func(t *testing.T) string {
			return base.geom.SocketKey + "-absent"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := engineOnSocket(base, tt.socketKey(t))

			listing, err := e.ListServerPanes()

			if err != nil {
				t.Fatalf("ListServerPanes() = %v; want nil", err)
			}
			st := &ReedState{Strands: []Strand{{GUID: "g", PaneID: "%2"}}}
			if diff := cmp.Diff([]StrandLiveness{{GUID: "g"}}, listing.SessionStrands("worktree", st)); diff != "" {
				t.Errorf("SessionStrands() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
