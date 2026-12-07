// remotecontrol_test.go covers remotecontrol.go's RC pane mark against answers a real tmux does not give.
// It covers the clicking client's row read from malformed list-clients output and a named strand's mark read.
// It also covers the refusal of an unknown strand.
// Every case is driven through TmuxCmd's execHook seam, with no live server.

package reedengine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestClientAgentPaneVia pins the format asked of tmux.
// It also pins how the clicking client's row of four tab-separated fields becomes an AgentPane,
// and the errors a CRLF-ended or malformed row gives.
func TestClientAgentPaneVia(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	wantArgv := []string{"list-clients", "-F", "#{client_name}\t#{pane_id}\t#{@lym_strand_name}\t#{@lym_rc}"}
	tests := []struct {
		name    string
		out     string
		want    AgentPane
		wantErr string
	}{
		{name: "AgentPaneWithoutTheMark", out: "/dev/pts/3\t%7\tscout\t\r\n", want: AgentPane{PaneID: "%7", StrandName: "scout"}},
		{name: "TooFewFields", out: "/dev/pts/3\t%7\tscout\n", wantErr: `client "/dev/pts/3" has an unreadable list-clients row`},
		{name: "EmptyPaneID", out: "/dev/pts/3\t\tscout\t1\n", wantErr: "shows no active pane"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cmd := newTmuxCmdForSocketPath("tmux", "/tmp/sock")
			fake := installFakeTmuxOn(t, &cmd)
			fake.answer("list-clients", tt.out, nil)

			got, err := clientAgentPaneVia(cmd, "/dev/pts/3")

			if calls := fake.Calls(); len(calls) != 1 || !slices.Equal(calls[0], wantArgv) {
				t.Errorf("tmux calls = %q; want one call %q", calls, wantArgv)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("clientAgentPaneVia error = %v; want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("clientAgentPaneVia: %v", err)
			}
			if got != tt.want {
				t.Errorf("clientAgentPaneVia = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// TestStrandRemoteControlVia pins the server-wide pane listing a named strand's RC mark is read from.
// It pins the strand found with and without the mark, a strand no pane runs, a stopped server and a failed listing.
func TestStrandRemoteControlVia(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	wantArgv := []string{"list-panes", "-a", "-F", "#{@lym_strand_name}\t#{@lym_rc}"}
	listing := "\t\nly:orch\t1\nly:slug:darn\t\r\n"
	tests := []struct {
		name        string
		strand      string
		out         string
		err         error
		wantRunning bool
		wantMarked  bool
		wantErr     string
	}{
		{name: "MarkedStrand", strand: "ly:orch", out: listing, wantRunning: true, wantMarked: true},
		{name: "UnmarkedStrand", strand: "ly:slug:darn", out: listing, wantRunning: true},
		{name: "StrandNoPaneRuns", strand: "ly:other:darn", out: listing},
		{name: "StoppedServer", strand: "ly:orch", err: errors.New("no server running on /tmp/sock")},
		{name: "FailedListing", strand: "ly:orch", err: errors.New("permission denied"), wantErr: "read the RC mark of ly:orch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cmd := newTmuxCmdForSocketPath("tmux", "/tmp/sock")
			fake := installFakeTmuxOn(t, &cmd)
			fake.answer(serverListVerb, tt.out, tt.err)

			running, marked, err := strandRemoteControlVia(cmd, tt.strand)

			if calls := fake.Calls(); len(calls) != 1 || !slices.Equal(calls[0], wantArgv) {
				t.Errorf("tmux calls = %q; want one call %q", calls, wantArgv)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("strandRemoteControlVia error = %v; want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("strandRemoteControlVia: %v", err)
			}
			if running != tt.wantRunning || marked != tt.wantMarked {
				t.Errorf("strandRemoteControlVia(%q) = %v, %v; want %v, %v", tt.strand, running, marked, tt.wantRunning, tt.wantMarked)
			}
		})
	}
}

// TestMarkRemoteControlOn_AnUnknownGUIDIsAnErrorAndSetsNothing pins that an unknown guid sets no mark.
func TestMarkRemoteControlOn_AnUnknownGUIDIsAnErrorAndSetsNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	e := newTestEngine(t)
	fake := installIfAbsentTmux(t, e, "%7 0 0 100 20 4321\n")
	st := &ReedState{Strands: []Strand{{GUID: "a", PaneID: "%7", Display: render.Display{Anchor: render.AnchorOwnWindow}}}}
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	err := e.MarkRemoteControlOn("missing")

	if err == nil || !strings.Contains(err.Error(), `unknown strand "missing"`) {
		t.Fatalf("MarkRemoteControlOn error = %v; want it to contain %q", err, `unknown strand "missing"`)
	}
	if got := fake.ArgvFor("set-option"); len(got) != 0 {
		t.Errorf("set-option calls = %v; want none", got)
	}
}
