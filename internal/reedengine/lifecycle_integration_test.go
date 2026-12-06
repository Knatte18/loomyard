// lifecycle_integration_test.go proves the lifecycle ops against a real tmux:
// what Status reads from the session's panes;
// that Down ends its session, ends the server only when no session remains, and writes the discover stop;
// and when the boot defers to a revival.
// Down's listing and stop decisions are pinned in lifecycleplan_test.go.
// Down kills servers, so every test that runs it owns its server.

package reedengine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// startSessionNamed opens a detached session called name on e's server, which holds no session of its own yet.
func startSessionNamed(t *testing.T, e *Engine, name string) {
	t.Helper()
	if err := e.tmux.run("new-session", "-d", "-s", name, "-c", e.geom.PaneCwd); err != nil {
		t.Fatalf("new-session %s: %v", name, err)
	}
}

// TestStatus_ReportsSegmentColor pins that Status carries each strand's resolved segment color.
// A strand recorded without a segment gets none.
func TestStatus_ReportsSegmentColor(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	e.cfg.SegmentColors = map[string]string{"review": "orange"}
	selvagePane := firstPaneOf(t, e)
	strandPane := splitPane(t, e, selvagePane, foregroundPaneCommand)
	st := &ReedState{
		SelvagePaneID: selvagePane,
		Strands: []Strand{
			{GUID: "colored", Name: "colored", PaneID: strandPane, Segment: "review"},
			{GUID: "plain", Name: "plain"},
		},
	}
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	result, err := e.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if got := result.Strands[0].Color; got != segmentcolor.Orange {
		t.Errorf("Status color of the review strand = %q, want orange", got)
	}
	if got := result.Strands[1].Color; got != "" {
		t.Errorf("Status color of the strand without a segment = %q, want none", got)
	}
}

// strandReading is the part of a StrandStatus that depends on what tmux lists for the strand's pane.
type strandReading struct {
	live, present, ownWindow bool
	down                     DownCause
	elsewhere                string
	panePID                  int
}

