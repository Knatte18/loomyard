// serverpanes_test.go pins the server-wide pane listing on an unparsable line, an empty server and a failed listing.
// It also pins how a parsed listing judges strands: their window and the bindings a session incarnation keeps.
// The unexported test function is a subtest of a verb-family test in verbfamilies_test.go.

package reedengine

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// listedSession is the session whose panes listedPane builds.
const listedSession = "worktree"

// listedPane builds a live pane of listedSession running as process pid.
// The session is incarnation $0 on server 100, created at 200.
func listedPane(window string, active, strands bool, paneID string, pid int) serverPane {
	return serverPane{
		Session:       listedSession,
		Generation:    PaneGeneration{SessionName: listedSession, TmuxSessionID: "$0", ServerPID: "100", Created: "200"},
		ActiveWindow:  active,
		StrandsWindow: strands,
		Pane:          windowPane{WindowID: window, PaneID: paneID, PID: pid},
	}
}

func TestParseServerPanes_SkipsALineItCannotParse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	out := "worktree\tgarbage\n" +
		"worktree\t$0 100 200 @0 1 0 0 %1 0 notapid t\n" +
		"worktree\t$0 100 200 @0 1 0 0 %2 0 4322 t"

	got := parseServerPanes(out)

	if len(got) != 1 || got[0].Pane.PaneID != "%2" || got[0].Pane.PID != 4322 {
		t.Errorf("parseServerPanes() = %+v; want only the pane %%2 with pid 4322", got)
	}
}

func testListServerPanesEmptyServer(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		wantErr bool
	}{
		{"NoSession", errors.New("exit status 1: no current target"), false},
		{"AnotherFailure", errors.New("exit status 1: server exited unexpectedly"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			fake.answer(serverListVerb, "", tt.err)

			listing, err := e.ListServerPanes()

			if gotErr := err != nil; gotErr != tt.wantErr {
				t.Fatalf("ListServerPanes() = %v; want an error = %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			st := &ReedState{Strands: []Strand{{GUID: "g", PaneID: "%2"}}}
			if diff := cmp.Diff([]StrandLiveness{{GUID: "g"}}, listing.SessionStrands("worktree", st)); diff != "" {
				t.Errorf("SessionStrands() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestServerPanes_SessionStrandsJudgesStrandsInTheirWindowAndIncarnation pins where a session's strands are judged.
// The strands window is the window of the recorded shell pane, else the marked window, else the current window,
// and a strand outside it is not live.
// Pane ids recorded against another incarnation of the session bind no strand.
// An id the shell pane or an earlier strand claims binds none either.
// The caller's state is left unchanged.
func TestServerPanes_SessionStrandsJudgesStrandsInTheirWindowAndIncarnation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	listed := PaneGeneration{SessionName: listedSession, TmuxSessionID: "$0", ServerPID: "100", Created: "200"}
	otherSession, otherServer, otherCreated := listed, listed, listed
	otherSession.TmuxSessionID += "9"
	otherServer.ServerPID += "9"
	otherCreated.Created += "9"
	currentWindow := []serverPane{
		listedPane("@0", true, false, "%1", 4321),
		listedPane("@0", true, false, "%2", 4322),
	}
	boundTo := func(paneID string) []Strand { return []Strand{{GUID: "g", PaneID: paneID}} }
	live := func(pid int) []StrandLiveness { return []StrandLiveness{{GUID: "g", Live: true, PanePID: pid}} }
	notLive := []StrandLiveness{{GUID: "g"}}
	tests := []struct {
		name       string
		listing    []serverPane
		generation PaneGeneration
		selvage    string
		strands    []Strand
		want       []StrandLiveness
	}{
		{"TheListedIncarnation", currentWindow, listed, "", boundTo("%2"), live(4322)},
		{"AnotherSessionID", currentWindow, otherSession, "", boundTo("%2"), notLive},
		{"AnotherServer", currentWindow, otherServer, "", boundTo("%2"), notLive},
		{"AnotherCreationTime", currentWindow, otherCreated, "", boundTo("%2"), notLive},
		{"TheShellPanesID", currentWindow, listed, "%2", boundTo("%2"), notLive},
		{
			"AnIDAnEarlierStrandClaims", currentWindow, listed, "",
			[]Strand{{GUID: "g", PaneID: "%2"}, {GUID: "second", PaneID: "%2"}},
			[]StrandLiveness{{GUID: "g", Live: true, PanePID: 4322}, {GUID: "second"}},
		},
		{
			// The current window carries the marker, so only the shell pane's window can win.
			"TheRecordedShellPanesWindow",
			[]serverPane{
				listedPane("@0", true, true, "%1", 4321),
				listedPane("@1", false, false, "%5", 4325),
				listedPane("@1", false, false, "%6", 4326),
			},
			PaneGeneration{}, "%5", boundTo("%6"), live(4326),
		},
		{
			"TheMarkedWindowWhenTheShellPaneIsNotListed",
			[]serverPane{
				listedPane("@0", true, false, "%1", 4321),
				listedPane("@1", false, true, "%6", 4326),
			},
			PaneGeneration{}, "%9", boundTo("%6"), live(4326),
		},
		{"TheCurrentWindowWithNoShellPaneOrMarker", currentWindow, PaneGeneration{}, "", boundTo("%2"), live(4322)},
		{
			"NotAnUnmarkedWindowThatIsNotCurrent",
			[]serverPane{
				listedPane("@0", true, false, "%1", 4321),
				listedPane("@1", false, false, "%6", 4326),
			},
			PaneGeneration{}, "", boundTo("%6"), notLive,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			listing := ServerPanes{panes: tt.listing, engineAlive: newTestEngine(t).engineAliveIDSet}
			st := &ReedState{PaneGeneration: tt.generation, SelvagePaneID: tt.selvage, Strands: slices.Clone(tt.strands)}

			got := listing.SessionStrands(listedSession, st)

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("SessionStrands() mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.strands, st.Strands); diff != "" || st.SelvagePaneID != tt.selvage {
				t.Errorf("SessionStrands() changed the caller's state (-before +after):\n%s", diff)
			}
		})
	}
}
