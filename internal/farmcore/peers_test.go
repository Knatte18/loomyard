// peers_test.go covers the choice of a hub's peer and a server's admission of a lease.

package farmcore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestChoosePeer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	septim := farmcore.PeerEntry{Name: "septim", Destination: "farm@septim.example"}
	neve := farmcore.PeerEntry{Name: "neve", Destination: "farm@neve.example"}
	osl46 := farmcore.PeerEntry{Name: "osl46", Destination: "ssh://farm@osl46.example:2222"}
	septim2 := farmcore.PeerEntry{Name: "septim2", Destination: "ssh://farm@septim.example:22"}
	ownOsl46 := farmcore.PeerEntry{Name: "osl46", OwnUser: true}
	ownOsl46Offering := farmcore.PeerEntry{Name: "osl46", Destination: "ssh://farm@osl46.example:2222", OwnUser: true}
	tests := []struct {
		name  string
		facts farmcore.PeerFacts
		want  farmcore.PeerChoice
	}{
		{"TheListOrdersThePeersOfAMachineOutsideIt", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", Peers: []string{"septim", "neve", "osl46"},
			Entries: []farmcore.PeerEntry{osl46, septim},
		}, farmcore.PeerChoice{Name: "septim", Destination: "farm@septim.example", Live: []farmcore.PeerEntry{septim, osl46}}},
		{"TheNextPeerIsChosenOnceTheFirstIsUnapproved", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", Peers: []string{"septim", "neve", "osl46"},
			Entries: []farmcore.PeerEntry{osl46},
		}, farmcore.PeerChoice{
			Name: "osl46", Destination: "ssh://farm@osl46.example:2222", Unapproved: []string{"septim"}, Live: []farmcore.PeerEntry{osl46},
		}},
		{"TheMatchOfTheHubSSHCountsAsTheFirstPeer", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", SSH: "ssh://farm@osl46.example:2222", Peers: []string{"septim"},
			Entries: []farmcore.PeerEntry{septim, osl46},
		}, farmcore.PeerChoice{
			Name: "osl46", Destination: "ssh://farm@osl46.example:2222", SSHMatches: 1, Live: []farmcore.PeerEntry{osl46, septim},
		}},
		{"TheMatchAloneIsChosenWithTheListUnset", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", SSH: "farm@septim.example:22",
			Entries: []farmcore.PeerEntry{septim, osl46},
		}, farmcore.PeerChoice{Name: "septim", Destination: "farm@septim.example", SSHMatches: 1, Live: []farmcore.PeerEntry{septim}}},
		{"ANameInTheListIsTriedOnce", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", SSH: "farm@septim.example", Peers: []string{"septim", "septim"},
			Entries: []farmcore.PeerEntry{septim},
		}, farmcore.PeerChoice{Name: "septim", Destination: "farm@septim.example", SSHMatches: 1, Live: []farmcore.PeerEntry{septim}}},
		{"NoMatchWithTheListUnsetIsUnmatched", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", SSH: "farm@other.example",
			Entries: []farmcore.PeerEntry{septim},
		}, farmcore.PeerChoice{Bar: farmcore.PeerSSHUnmatched}},
		{"TwoMatchesWithTheListUnsetAreUnmatched", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", SSH: "farm@septim.example",
			Entries: []farmcore.PeerEntry{septim, septim2},
		}, farmcore.PeerChoice{Bar: farmcore.PeerSSHUnmatched, SSHMatches: 2}},
		{"TwoMatchesWithTheListSetChooseTheListedPeer", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", SSH: "farm@septim.example", Peers: []string{"septim2"},
			Entries: []farmcore.PeerEntry{septim, septim2},
		}, farmcore.PeerChoice{Name: "septim2", Destination: "ssh://farm@septim.example:22", SSHMatches: 2, Live: []farmcore.PeerEntry{septim2}}},
		{"AnUnmatchedHubSSHWithTheListSetAddsNoPeer", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", SSH: "farm@other.example", Peers: []string{"osl46"},
			Entries: []farmcore.PeerEntry{septim, osl46},
		}, farmcore.PeerChoice{Name: "osl46", Destination: "ssh://farm@osl46.example:2222", Live: []farmcore.PeerEntry{osl46}}},
		{"APeerIsReachedAtItsOwnDestinationWithNoHubSSH", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", Peers: []string{"septim"},
			Entries: []farmcore.PeerEntry{septim},
		}, farmcore.PeerChoice{Name: "septim", Destination: "farm@septim.example", Live: []farmcore.PeerEntry{septim}}},
		{"APeerThatLogsInAsAnotherUserIsSkippedForTheNext", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", Peers: []string{"septim", "osl46"},
			Entries: []farmcore.PeerEntry{{Name: "septim", Destination: "alice@septim.example"}, osl46},
		}, farmcore.PeerChoice{
			Name: "osl46", Destination: "ssh://farm@osl46.example:2222", Skipped: []string{"septim"}, Live: []farmcore.PeerEntry{osl46},
		}},
		{"EveryApprovedCandidateSkippedIsUnreachable", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", Peers: []string{"septim", "osl46", "ghost"},
			Entries: []farmcore.PeerEntry{{Name: "septim", Destination: "alice@septim.example"}, {Name: "osl46"}},
		}, farmcore.PeerChoice{Bar: farmcore.PeerUnreachable, Skipped: []string{"septim", "osl46"}, Unapproved: []string{"ghost"}}},
		{"NoApprovedEntryIsNoneApproved", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", Peers: []string{"septim"},
		}, farmcore.PeerChoice{Bar: farmcore.PeerNoneApproved}},
		{"ApprovedPeersOutsideTheListAreUnlisted", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", Peers: []string{"osl46"},
			Entries: []farmcore.PeerEntry{septim},
		}, farmcore.PeerChoice{Bar: farmcore.PeerUnlisted, Unapproved: []string{"osl46"}}},
		{"ThePeerOfThisMachineIsSkippedEvenWhenItMatches", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", SSH: "farm@neve.example", Peers: []string{"septim"},
			Entries: []farmcore.PeerEntry{neve},
		}, farmcore.PeerChoice{Bar: farmcore.PeerUnlisted, SSHMatches: 1, Unapproved: []string{"septim"}}},
		{"AnOwnUserPeerAheadOfAFarmUserOneIsChosenFirst", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", Peers: []string{"osl46", "septim"},
			Entries: []farmcore.PeerEntry{ownOsl46, septim},
		}, farmcore.PeerChoice{Name: "osl46", OwnUser: true, Live: []farmcore.PeerEntry{ownOsl46, septim}}},
		{"AnOwnUserPeerWhoseOfferNamesADestinationIsChosenWithNone", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", Peers: []string{"osl46"},
			Entries: []farmcore.PeerEntry{ownOsl46Offering},
		}, farmcore.PeerChoice{Name: "osl46", OwnUser: true, Live: []farmcore.PeerEntry{ownOsl46}}},
		{"AnOwnUserPeerThatTheHubSSHAloneMatchesIsSkipped", farmcore.PeerFacts{
			Machine: "neve", FarmUser: "farm", SSH: "ssh://farm@osl46.example:2222", Peers: []string{"septim"},
			Entries: []farmcore.PeerEntry{ownOsl46Offering, septim},
		}, farmcore.PeerChoice{
			Name: "septim", Destination: "farm@septim.example", SSHMatches: 1, Skipped: []string{"osl46"}, Live: []farmcore.PeerEntry{septim},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmcore.ChoosePeer(tt.facts); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ChoosePeer(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}

func TestAdmit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts farmcore.AdmitFacts
		want  farmcore.Admission
	}{
		{"AnApprovedPeerWithAnAcceptedOriginIsAdmitted", farmcore.AdmitFacts{PeerApproved: true, OriginAccepted: true}, farmcore.Admitted},
		{"ServingOffRefusesFirst", farmcore.AdmitFacts{ServingOff: true}, farmcore.AdmitServingOff},
		{"AnUnapprovedPeerIsRefused", farmcore.AdmitFacts{OriginAccepted: true}, farmcore.AdmitPeerUnapproved},
		{"AnUnacceptedOriginIsRefused", farmcore.AdmitFacts{PeerApproved: true}, farmcore.AdmitOriginUnaccepted},
		{"ARowTheServingMachineKeepsOffIsRefused",
			farmcore.AdmitFacts{PeerApproved: true, OriginAccepted: true, KeptOff: []string{"go"}, Row: "go"}, farmcore.AdmitRowKeptOff},
		{"KeepingOffEveryRowRefusesAnyRow",
			farmcore.AdmitFacts{PeerApproved: true, OriginAccepted: true, KeptOff: []string{farmcore.KeepOffAll}, Row: "python"}, farmcore.AdmitRowKeptOff},
		{"ARowNotKeptOffIsAdmitted",
			farmcore.AdmitFacts{PeerApproved: true, OriginAccepted: true, KeptOff: []string{"go"}, Row: "python"}, farmcore.Admitted},
		{"APairingNamingNoRowIsRefusedWhileAnyRowIsKeptOff",
			farmcore.AdmitFacts{PeerApproved: true, OriginAccepted: true, KeptOff: []string{"go"}}, farmcore.AdmitRowUnnamed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmcore.Admit(tt.facts); got != tt.want {
				t.Errorf("Admit(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
