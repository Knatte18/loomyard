// lifecycle_integration_test.go proves the lifecycle ops against a real tmux:
// what Status reads from the session's panes;
// what Down lists and writes while it ends a session or a server;
// and when the boot defers to a revival.
// Down kills servers, so every test that runs it owns its server.

package reedengine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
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

// TestDown_ListsEveryWindowsPanesOverACorruptState pins that Down works over a corrupt reed.json.
// It lists the session's panes in every window to reap them before it kills the session, and deletes the state.
// A sibling session keeps Down off the server teardown path.
func TestDown_ListsEveryWindowsPanesOverACorruptState(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	startSessionNamed(t, e, e.SessionName())
	startSessionNamed(t, e, "sibling")
	statePath := filepath.Join(e.stateDir(), reedStateFileName)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	calls := recordTmuxCalls(t, e)

	result, err := e.Down()
	if err != nil {
		t.Fatalf("Down() error = %v; want nil", err)
	}

	if result.EndedServer {
		t.Error("Down().EndedServer = true; want the server kept for the sibling session")
	}
	if got := calls.Sequence(sessionListVerb, "kill-session"); len(got) != 2 || got[0] != sessionListVerb || got[1] != "kill-session" {
		t.Errorf("Down() tmux sequence = %v; want the session-wide pane listing, then kill-session", got)
	}
	if err := e.tmux.run("has-session", "-t", exactSessionTarget(e.SessionName())); err == nil {
		t.Errorf("session %s is still live after Down, want it killed", e.SessionName())
	}
	if err := e.tmux.run("has-session", "-t", exactSessionTarget("sibling")); err != nil {
		t.Errorf("sibling session after Down: %v; want it left alone", err)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Errorf("stat %s error = %v; want the state file deleted", statePath, err)
	}
}

// TestDown_WritesTheDiscoverStopOnlyWhenItEndsTheServer pins that Down asks the hub's watchdog to stop.
// The stop goes through the discover signal file, and only on Down's server-teardown branch.
// It also pins that a write failure or an unconfirmed server death never hides the stop or swallows the error.
// A cold boot's touch turns a stop back into an ordinary discover.
// It is not parallel: logcapture redirects the process-global logger.
func TestDown_WritesTheDiscoverStopOnlyWhenItEndsTheServer(t *testing.T) {
	tiergate.Require(t, 2)
	notGone := errors.New("server still holds the socket")
	tests := []struct {
		name            string
		siblingLive     bool
		noPathTold      bool
		pathIsDirectory bool
		goneErr         error
		wantEnded       bool
		wantMarker      bool
		wantWarn        bool
		wantErr         error
	}{
		{name: "LastSession", wantEnded: true, wantMarker: true},
		{name: "SiblingLive", siblingLive: true},
		{name: "NoPathTold", noPathTold: true, wantEnded: true},
		{name: "PathIsDirectory", pathIsDirectory: true, wantEnded: true, wantWarn: true},
		{name: "ServerNotConfirmedGone", goneErr: notGone, wantEnded: true, wantMarker: true, wantErr: notGone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newIntegrationEngine(t, "off")
			logs := logcapture.Capture(t)
			startSessionNamed(t, e, e.SessionName())
			if tt.siblingLive {
				startSessionNamed(t, e, "sibling")
			}
			scratch := fabriclayout.HubScratchDir(e.geom.HubPath)
			signalPath := filepath.Join(scratch, DiscoverSignalFileName)
			if err := os.MkdirAll(scratch, 0o755); err != nil {
				t.Fatal(err)
			}
			if !tt.noPathTold {
				e.geom.DiscoverSignalPath = signalPath
			}
			if tt.pathIsDirectory {
				if err := os.Mkdir(signalPath, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if tt.goneErr != nil {
				e.ensureServerGone = func(int) error { return tt.goneErr }
			}
			entriesBefore, err := os.ReadDir(scratch)
			if err != nil {
				t.Fatal(err)
			}

			result, err := e.Down()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Down() error = %v; want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && result.EndedServer != tt.wantEnded {
				t.Errorf("Down().EndedServer = %v; want %v", result.EndedServer, tt.wantEnded)
			}
			if got := strings.Count(logs.String(), "could not write the discover stop"); (got == 1) != tt.wantWarn || got > 1 {
				t.Errorf("discover stop Warn count = %d; want warn %v\nlogs: %s", got, tt.wantWarn, logs.String())
			}
			if tt.wantWarn && !strings.Contains(logs.String(), signalPath) {
				t.Errorf("logs = %q; want the Warn to name %s", logs.String(), signalPath)
			}

			if tt.pathIsDirectory {
				return
			}
			content, readErr := os.ReadFile(signalPath)
			if !tt.wantMarker {
				if !os.IsNotExist(readErr) {
					t.Errorf("read %s error = %v; want no signal file", signalPath, readErr)
				}
				entriesAfter, err := os.ReadDir(scratch)
				if err != nil {
					t.Fatal(err)
				}
				if len(entriesAfter) != len(entriesBefore) {
					t.Errorf("hub scratch entries = %d; want the %d it held before", len(entriesAfter), len(entriesBefore))
				}
				return
			}
			if readErr != nil || string(content) != DiscoverStopMarker {
				t.Fatalf("read %s = %q, %v; want exactly %q", signalPath, content, readErr, DiscoverStopMarker)
			}
			// A cold boot between the stop and the daemon consuming it turns the stop back into a discover.
			e.touchDiscoverSignal()
			info, err := os.Stat(signalPath)
			if err != nil || info.Size() != 0 {
				t.Errorf("after touchDiscoverSignal stat %s = %v, %v; want an existing empty file", signalPath, info, err)
			}
		})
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
