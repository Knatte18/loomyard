// spawn_integration_test.go proves against a real tmux what launchStrandLocked reaps before it opens a window;
// how loadOrInitStateLocked logs a clear it does not save;
// and that Status never reports a strand live on a pane another owner claims.

package reedengine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// panesOfSession returns the id of every pane in e's session, in any window, as tmux lists them.
func panesOfSession(t *testing.T, e *Engine) []string {
	t.Helper()
	return strings.Fields(mustTmuxOutput(t, e, "list-panes", "-s", "-t", exactSessionTarget(e.SessionName()), "-F", "#{pane_id}"))
}

// launchableEngine returns an engine on the shared server whose launches type into real panes.
// Those launches have no pane-binary prelude and no memory-capped scope.
func launchableEngine(t *testing.T) *Engine {
	t.Helper()
	e := newSharedServerEngine(t)
	e.executablePath = func() (string, error) { return "", errors.New("no executable") }
	e.capMemory = func(int, string, int64) (string, error) { return "", nil }
	return e
}

// TestLaunchStrandLocked_ReapsUntrackedPanesBeforeChoosingASplitTarget pins the reap of untracked panes at a launch.
// A launch reconciles before it opens the window.
// An untracked pane beside an alive Selvage is reaped.
// The Selvage alone authorizes the reap, with no strand bound to a present pane.
func TestLaunchStrandLocked_ReapsUntrackedPanesBeforeChoosingASplitTarget(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := launchableEngine(t)
	selvagePane := firstPaneOf(t, e)
	untrackedPane := splitPane(t, e, selvagePane, foregroundPaneCommand)
	calls := recordTmuxCalls(t, e)

	st := &ReedState{SelvagePaneID: selvagePane, Strands: []Strand{{GUID: "new", Display: render.Display{Anchor: render.AnchorOwnWindow}}}}
	s := &st.Strands[0]
	if err := e.launchStrandLocked(st, s, "true"); err != nil {
		t.Fatalf("launchStrandLocked: %v", err)
	}

	verbs := calls.Sequence()
	killIndex, newWindowIndex := slices.Index(verbs, "kill-pane"), slices.Index(verbs, "new-window")
	if killIndex == -1 || newWindowIndex == -1 || killIndex > newWindowIndex {
		t.Errorf("verbs %v: want a kill-pane before the new-window", verbs)
	}
	if got, want := calls.ArgvFor("kill-pane"), [][]string{{"kill-pane", "-t", untrackedPane}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("kill-pane calls = %v, want %v: only the untracked pane is reaped", got, want)
	}
	panes := panesOfSession(t, e)
	if slices.Contains(panes, untrackedPane) {
		t.Errorf("session panes %v still hold the untracked pane %s, want it gone", panes, untrackedPane)
	}
	if !slices.Contains(panes, selvagePane) {
		t.Errorf("session panes %v lost the Selvage pane %s", panes, selvagePane)
	}
	if !slices.Contains(panes, s.PaneID) || s.PaneID == selvagePane {
		t.Errorf("strand PaneID = %q, want a new pane among %v", s.PaneID, panes)
	}
	if got, want := paneField(t, e, s.PaneID, "#{window_id}"), paneField(t, e, selvagePane, "#{window_id}"); got == want {
		t.Errorf("strand pane is in window %s, want a window of its own beside the shell window %s", got, want)
	}
}

// TestLaunchStrandLocked_SkipsTheRedundantReEnumerationWhenNothingIsReaped pins two things.
// First, when reconcile reaps nothing, launchStrandLocked issues no kill-pane.
// Second, it creates the strand's window only after the pane listing.
// The fixture has nothing to reap: an alive Selvage plus a strand bound to a present pane in a window of its own.
func TestLaunchStrandLocked_SkipsTheRedundantReEnumerationWhenNothingIsReaped(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := launchableEngine(t)
	selvagePane := firstPaneOf(t, e)
	_, boundPane := openPaneWindow(t, e, foregroundPaneCommand)
	calls := recordTmuxCalls(t, e)

	own := render.Display{Anchor: render.AnchorOwnWindow}
	st := &ReedState{SelvagePaneID: selvagePane, Strands: []Strand{{GUID: "bound", PaneID: boundPane, Display: own}, {GUID: "new", Display: own}}}
	if err := e.launchStrandLocked(st, &st.Strands[1], "true"); err != nil {
		t.Fatalf("launchStrandLocked: %v", err)
	}

	verbs := calls.Sequence()
	if slices.Contains(verbs, "kill-pane") {
		t.Errorf("verbs %v: want no kill-pane when nothing is reaped", verbs)
	}
	if newWindowIndex := slices.Index(verbs, "new-window"); newWindowIndex <= 1 || verbs[0] != sessionListVerb || verbs[1] != "list-panes" {
		t.Errorf("verbs %v: want the window resolution, then the pane listing, to precede new-window", verbs)
	}
	panes := panesOfSession(t, e)
	for _, kept := range []string{selvagePane, boundPane} {
		if !slices.Contains(panes, kept) {
			t.Errorf("session panes %v lost pane %s, want nothing reaped", panes, kept)
		}
	}
}

