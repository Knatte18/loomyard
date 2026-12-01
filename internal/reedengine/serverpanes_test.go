// serverpanes_test.go pins the liveness one server-wide pane listing reports for a worktree's strands.

package reedengine

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// ownWindow places a strand in a window of its own.
var ownWindow = render.Display{Anchor: render.AnchorOwnWindow}

func TestListServerPanes_ReadsEachStrandsLivenessFromOneListing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	e := newTestEngine(t)
	fake := installFakeTmux(t, e)
	fake.answer(serverListVerb, strings.Join([]string{
		"worktree\t$0 100 200 @0 1 0 0 %1 0 4321 shell",
		"worktree\t$0 100 200 @0 1 0 0 %2 0 4322 t",
		"worktree\t$0 100 200 @1 0 0 0 %3 0 4323 t",
		"worktree\t$0 100 200 @3 0 0 1 %5 0 4325 t",
		"worktree\t$0 100 200 @3 0 0 1 %6 1 4326 t",
		"worktree\t$0 100 200 @4 0 0 1 %7 0 4327 t\tbash\t/bin/bash",
		"worktree\t$0 100 200 @5 0 0 1 %8 0 4328 t\tclaude\t/bin/bash",
		"worktree\t$0 100 200 @6 0 0 1 %10 0 4330 ly pair impl\tbash\t/bin/bash",
		"worktree\t$0 100 200 @7 0 0 1 %11 0 4331 \tbash\t/bin/bash",
		"worktree\tgarbage",
		"other\t$1 100 200 @9 1 0 1 %9 0 4329 t",
	}, "\n"), nil)
	e.paneAge = func(int) (time.Duration, bool) { return 31 * time.Second, true }
	st := &ReedState{
		SelvagePaneID: "%1",
		Strands: []Strand{
			{GUID: "shell-window", PaneID: "%2"},
			{GUID: "other-window", PaneID: "%3"},
			{GUID: "own", PaneID: "%5", Display: ownWindow},
			{GUID: "dead", PaneID: "%6", Display: ownWindow},
			{GUID: "shell-only", PaneID: "%7", Display: ownWindow},
			{GUID: "engine", PaneID: "%8", Display: ownWindow},
			{GUID: "other-session", PaneID: "%9", Display: ownWindow},
			{GUID: "unbound", Display: ownWindow},
			{GUID: "title-with-spaces", PaneID: "%10", Display: ownWindow},
			{GUID: "empty-title", PaneID: "%11", Display: ownWindow},
		},
	}

	listing, err := e.ListServerPanes()
	if err != nil {
		t.Fatalf("ListServerPanes() = %v", err)
	}

	want := []StrandLiveness{
		{GUID: "shell-window", Live: true, PanePID: 4322},
		{GUID: "other-window"},
		{GUID: "own", Live: true, PanePID: 4325},
		{GUID: "dead"},
		{GUID: "shell-only", PanePID: 4327},
		{GUID: "engine", Live: true, PanePID: 4328},
		{GUID: "other-session"},
		{GUID: "unbound"},
		{GUID: "title-with-spaces", PanePID: 4330},
		{GUID: "empty-title", PanePID: 4331},
	}
	if diff := cmp.Diff(want, listing.SessionStrands("worktree", st)); diff != "" {
		t.Errorf("SessionStrands(worktree) mismatch (-want +got):\n%s", diff)
	}
	wantAbsent := []StrandLiveness{{GUID: "shell-window"}, {GUID: "own"}}
	absentState := &ReedState{Strands: []Strand{{GUID: "shell-window", PaneID: "%2"}, {GUID: "own", PaneID: "%5", Display: ownWindow}}}
	if diff := cmp.Diff(wantAbsent, listing.SessionStrands("absent", absentState)); diff != "" {
		t.Errorf("SessionStrands(absent) mismatch (-want +got):\n%s", diff)
	}
	if got := listing.SessionStrands("worktree", nil); got != nil {
		t.Errorf("SessionStrands(worktree, nil) = %+v; want nil", got)
	}
	if got := fake.Count(serverListVerb); got != 1 {
		t.Errorf("server-wide pane listings = %d; want 1", got)
	}
}

