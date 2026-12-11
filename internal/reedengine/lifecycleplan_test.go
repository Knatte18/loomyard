// lifecycleplan_test.go pins at tier0 what Down decides over a scripted tmux:
// which calls it sends, when it ends the server, and when it writes the discover stop.
// A real server is needed only to see the server and its panes actually die, which lifecycle_integration_test.go shows.

package reedengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// downEngine builds a tier0 engine whose scripted tmux lists one dead pane and answers list-sessions with sessionListing.
// A dead pane is listed but never reaped, so a test that runs Down on it touches no real process.
func downEngine(t *testing.T, sessionListing string) (*Engine, *fakeTmux) {
	t.Helper()
	e := newTestEngine(t)
	fake := installFakeTmux(t, e)
	fake.answer("list-panes", "%1 1 0 80 24 4242\n", nil)
	fake.answer("list-sessions", sessionListing, nil)
	return e, fake
}

// TestDown_WritesTheDiscoverStopOnlyWhenItEndsTheServer pins that Down asks the hub's watchdog to stop.
// The stop goes through the discover signal file, and only on Down's server-teardown branch.
// Down takes that branch on an empty session listing, one no server answers, or one that fails with the socket free.
// It never takes it on a listing that fails while a process holds the socket or the socket scan fails.
// It also pins that a write failure or an unconfirmed server death never hides the stop or swallows the error.
// Down holds the hub-wide server lock across its kill-session, its session listing and its kill-server.
// A cold boot's touch turns a stop back into an ordinary discover.
// A Down over a corrupt reed.json that leaves a sibling live lists the session's panes in every window to reap them.
// It then kills its own session by its exact name, and deletes the state.
// It is not parallel: logcapture redirects the process-global logger.
func TestDown_WritesTheDiscoverStopOnlyWhenItEndsTheServer(t *testing.T) {
	tiergate.Require(t, 0)
	notGone := errors.New("server still holds the socket")
	tests := []struct {
		name            string
		siblingLive     bool
		listingErr      error
		socketPIDs      []int
		socketScanErr   error
		noPathTold      bool
		pathIsDirectory bool
		corruptState    bool
		goneErr         error
		wantEnded       bool
		wantMarker      bool
		wantWarn        bool
		wantErr         error
	}{
		{name: "LastSession", wantEnded: true, wantMarker: true},
		{name: "SiblingLive", siblingLive: true, corruptState: true},
		{name: "NoServerAnswersTheListing", listingErr: errors.New("no server running on /tmp/tmux-1000/lym-hub"), wantEnded: true, wantMarker: true},
		{name: "ListingFailsWithAProcessOnTheSocket", listingErr: errors.New("lost server"), socketPIDs: []int{5151}},
		{name: "ServerExitsDuringTheListing", listingErr: errors.New("exit status 1: server exited unexpectedly"), wantEnded: true, wantMarker: true},
		{name: "ListingAndSocketScanFail", listingErr: errors.New("lost server"), socketScanErr: errors.New("list /proc: permission denied")},
		{name: "NoPathTold", noPathTold: true, wantEnded: true},
		{name: "PathIsDirectory", pathIsDirectory: true, wantEnded: true, wantWarn: true},
		{name: "ServerNotConfirmedGone", goneErr: notGone, wantEnded: true, wantMarker: true, wantErr: notGone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.Capture(t)
			listing := ""
			if tt.siblingLive {
				listing = "sibling\n"
			}
			e, fake := downEngine(t, listing)
			var unlocked []string
			for _, verb := range []string{"kill-session", "list-sessions", "kill-server"} {
				fake.answerFunc(verb, func([]string) (string, error) {
					if !serverLockHeld(t, e.geom.LogsDir) {
						unlocked = append(unlocked, verb)
					}
					if verb == "list-sessions" {
						return listing, tt.listingErr
					}
					return "", nil
				})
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
			e.serverProcesses = func() ([]int, error) { return tt.socketPIDs, tt.socketScanErr }
			if tt.goneErr != nil {
				e.ensureServerGone = func(int) error { return tt.goneErr }
			}
			statePath := filepath.Join(e.stateDir(), reedStateFileName)
			if tt.corruptState {
				if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(statePath, []byte("{not json"), 0o644); err != nil {
					t.Fatal(err)
				}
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
			if got := fake.Count("kill-server"); (got == 1) != tt.wantEnded || got > 1 {
				t.Errorf("kill-server calls = %d; want the server ended = %v", got, tt.wantEnded)
			}
			if len(unlocked) != 0 {
				t.Errorf("tmux calls Down made without the server lock = %v; want none", unlocked)
			}
			if tt.corruptState {
				if got, want := fake.Sequence(sessionListVerb, "kill-session"), []string{sessionListVerb, "kill-session"}; !slices.Equal(got, want) {
					t.Errorf("Down() tmux sequence = %v; want %v", got, want)
				}
				wantKill := [][]string{{"kill-session", "-t", exactSessionTarget(e.SessionName())}}
				if got := fake.ArgvFor("kill-session"); !slices.EqualFunc(got, wantKill, slices.Equal) {
					t.Errorf("kill-session calls = %v; want %v: only this worktree's session, by exact name", got, wantKill)
				}
				if _, err := os.Stat(statePath); !os.IsNotExist(err) {
					t.Errorf("stat %s error = %v; want the state file deleted", statePath, err)
				}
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
