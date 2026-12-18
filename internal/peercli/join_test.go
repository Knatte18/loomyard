// join_test.go covers `lym peer join`.
// It checks what the verb names each side lacks, when it starts the peer service and what it leaves unwritten.

package peercli

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// joinEnvelope is the part of a join's result the test reads.
type joinEnvelope struct {
	Peer struct {
		PeerService string   `json:"peer_service"`
		Here        []string `json:"here"`
		There       []string `json:"there"`
		Approvals   []string `json:"approvals"`
		AskThere    string   `json:"ask_there"`
	} `json:"peer"`
}

// fileText returns the content of path, and "" when it does not exist.
func fileText(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

func TestPeerJoin(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	met := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// setup seeds neve's state, which the join must leave as it is.
		setup        func(t *testing.T, neve *harness)
		notDiscovers bool
		tent         bool
		strand       string
		wantExit     int
		wantService  string
		wantHere     []string
		wantThere    []string
		// wantApprovals are the machines the approvals name, in order: where the operator runs the approval.
		wantApprovals []string
		wantStarts    int
	}{
		{
			name:        "NoPeerServiceNamesStartHereAndStartsNothing",
			setup:       func(*testing.T, *harness) {},
			wantService: "not started", wantHere: []string{"lym peer start"}, wantThere: []string{"lym peer start"},
			wantApprovals: []string{"this machine", "on septim"},
		},
		{
			name: "AStartedPeerServiceWhoseUnitIsInactiveIsStartedOnce",
			setup: func(t *testing.T, neve *harness) {
				if err := peerengine.RecordPeerServiceStarted(neve.dirs); err != nil {
					t.Fatal(err)
				}
				neve.systemd.SetState(netdirs.PeerServiceUnitName, "enabled-inactive")
			},
			wantService: "started", wantThere: []string{"lym peer start"},
			wantApprovals: []string{"this machine", "on septim"}, wantStarts: 1,
		},
		{
			name: "APendingOfferAndAMeetingThatDoesNotApproveNameTheApprovalOnBothMachines",
			setup: func(t *testing.T, neve *harness) {
				neve.recordPendingFrom(t, newHarness(t, "septim", false), peerengine.ModeOwnUser)
				if err := peerservice.RecordMeeting(neve.dirs, peerservice.Meeting{Machine: "septim", Met: met}); err != nil {
					t.Fatal(err)
				}
			},
			wantService: "not started", wantHere: []string{"lym peer start"}, wantThere: []string{"does not approve this machine"},
			wantApprovals: []string{"this machine", "on septim"},
		},
		{
			name: "AMeetingWhereBothApproveAndARecordApprovingTheMachineNameNoApproval",
			setup: func(t *testing.T, neve *harness) {
				token := newHarness(t, "septim", false).offerToken(t, "neve")
				if code, out := neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub); code != 0 {
					t.Fatalf("approve exit = %d, output %q; want 0", code, out)
				}
				if err := peerservice.RecordMeeting(neve.dirs, peerservice.Meeting{Machine: "septim", Approves: true, Met: met}); err != nil {
					t.Fatal(err)
				}
			},
			wantService: "not started", wantHere: []string{"lym peer start"},
		},
		{
			name: "AnApprovedPeerWithAPendingOfferNamesTheApprovalHere",
			setup: func(t *testing.T, neve *harness) {
				token := newHarness(t, "septim", false).offerToken(t, "neve")
				if code, out := neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub); code != 0 {
					t.Fatalf("approve exit = %d, output %q; want 0", code, out)
				}
				neve.recordPendingFrom(t, newHarness(t, "septim", false), peerengine.ModeOwnUser)
				if err := peerservice.RecordMeeting(neve.dirs, peerservice.Meeting{Machine: "septim", Approves: true, Met: met}); err != nil {
					t.Fatal(err)
				}
			},
			wantService: "not started", wantHere: []string{"lym peer start"},
			wantApprovals: []string{"this machine"},
		},
		{
			name: "AMachineThatDoesNotDiscoverNamesAMeetingThatDoesNotApprove",
			setup: func(t *testing.T, neve *harness) {
				if err := peerservice.RecordMeeting(neve.dirs, peerservice.Meeting{Machine: "septim", Met: met}); err != nil {
					t.Fatal(err)
				}
			},
			notDiscovers: true,
			wantService:  "not started", wantHere: []string{"lym peer start"}, wantThere: []string{"does not approve this machine"},
			wantApprovals: []string{"this machine", "on septim"},
		},
		{
			name:         "ADiscoveryThatIsOffNamesTheTokenFlowInPlaceOfAMeeting",
			setup:        func(*testing.T, *harness) {},
			notDiscovers: true,
			wantService:  "not started", wantHere: []string{"lym peer start"}, wantThere: []string{"--offer"},
			wantApprovals: []string{"this machine", "on septim"},
		},
		{
			name: "UnderAStrandItRuns", setup: func(*testing.T, *harness) {}, strand: "weaver-1",
			wantService: "not started", wantHere: []string{"lym peer start"}, wantThere: []string{"lym peer start"},
			wantApprovals: []string{"this machine", "on septim"},
		},
		{name: "InsideATentItIsRefused", setup: func(*testing.T, *harness) {}, tent: true, wantExit: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			neve := newHarness(t, "neve", false)
			neve.d.inTent = func() bool { return tt.tent }
			neve.d.strandName = func() string { return tt.strand }
			neve.d.discovers = func(context.Context) bool { return !tt.notDiscovers }
			tt.setup(t, neve)
			files := []string{neve.dirs.RecordPath(), neve.dirs.PolicyFile, neve.dirs.PendingPath()}
			before := make([]string, len(files))
			for i, path := range files {
				before[i] = fileText(path)
			}
			meetingsBefore, err := peerservice.ReadMeetings(neve.dirs)
			if err != nil {
				t.Fatal(err)
			}

			code, out := neve.run(t, "join", "septim")

			if code != tt.wantExit {
				t.Fatalf("join exit = %d, output %q; want %d", code, out, tt.wantExit)
			}
			for i, path := range files {
				if after := fileText(path); after != before[i] {
					t.Errorf("join changed %s from %q to %q", path, before[i], after)
				}
			}
			if meetingsAfter, err := peerservice.ReadMeetings(neve.dirs); err != nil {
				t.Fatal(err)
			} else if diff := cmp.Diff(meetingsBefore, meetingsAfter); diff != "" {
				t.Errorf("join changed the meetings (-before +after):\n%s", diff)
			}
			if tt.wantExit != 0 {
				if !strings.Contains(out, "outside the tent") || len(neve.systemd.Calls) != 0 {
					t.Errorf("refused join output %q, calls %q; want the way forward and no systemd call", out, neve.systemd.Calls)
				}
				return
			}
			var got joinEnvelope
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("join output %q is not JSON: %v", out, err)
			}
			if got.Peer.PeerService != tt.wantService {
				t.Errorf("peer_service = %q; want %q", got.Peer.PeerService, tt.wantService)
			}
			for _, check := range []struct {
				field string
				lines []string
				want  []string
			}{{"here", got.Peer.Here, tt.wantHere}, {"there", got.Peer.There, tt.wantThere}} {
				for _, want := range check.want {
					if !strings.Contains(strings.Join(check.lines, "\n"), want) {
						t.Errorf("%s = %q; want a line holding %q", check.field, check.lines, want)
					}
				}
			}
			if len(got.Peer.Approvals) != len(tt.wantApprovals) {
				t.Fatalf("approvals = %q; want %d naming %q", got.Peer.Approvals, len(tt.wantApprovals), tt.wantApprovals)
			}
			for i, want := range tt.wantApprovals {
				if !strings.Contains(got.Peer.Approvals[i], want) {
					t.Errorf("approval %d = %q; want it to hold %q", i, got.Peer.Approvals[i], want)
				}
			}
			if !strings.Contains(got.Peer.AskThere, `septim::<shortname>:orch`) {
				t.Errorf("ask_there = %q; want the machine address of septim's orch with a placeholder shortname", got.Peer.AskThere)
			}
			if starts := neve.callsHolding("--user", "start", netdirs.PeerServiceUnitName); len(starts) != tt.wantStarts {
				t.Errorf("systemctl start calls = %q; want %d", starts, tt.wantStarts)
			}
		})
	}
}
