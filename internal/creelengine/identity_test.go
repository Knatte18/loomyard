// identity_test.go pins how a request's sender is resolved from the peer's process ancestry and its claim.

package creelengine

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestResolveSender(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		linux = "linux"
		mac   = "darwin"
	)
	live := func(name string, pid int) Strand { return Strand{Name: name, Live: true, PanePID: pid} }
	strands := []Strand{live(alpha, 100), live(beta, 200), live(orch, 300)}
	// ancestry maps a process to its parent: 1001 sits under alpha's pane, 3001 under the orch's, 5000 under no pane.
	// 6000 is a door process, which started 6001 to 6003 for tents, and 6101 is a child of 6001.
	// 1002 sits under beta's pane and was started for alpha's tent.
	ancestry := map[int]int{1001: 1000, 1000: 100, 100: 10, 3001: 300, 300: 10, 5000: 4000, 4000: 1,
		6000: 1, 6001: 6000, 6101: 6001, 6002: 6000, 6003: 6000, 1002: 200}
	doorLabels := map[int]string{6001: alpha, 6002: orch, 6003: "ly:gone:darn", 1002: alpha}
	doorLabel := func(pid int) (string, bool) {
		label, ok := doorLabels[pid]
		return label, ok
	}
	parentPID := func(pid int) (int, bool) {
		parent, ok := ancestry[pid]
		return parent, ok
	}
	envelope := Claim{Terminal: "pts/4", ParentProcess: "claude", WorkingDir: "/home/me/x"}
	external, err := ExternalSender("ly", "pts/4", "claude", "/home/me/x")
	if err != nil {
		t.Fatalf("ExternalSender: %v", err)
	}
	withClaim := func(base Claim, strandName, program string) Claim {
		base.StrandName, base.Program = strandName, program
		return base
	}

	tests := []struct {
		name       string
		goos       string
		peer       int
		claim      Claim
		strands    []Strand
		strandsErr error
		want       Sender
		wantErr    string
	}{
		{"Linux_PaneProcessWithNoEnvironmentIsItsStrand", linux, 1001, Claim{}, strands, nil, StrandSender(alpha), ""},
		{"Linux_PaneProcessWithMatchingEnvironmentIsItsStrand", linux, 1001, Claim{StrandName: alpha}, strands, nil, StrandSender(alpha), ""},
		{"Linux_PeerThatIsThePaneProcessIsItsStrand", linux, 100, Claim{}, strands, nil, StrandSender(alpha), ""},
		{"Linux_DisagreeingStrandNameIsRefused", linux, 1001, Claim{StrandName: beta}, strands, nil, Sender{}, "runs in the pane of " + alpha},
		{"Linux_OutsidePeerClaimingAStrandNameIsRefused", linux, 5000, Claim{StrandName: alpha}, strands, nil, Sender{}, "runs in no strand pane"},
		{"Linux_ProgramClaimFromANonOrchPaneIsRefused", linux, 1001, withClaim(Claim{}, "", "ly:BATTEN"), strands, nil, Sender{}, "only an orch strand's pane"},
		{"Linux_ProgramClaimFromAnOrchPaneIsAccepted", linux, 3001, withClaim(Claim{}, orch, "ly:BATTEN"), strands, nil, ProgramSender("ly:BATTEN"), ""},
		{"Linux_ProgramClaimFromOutsideEveryPaneIsAccepted", linux, 5000, withClaim(Claim{}, "", "ly:BATTEN"), strands, nil, ProgramSender("ly:BATTEN"), ""},
		{"Linux_ProgramClaimUnderAnotherShortnameIsRefused", linux, 5000, withClaim(Claim{}, "", "other:BATTEN"), strands, nil, Sender{}, "shortname is ly"},
		{"Linux_ProgramClaimOfExternalIsRefused", linux, 5000, withClaim(Claim{}, "", "ly:EXTERNAL"), strands, nil, Sender{}, "reserved"},
		{"Linux_MalformedProgramClaimIsRefused", linux, 5000, withClaim(Claim{}, "", "ly:batten"), strands, nil, Sender{}, "program"},
		{"Linux_PeerInNoKnownPaneWhileAPanePIDIsUnknownIsRefused", linux, 5000, Claim{}, []Strand{live(alpha, 100), live(beta, 0)}, nil, Sender{}, "pane process of " + beta},
		{"Linux_PeerInNoKnownPaneWhileTheStrandListFailsIsRefused", linux, 5000, Claim{}, nil, errors.New("reed state of /hub/x is unreadable"), Sender{}, "reed state of /hub/x is unreadable"},
		{"Linux_PeerInAKnownPaneResolvesDespiteAnUnknownPanePID", linux, 1001, Claim{}, []Strand{live(alpha, 100), live(beta, 0)}, nil, StrandSender(alpha), ""},
		{"Linux_DormantStrandPanePIDIsNotRequired", linux, 5000, envelope, []Strand{live(alpha, 100), {Name: beta}}, nil, external, ""},
		{"Linux_PlainOutsidePeerIsExternalWithItsEnvelope", linux, 5000, envelope, strands, nil, external, ""},
		{"Linux_CommandOutsideATentIsTheStrandInIt", linux, 6101, Claim{StrandName: alpha}, []Strand{live(alpha, 100), live(beta, 0)}, nil, StrandSender(alpha), ""},
		{"Linux_CommandOutsideATentClaimingAnotherStrandIsRefused", linux, 6001, Claim{StrandName: beta}, strands, nil, Sender{}, "runs in the pane of " + alpha},
		{"Linux_CommandOutsideATentMayClaimNoProgram", linux, 6001, withClaim(Claim{}, "", "ly:BATTEN"), strands, nil, Sender{}, "only an orch strand's pane"},
		{"Linux_ATentLabeledAsTheOrchIsNotTheOrch", linux, 6002, Claim{StrandName: orch}, strands, nil, Sender{}, "runs in no strand pane"},
		{"Linux_ATentOfNoLiveStrandIsNoStrand", linux, 6003, envelope, strands, nil, external, ""},
		{"Linux_ThePaneCountsBeforeTheTent", linux, 1002, Claim{}, strands, nil, StrandSender(beta), ""},
		{"Off_EnvironmentStrandNameOfThisHubIsTheSender", mac, 0, Claim{StrandName: alpha}, strands, nil, StrandSender(alpha), ""},
		{"Off_StrandNameOfAnotherShortnameFallsThrough", mac, 0, withClaim(envelope, "other:x:driver", ""), strands, nil, external, ""},
		{"Off_ProgramClaimIsAccepted", mac, 0, withClaim(Claim{}, "", "ly:BATTEN"), strands, nil, ProgramSender("ly:BATTEN"), ""},
		{"Off_ProgramClaimOfExternalIsRefused", mac, 0, withClaim(Claim{}, "", "ly:EXTERNAL"), strands, nil, Sender{}, "reserved"},
		{"Off_NothingClaimedIsExternal", mac, 0, envelope, strands, nil, external, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := resolveSender(tt.peer, tt.claim, "ly", tt.strands, tt.strandsErr, parentPID, doorLabel, tt.goos)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("resolveSender = %+v, %v; want an error containing %q", got, err, tt.wantErr)
				}
				outside := strings.Contains(tt.wantErr, "runs in no strand pane")
				if got := errors.Is(err, ErrStrandClaimOutsidePane); got != outside {
					t.Errorf("errors.Is(%v, ErrStrandClaimOutsidePane) = %v; want %v", err, got, outside)
				}
				inStrandPane := strings.Contains(tt.wantErr, "only an orch strand's pane")
				if got := errors.Is(err, ErrProgramClaimInStrandPane); got != inStrandPane {
					t.Errorf("errors.Is(%v, ErrProgramClaimInStrandPane) = %v; want %v", err, got, inStrandPane)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveSender: %v", err)
			}
			if got != tt.want {
				t.Errorf("resolveSender = %+v; want %+v", got, tt.want)
			}
		})
	}

	t.Run("InvalidShortnameCannotNameAnExternalSender", func(t *testing.T) {
		t.Parallel()
		for _, goos := range []string{linux, mac} {
			got, err := resolveSender(5000, envelope, "LY", strands, nil, parentPID, doorLabel, goos)
			if err == nil || !strings.Contains(err.Error(), "shortname") {
				t.Errorf("resolveSender(%s, shortname LY) = %+v, %v; want a shortname error", goos, got, err)
			}
		}
	})
}