// TestStatus_ReportsOwnWindowStrandsFromTheSessionListing pins how Status reads an own-window strand's pane:
// from the session-wide listing, alive is live, dead is present but not live, and one in no listing is neither.
// It also pins the pane pid: the listed pid for a live pane, and 0 for a dead pane and for one in no listing.
// A pane the session lacks is looked up once across the server.
// Found in another session, its row names the placement; found nowhere, the row names none.
// Each row that is not live names its down cause: a dead pane, a pane elsewhere, an unlisted pane or the start shell.
// A strand bound to no pane reads as unlisted.
// The pane age is stubbed past the launch grace, so a pane showing only its start shell reads as down.
func TestStatus_ReportsOwnWindowStrandsFromTheSessionListing(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	e.paneAge = func(int) (time.Duration, bool) { return 2 * launchGrace, true }
	selvagePane := firstPaneOf(t, e)
	startShell := filepath.Base(e.cfg.Shell)
	waitForForeground := func(pane, command string) {
		t.Helper()
		waitUntil(t, 10*time.Second, "pane "+pane+" never showed "+command+" in the foreground", func() bool {
			return paneField(t, e, pane, "#{pane_current_command}") == command
		})
	}

	sharedPane := splitPane(t, e, selvagePane, foregroundPaneCommand)
	_, alivePane := openPaneWindow(t, e, foregroundPaneCommand)

	deadWindow, deadPane := openPaneWindow(t, e, "cat")
	setWindowOption(t, e, deadWindow, "remain-on-exit", "on")
	mustTmuxOutput(t, e, "send-keys", "-t", deadPane, "C-d")
	waitUntil(t, 10*time.Second, "pane "+deadPane+" never died", func() bool {
		return paneField(t, e, deadPane, "#{pane_dead}") == "1"
	})

	_, shellOnlyPane := openPaneWindow(t, e, "")
	waitForForeground(shellOnlyPane, startShell)

	// The engine pane starts as the shell, as a launched strand does, and the shell hands the pane to a long-running command.
	_, enginePane := openPaneWindow(t, e, "")
	waitForForeground(enginePane, startShell)
	mustTmuxOutput(t, e, "send-keys", "-t", enginePane, "-l", "exec sleep 300")
	mustTmuxOutput(t, e, "send-keys", "-t", enginePane, "Enter")
	waitForForeground(enginePane, "sleep")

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

// TestDown_EndsTheServerOnlyWhenNoSessionRemainsAndWritesTheStop pins against a real server what Down ends.
// With a sibling session alive it kills only its own session, leaves the server and writes no stop.
// Once no session remains it ends the server and writes the discover stop.
// What Down decides from the listings is pinned at tier0 in lifecycleplan_test.go.
// So is every failure branch of the stop.
func TestDown_EndsTheServerOnlyWhenNoSessionRemainsAndWritesTheStop(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newOwnServerEngine(t)
	shortenWaits(e)
	startSessionNamed(t, e, "sibling")
	signalPath := filepath.Join(t.TempDir(), DiscoverSignalFileName)
	e.geom.DiscoverSignalPath = signalPath

	result, err := e.Down()

	if err != nil || result.EndedServer {
		t.Fatalf("Down() with a sibling = (%+v, %v), want the server kept", result, err)
	}
	if err := e.tmux.run("has-session", "-t", exactSessionTarget(e.SessionName())); err == nil {
		t.Errorf("session %s is still live after Down, want it killed", e.SessionName())
	}
	if err := e.tmux.run("has-session", "-t", exactSessionTarget("sibling")); err != nil {
		t.Errorf("sibling session after Down: %v; want it left alone", err)
	}
	if _, err := os.Stat(signalPath); !os.IsNotExist(err) {
		t.Errorf("stat %s error = %v; want no discover stop while the server lives on", signalPath, err)
	}

	if err := e.tmux.run("kill-session", "-t", exactSessionTarget("sibling")); err != nil {
		t.Fatalf("kill-session sibling: %v", err)
	}
	result, err = e.Down()

	if err != nil || !result.EndedServer {
		t.Fatalf("Down() with no session left = (%+v, %v), want the server ended", result, err)
	}
	if _, err := ListSessions(e.cfg.Tmux, e.Socket()); !IsNoServer(err) {
		t.Errorf("ListSessions after the last Down error = %v, want no server running", err)
	}
	if content, err := os.ReadFile(signalPath); err != nil || string(content) != DiscoverStopMarker {
		t.Errorf("read %s = %q, %v; want exactly %q", signalPath, content, err, DiscoverStopMarker)
	}
}

// TestEnsureServerAndSession_RevivalTrigger pins when the boot returns the revival sentinel:
// for a recorded session that is not live, with a spawn order told and the skip unset, and nothing is created then.
// A live session is used as found, whatever the record and the spawn order say.
func TestEnsureServerAndSession_RevivalTrigger(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tests := []struct {
		name        string
		endSession  bool
		wantRevival bool
	}{
		{name: "RecordedNotLiveRevivesFirst", endSession: true, wantRevival: true},
		{name: "LiveSessionIsUsedAsFound"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			e.geom.SpawnOrder = toldSpawnOrder()
			recordSession(t, e)
			if tt.endSession {
				if err := e.tmux.run("kill-session", "-t", exactSessionTarget(e.SessionName())); err != nil {
					t.Fatalf("kill-session: %v", err)
				}
			}

			booted, _, err := e.ensureServerAndSessionLocked()

			sessionErr := e.tmux.run("has-session", "-t", exactSessionTarget(e.SessionName()))
			if tt.wantRevival {
				if !errors.Is(err, errReviveFirst) {
					t.Errorf("ensureServerAndSessionLocked() error = %v, want the revival sentinel", err)
				}
				if sessionErr == nil {
					t.Error("the session is live after the revival sentinel, want nothing created")
				}
				return
			}
			if err != nil || booted {
				t.Errorf("ensureServerAndSessionLocked() = (booted %v, %v), want the live session used as found", booted, err)
			}
			if sessionErr != nil {
				t.Errorf("session after the boot: %v, want it still live", sessionErr)
			}
		})
	}
}
