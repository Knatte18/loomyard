// serverpanes_integration_test.go proves the server-wide pane listing against a real tmux server:
// each strand's liveness, the incarnation stamp the listing carries, and a server that is not running.
// It also holds the helpers that the other tier2 files of the pane listing share.
// They build windows, panes and sessions with raw tmux.

package reedengine

import (
	"os"
	"path/filepath"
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

// foregroundPaneCommand keeps a pane running a process that is not its shell.
const foregroundPaneCommand = "exec sleep 300"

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
	// The stamp a probe reads from the session names the listing's incarnation, and any other stamp clears every binding.
	st.PaneGeneration = readSessionGeneration(t, e, e.SessionName())
	if diff := cmp.Diff(want, listing.SessionStrands(e.SessionName(), st)); diff != "" {
		t.Errorf("SessionStrands(stamped state) mismatch (-want +got):\n%s", diff)
	}
	st.PaneGeneration.Created += "9"
	cleared := make([]StrandLiveness, len(st.Strands))
	for i, s := range st.Strands {
		cleared[i] = StrandLiveness{GUID: s.GUID}
	}
	if diff := cmp.Diff(cleared, listing.SessionStrands(e.SessionName(), st)); diff != "" {
		t.Errorf("SessionStrands(state of another incarnation) mismatch (-want +got):\n%s", diff)
	}
	if got := fake.Count(serverListVerb); got != 1 {
		t.Errorf("server-wide pane listings = %d; want 1", got)
	}

	// With no shell pane recorded the listing's own flags name the strands' window:
	// the current window first, then the window carrying the strands marker.
	unrecorded := &ReedState{Strands: []Strand{{GUID: "shell-window", PaneID: shellWindowPane}, {GUID: "other-window", PaneID: otherWindowPane}}}
	assertJudged := func(what string, want []StrandLiveness) {
		t.Helper()
		listing, err := e.ListServerPanes()
		if err != nil {
			t.Fatalf("ListServerPanes() = %v", err)
		}
		if diff := cmp.Diff(want, listing.SessionStrands(e.SessionName(), unrecorded)); diff != "" {
			t.Errorf("SessionStrands(%s) mismatch (-want +got):\n%s", what, diff)
		}
	}
	assertJudged("current window", []StrandLiveness{
		{GUID: "shell-window", Live: true, PanePID: panePID(t, e, shellWindowPane)},
		{GUID: "other-window"},
	})
	setWindowOption(t, e, windowOfPane(t, e, otherWindowPane), "@lym_strands", "1")
	assertJudged("marked window", []StrandLiveness{
		{GUID: "shell-window"},
		{GUID: "other-window", Live: true, PanePID: panePID(t, e, otherWindowPane)},
	})
}

// TestListServerPanes_ReadsAServerThatIsNotRunningAsNoPane pins that a server that is not running lists no pane.
// The cases are a server killed after it started and a socket nothing ever started on.
func TestListServerPanes_ReadsAServerThatIsNotRunningAsNoPane(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	base := newSharedServerEngine(t)
	killedKey := tmuxkit.Socket(t, base.cfg.Tmux)
	if err := engineOnSocket(base, killedKey).tmux.run("kill-server"); err != nil {
		t.Fatalf("kill-server: %v", err)
	}
	// kill-server returns before the server exits, and a listing that reaches the dying server fails otherwise.
	waitUntil(t, 10*time.Second, "the killed server never read as no server", func() bool {
		_, err := ListSessions(base.cfg.Tmux, killedKey)
		return err != nil && IsNoServer(err)
	})

	for _, key := range []string{killedKey, base.geom.SocketKey + "-absent"} {
		listing, err := engineOnSocket(base, key).ListServerPanes()
		if err != nil {
			t.Fatalf("ListServerPanes() on socket %s = %v; want nil", key, err)
		}
		st := &ReedState{Strands: []Strand{{GUID: "g", PaneID: "%2"}}}
		if diff := cmp.Diff([]StrandLiveness{{GUID: "g"}}, listing.SessionStrands("worktree", st)); diff != "" {
			t.Errorf("SessionStrands() on socket %s mismatch (-want +got):\n%s", key, diff)
		}
	}
}