// TestLoadOrInitStateLocked_WarnsOnceForAClearThatStaysUnsaved pins how repeated loads of one unchanged file log a clear.
// A binding clear is made in memory and never saved, so each load clears again:
// the first logs at Warn and the repeats at Debug.
// The stale stamp is the saved state's own; the live generation it disagrees with is the real session's.
// It captures the process-global logger at Debug, so it is not parallel.
func TestLoadOrInitStateLocked_WarnsOnceForAClearThatStaysUnsaved(t *testing.T) {
	tiergate.Require(t, 2)
	const loads = 3
	tests := []struct {
		name      string
		persisted func(e *Engine) *ReedState
		wantText  string
	}{
		{
			name: "a stale generation stamp",
			persisted: func(e *Engine) *ReedState {
				return &ReedState{
					PaneGeneration: PaneGeneration{SessionName: e.SessionName(), TmuxSessionID: "$999999", ServerPID: "1", Created: "1"},
					Strands:        []Strand{{GUID: "g1", PaneID: "%1"}},
				}
			},
			wantText: "minted against a different tmux session incarnation",
		},
		{
			name: "conflicting bindings",
			persisted: func(e *Engine) *ReedState {
				return &ReedState{Strands: []Strand{{GUID: "g1", PaneID: "%1"}, {GUID: "g2", PaneID: "%1"}}}
			},
			wantText: "cleared strand pane bindings",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.CaptureVerbose(t)
			logger.SetVerbosity(2)
			e := newSharedServerEngine(t)
			persisted := tt.persisted(e)
			if err := SaveState(e.stateDir(), persisted); err != nil {
				t.Fatalf("SaveState: %v", err)
			}

			var st *ReedState
			for range loads {
				var err error
				st, err = e.loadOrInitStateLocked()
				if err != nil {
					t.Fatalf("loadOrInitStateLocked: %v", err)
				}
			}

			if got := countLogLines(logs.String(), "WARN", tt.wantText); got != 1 {
				t.Errorf("WARN lines carrying %q = %d, want 1; log:\n%s", tt.wantText, got, logs.String())
			}
			if got := countLogLines(logs.String(), "DEBUG", tt.wantText); got != loads-1 {
				t.Errorf("DEBUG lines carrying %q = %d, want %d; log:\n%s", tt.wantText, got, loads-1, logs.String())
			}
			if st.Socket != e.Socket() || st.Session != e.SessionName() {
				t.Errorf("identity = %q on %q, want the engine's %q on %q", st.Session, st.Socket, e.SessionName(), e.Socket())
			}
			if got, want := guids(st.Strands), guids(persisted.Strands); !slices.Equal(got, want) {
				t.Errorf("Strands = %v, want %v", got, want)
			}
		})
	}
}

// TestStatus_NeverReportsAStrandLiveOnAPaneAnotherOwnerClaims pins that no strand reads live on another owner's pane.
// Status reads the loaded table and cross-references it against the session's real panes.
// It does not touch the render path.
// The load repairs such a binding by clearing it, which reports the strand not live.
// Without the repair, status reports live against someone else's pane, a false-healthy result.
// The recorded generation is the live session's.
// So the generation guard adopts the bindings, and only the repair can clear one.
func TestStatus_NeverReportsAStrandLiveOnAPaneAnotherOwnerClaims(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tests := []struct {
		name string
		// strandPanes names the pane each strand claims, in table order: "selvage" or "first".
		// The strands are named "first" and "second".
		strandPanes []string
		wantLive    []bool
	}{
		{"a strand bound to Selvage's own pane is not reported live on it", []string{"selvage"}, []bool{false}},
		{"of two strands claiming one pane, only the first owner is reported live", []string{"first", "first"}, []bool{true, false}},
		{"a table with no conflict is left alone", []string{"first"}, []bool{true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			selvagePane := firstPaneOf(t, e)
			panes := map[string]string{"selvage": selvagePane, "first": splitPane(t, e, selvagePane, foregroundPaneCommand)}
			generation := strings.Fields(paneField(t, e, exactSessionWindowTarget(e.SessionName()), "#{session_id} #{pid} #{session_created}"))
			if len(generation) != 3 {
				t.Fatalf("tmux answered %v for the session generation, want an id, a server pid and a creation time", generation)
			}

			st := &ReedState{
				SelvagePaneID:  selvagePane,
				PaneGeneration: PaneGeneration{SessionName: e.SessionName(), TmuxSessionID: generation[0], ServerPID: generation[1], Created: generation[2]},
			}
			names := []string{"first", "second"}
			for i, owner := range tt.strandPanes {
				st.Strands = append(st.Strands, Strand{GUID: names[i], Name: names[i], PaneID: panes[owner], LymBin: "/opt/lym/bin/lym-" + names[i]})
			}
			if err := SaveState(e.stateDir(), st); err != nil {
				t.Fatalf("SaveState: %v", err)
			}

			result, err := e.Status()
			if err != nil {
				t.Fatalf("Status: %v", err)
			}
			if len(result.Strands) != len(tt.wantLive) {
				t.Fatalf("Status reported %d strands; want %d", len(result.Strands), len(tt.wantLive))
			}
			for i, want := range tt.wantLive {
				got := result.Strands[i]
				if wantBin := "/opt/lym/bin/lym-" + got.Name; got.LymBin != wantBin {
					t.Errorf("Status strand %q LymBin = %q; want the recorded %q", got.GUID, got.LymBin, wantBin)
				}
				if got.Live != want {
					t.Errorf("Status strand %q live = %v on pane %q; want %v, since a pane has exactly one owner", got.GUID, got.Live, got.PaneID, want)
				}
			}
		})
	}
}
