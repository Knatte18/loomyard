// listreconcile_integration_test.go proves the reconcile listing against a real tmux session.
// A strand pane left in the shell window is broken out into a window of its own,
// and the tests read what tmux lists for the session after the move.

package reedengine

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestListReconcilePanesLocked_BreaksAStrandOutOfTheShellWindowOnRealTmux drives the shared reconcile listing.
// It runs against a real session: with no shell pane recorded and no window marked nothing moves.
// With the shell pane recorded, the strand pane left in the shell window moves out into a window of its own,
// and the listings returned are the ones tmux gives after the move.
// A listing that fails because the session ended is returned as an error, and nothing further is asked of tmux.
func TestListReconcilePanesLocked_BreaksAStrandOutOfTheShellWindowOnRealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	first := strings.Fields(mustTmuxOutput(t, e, "display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{pane_id} #{window_id}"))
	selvage, shellWindow := first[0], first[1]
	strandPane := strings.TrimSpace(mustTmuxOutput(t, e, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", shellWindow))
	// The anchor and group an older binary left; a moved strand reads own-window with no group afterwards.
	st := &ReedState{
		SelvagePaneID: selvage,
		Strands:       []Strand{{GUID: "s1", Name: "s1", PaneID: strandPane, Display: render.Display{Anchor: render.Anchor("legacy"), Window: "g"}}},
	}
	real := e.tmux
	calls := recordTmuxCalls(t, e)

	// A viewer's window that nothing names as the shell window never has its panes broken out.
	unnamed := &ReedState{Strands: []Strand{{GUID: "s0", PaneID: selvage}, {GUID: "s1", PaneID: strandPane}}}
	if _, _, err := e.listReconcilePanesLocked(unnamed); err != nil {
		t.Fatalf("listReconcilePanesLocked(no shell window) error = %v", err)
	}
	if breaks := calls.ArgvFor("break-pane"); len(breaks) != 0 {
		t.Fatalf("break-pane calls with no shell window = %v, want none", breaks)
	}

	live, windows, err := e.listReconcilePanesLocked(st)
	if err != nil {
		t.Fatalf("listReconcilePanesLocked() error = %v", err)
	}

	breaks := calls.ArgvFor("break-pane")
	if len(breaks) != 1 {
		t.Fatalf("break-pane calls = %v, want one", breaks)
	}
	if source := breaks[0][slices.Index(breaks[0], "-s")+1]; source != strandPane {
		t.Errorf("break-pane source = %q, want the strand pane %q", source, strandPane)
	}
	if target := breaks[0][slices.Index(breaks[0], "-t")+1]; target != shellWindow {
		t.Errorf("break-pane target = %q, want the shell window %q", target, shellWindow)
	}
	if display := st.Strands[0].Display; display.Anchor != render.AnchorOwnWindow || display.Window != "" {
		t.Errorf("strand display = %+v, want own-window with no group", display)
	}
	window := windowOfPane(t, e, strandPane)
	if window == shellWindow {
		t.Errorf("moved pane %s is still in the shell window %s", strandPane, shellWindow)
	}
	if own := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", window, "#{@lym_own}")); own != "1" {
		t.Errorf("moved pane %s window %s @lym_own = %q, want 1", strandPane, window, own)
	}

	var gotLive []string
	for _, p := range live {
		gotLive = append(gotLive, p.ID)
	}
	if want := []string{selvage}; !slices.Equal(gotLive, want) {
		t.Errorf("returned panes = %v, want %v", gotLive, want)
	}
	var gotWindowPanes []string
	for _, w := range windows {
		gotWindowPanes = append(gotWindowPanes, w.PaneID)
	}
	sessionPanes := sessionPaneIDs(t, e)
	slices.Sort(gotWindowPanes)
	slices.Sort(sessionPanes)
	if !slices.Equal(gotWindowPanes, sessionPanes) {
		t.Errorf("returned window panes = %v, want every pane tmux lists for the session %v", gotWindowPanes, sessionPanes)
	}

	// The session ends right after tmux answers the first session-wide listing, which the recorded shell pane asks for.
	// The first call below therefore fails at the shell window's pane listing, and the second at the session-wide one.
	var endSession sync.Once
	calls.answerFunc(sessionListVerb, func(args []string) (string, error) {
		out, err := real.output(args...)
		endSession.Do(func() {
			if killErr := real.run("kill-session", "-t", exactSessionTarget(e.SessionName())); killErr != nil {
				t.Errorf("kill-session error = %v", killErr)
			}
		})
		return out, err
	})
	for _, want := range [][]string{{sessionListVerb, "list-panes"}, {sessionListVerb}} {
		callsBefore := len(calls.Sequence())
		if _, _, err := e.listReconcilePanesLocked(st); err == nil {
			t.Errorf("listReconcilePanesLocked(session ending) = nil error, want the failed listing returned after %v", want)
		}
		if got := calls.Sequence()[callsBefore:]; !slices.Equal(got, want) {
			t.Errorf("tmux calls with the session ending = %v, want %v", got, want)
		}
	}
}