func TestListServerPanes_FindsTheStrandsWindow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		listing string
		selvage string
		// wantLive says whether the strand bound to %2, which sits in window @1, reads live.
		wantLive bool
	}{
		{
			"TheRecordedShellPanesWindow",
			"worktree\t$0 100 200 @0 1 1 0 %1 0 4321 t\nworktree\t$0 100 200 @1 0 0 0 %2 0 4322 t\nworktree\t$0 100 200 @1 0 0 0 %3 0 4323 shell",
			"%3", true,
		},
		{
			"TheMarkedWindowWhenTheShellPaneIsNotListed",
			"worktree\t$0 100 200 @0 1 0 0 %1 0 4321 t\nworktree\t$0 100 200 @1 0 1 0 %2 0 4322 t",
			"%7", true,
		},
		{
			"TheCurrentWindowWithNoShellPaneOrMarker",
			"worktree\t$0 100 200 @0 0 0 0 %1 0 4321 t\nworktree\t$0 100 200 @1 1 0 0 %2 0 4322 t",
			"", true,
		},
		{
			"NotAnUnmarkedWindowThatIsNotCurrent",
			"worktree\t$0 100 200 @0 1 0 0 %1 0 4321 t\nworktree\t$0 100 200 @1 0 0 0 %2 0 4322 t",
			"", false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			fake.answer(serverListVerb, tt.listing, nil)
			listing, err := e.ListServerPanes()
			if err != nil {
				t.Fatalf("ListServerPanes() = %v", err)
			}
			st := &ReedState{SelvagePaneID: tt.selvage, Strands: []Strand{{GUID: "g", PaneID: "%2"}}}

			got := listing.SessionStrands("worktree", st)

			if len(got) != 1 || got[0].Live != tt.wantLive {
				t.Errorf("SessionStrands() = %+v; want the strand live = %v", got, tt.wantLive)
			}
		})
	}
}

func TestListServerPanes_HoldsOnlyTheBindingsTheStatusReadKeeps(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	recorded := PaneGeneration{SessionName: "worktree", TmuxSessionID: "$0", ServerPID: "100", Created: "200"}
	otherSession, otherServer, otherCreated := recorded, recorded, recorded
	otherSession.TmuxSessionID = "$1"
	otherServer.ServerPID = "101"
	otherCreated.Created = "201"
	bound := []Strand{{GUID: "g", PaneID: "%2"}}
	live := StrandLiveness{GUID: "g", Live: true, PanePID: 4322}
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
		{"TheShellPanesID", recorded, "%2", bound, []StrandLiveness{{GUID: "g"}}},
		{
			"AnIDAnEarlierStrandClaims", recorded, "",
			[]Strand{{GUID: "g", PaneID: "%2"}, {GUID: "second", PaneID: "%2"}},
			[]StrandLiveness{live, {GUID: "second"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			fake.answer(serverListVerb, "worktree\t$0 100 200 @0 1 1 0 %2 0 4322 t", nil)
			listing, err := e.ListServerPanes()
			if err != nil {
				t.Fatalf("ListServerPanes() = %v", err)
			}
			st := &ReedState{PaneGeneration: tt.generation, SelvagePaneID: tt.selvage, Strands: slices.Clone(tt.strands)}

			got := listing.SessionStrands("worktree", st)

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("SessionStrands() mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.strands, st.Strands); diff != "" || st.SelvagePaneID != tt.selvage {
				t.Errorf("SessionStrands() changed the caller's state (-before +after):\n%s", diff)
			}
		})
	}
}

func TestListServerPanes_ReadsAnEmptyServerAsNoPane(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		err     error
		wantErr bool
	}{
		{"NoServerRunning", errors.New("exit status 1: no server running on /tmp/tmux-1000/lym-hub"), false},
		{"AnAbsentSocket", errors.New("exit status 1: error connecting to /tmp/tmux-1000/lym-hub (No such file or directory)"), false},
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
